package storage

import (
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/benfradjselim/ruptura/internal/eventlog"
	"github.com/benfradjselim/ruptura/internal/journal"
	"github.com/benfradjselim/ruptura/internal/outcomes"
	"github.com/benfradjselim/ruptura/internal/snapshot"
	"github.com/benfradjselim/ruptura/pkg/models"
	"github.com/dgraph-io/badger/v3"
	"github.com/golang/snappy"
)

// TTL constants aligned with spec
const (
	MetricsTTL     = 7 * 24 * time.Hour  // 7 days
	LogsTTL        = 30 * 24 * time.Hour // 30 days
	PredictionsTTL = 30 * 24 * time.Hour
	AlertsTTL      = 90 * 24 * time.Hour
	KPIsTTL        = 7 * 24 * time.Hour
)

// Store wraps Badger with typed key helpers
type Store struct {
	db          *badger.DB
	snapshotsMu sync.RWMutex
	snapshots   map[string]models.KPISnapshot // host → latest snapshot (in-memory)
}

// Open opens (or creates) the Badger database at path.
// Memory is tuned to stay well within a 512Mi container limit:
//   - MemTableSize 8MB × NumMemtables 2 = 16MB active writes
//   - BlockCacheSize 32MB for read amplification
//   - ValueLogFileSize 64MB per vlog file (rotates frequently, enables GC)
func Open(path string) (*Store, error) {
	opts := badger.DefaultOptions(path).
		WithLogger(nil).
		WithNumVersionsToKeep(1).
		WithCompactL0OnClose(true).
		WithMemTableSize(8 << 20).      // 8 MB (default 64 MB)
		WithNumMemtables(2).            // 2 (default 5) → max 16 MB active
		WithBlockCacheSize(32 << 20).   // 32 MB (default 256 MB)
		WithIndexCacheSize(8 << 20).    // 8 MB (default 0, uses block cache)
		WithValueLogFileSize(64 << 20). // 64 MB per vlog (default 1 GB)
		WithValueThreshold(1 << 10)     // 1 KB: inline small values, vlog only for large

	db, err := badger.Open(opts)
	if err != nil {
		return nil, fmt.Errorf("open badger: %w", err)
	}
	return &Store{db: db, snapshots: make(map[string]models.KPISnapshot)}, nil
}

// StoreSnapshot saves the latest KPISnapshot indexed by host name AND WorkloadRef.Key().
// Both keys are stored so both /rupture/{host} and /rupture/{ns}/{workload} resolve correctly.
func (s *Store) StoreSnapshot(snap models.KPISnapshot) {
	s.snapshotsMu.Lock()
	if snap.Host != "" {
		s.snapshots[snap.Host] = snap
	}
	if !snap.Workload.IsEmpty() {
		if key := snap.Workload.Key(); key != snap.Host {
			s.snapshots[key] = snap
		}
	}
	s.snapshotsMu.Unlock()
}

// LatestSnapshot returns the most recent KPISnapshot for a host name or WorkloadRef.Key().
func (s *Store) LatestSnapshot(key string) (models.KPISnapshot, bool) {
	s.snapshotsMu.RLock()
	snap, ok := s.snapshots[key]
	s.snapshotsMu.RUnlock()
	return snap, ok
}

// snapshotStaleTTL is how long a snapshot can go without an update before
// it is considered stale (workload gone) and excluded from AllSnapshots.
const snapshotStaleTTL = 5 * time.Minute

// AllSnapshots returns one snapshot per unique workload (deduplicates host vs workload-key entries).
// Snapshots not updated within snapshotStaleTTL are excluded (dead-pod eviction).
func (s *Store) AllSnapshots() []models.KPISnapshot {
	s.snapshotsMu.RLock()
	seen := make(map[string]bool, len(s.snapshots))
	result := make([]models.KPISnapshot, 0, len(s.snapshots)/2+1)
	cutoff := time.Now().Add(-snapshotStaleTTL)
	for _, snap := range s.snapshots {
		if snap.Timestamp.Before(cutoff) {
			continue
		}
		canonical := snap.Workload.Key()
		if canonical == "" || canonical == "default/host/" {
			canonical = snap.Host
		}
		if !seen[canonical] {
			seen[canonical] = true
			result = append(result, snap)
		}
	}
	s.snapshotsMu.RUnlock()
	return result
}

// FlushSnapshots persists all in-memory snapshots to BadgerDB for durability on shutdown.
// This is the NFR-05 implementation: no data loss on graceful shutdown.
func (s *Store) FlushSnapshots() error {
	s.snapshotsMu.RLock()
	snaps := make([]models.KPISnapshot, 0, len(s.snapshots))
	for _, snap := range s.snapshots {
		snaps = append(snaps, snap)
	}
	s.snapshotsMu.RUnlock()

	for _, snap := range snaps {
		key := "snapshot:" + snap.Host
		if err := s.set(key, snap, KPIsTTL); err != nil {
			return fmt.Errorf("flush snapshot %s: %w", snap.Host, err)
		}
		if !snap.Workload.IsEmpty() {
			wKey := "snapshot:" + snap.Workload.Key()
			if err := s.set(wKey, snap, KPIsTTL); err != nil {
				return fmt.Errorf("flush snapshot workload %s: %w", snap.Workload.Key(), err)
			}
		}
	}
	return nil
}

// Close shuts the database
func (s *Store) Close() error {
	return s.db.Close()
}

// RunGC runs value log garbage collection
func (s *Store) RunGC() error {
	return s.db.RunValueLogGC(0.5)
}

// BadgerStats holds lightweight BadgerDB diagnostics.
type BadgerStats struct {
	DiskBytes     int64 `json:"disk_bytes"`
	VlogSizeBytes int64 `json:"vlog_size_bytes"`
	NumTables     int   `json:"num_tables"`
	Keys          int64 `json:"keys"`
}

// Stats returns a snapshot of BadgerDB size and table metrics.
func (s *Store) Stats() BadgerStats {
	lsm, vlog := s.db.Size()
	var tables int
	for _, lvl := range s.db.Levels() {
		tables += lvl.NumTables
	}
	// Estimate key count from in-memory snapshot map as a cheap proxy.
	s.snapshotsMu.RLock()
	keys := int64(len(s.snapshots))
	s.snapshotsMu.RUnlock()
	return BadgerStats{
		DiskBytes:     lsm,
		VlogSizeBytes: vlog,
		NumTables:     tables,
		Keys:          keys,
	}
}

// --- Generic set/get helpers ---

func (s *Store) set(key string, value interface{}, ttl time.Duration) error {
	data, err := json.Marshal(value)
	if err != nil {
		return fmt.Errorf("marshal: %w", err)
	}
	return s.setRaw(key, data, ttl)
}

// setRaw writes pre-encoded bytes verbatim — used where the caller already
// holds a JSON payload and a second json.Marshal([]byte) would double-encode
// it (base64-wrapping real JSON instead of storing it directly).
func (s *Store) setRaw(key string, data []byte, ttl time.Duration) error {
	return s.db.Update(func(txn *badger.Txn) error {
		entry := badger.NewEntry([]byte(key), data)
		if ttl > 0 {
			entry = entry.WithTTL(ttl)
		}
		return txn.SetEntry(entry)
	})
}

func (s *Store) get(key string, dest interface{}) error {
	return s.db.View(func(txn *badger.Txn) error {
		item, err := txn.Get([]byte(key))
		if err != nil {
			return err
		}
		return item.Value(func(val []byte) error {
			return json.Unmarshal(val, dest)
		})
	})
}

// getRaw returns a copy of the raw value stored under key.
func (s *Store) getRaw(key string) ([]byte, error) {
	var out []byte
	err := s.db.View(func(txn *badger.Txn) error {
		item, err := txn.Get([]byte(key))
		if err != nil {
			return err
		}
		out, err = item.ValueCopy(nil)
		return err
	})
	return out, err
}

func (s *Store) delete(key string) error {
	return s.db.Update(func(txn *badger.Txn) error {
		return txn.Delete([]byte(key))
	})
}

// listByPrefix returns all values under a given key prefix
func (s *Store) listByPrefix(prefix string, dest func(key, val []byte) error) error {
	return s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchSize = 100
		it := txn.NewIterator(opts)
		defer it.Close()

		pfx := []byte(prefix)
		for it.Seek(pfx); it.ValidForPrefix(pfx); it.Next() {
			item := it.Item()
			key := item.KeyCopy(nil)
			err := item.Value(func(val []byte) error {
				return dest(key, val)
			})
			if err != nil {
				return err
			}
		}
		return nil
	})
}

// --- Metric storage ---
// Key schema: m:{host}:{metric}:{ts}
func tsKey(prefix string, ts time.Time) string {
	return fmt.Sprintf("%s%020d", prefix, ts.UnixNano())
}

// PutMetric stores a single metric value
func (s *Store) PutMetric(host, metric string, ts time.Time, value float64) error {
	prefix := fmt.Sprintf("m:%s:%s:", host, metric)
	key := tsKey(prefix, ts)
	return s.set(key, value, MetricsTTL)
}

// GetMetric retrieves a single metric value
func (s *Store) GetMetric(host, metric string, ts time.Time) (float64, error) {
	prefix := fmt.Sprintf("m:%s:%s:", host, metric)
	key := tsKey(prefix, ts)
	var v float64
	err := s.get(key, &v)
	return v, err
}

// ListMetrics retrieves metric values within [from, to]
func (s *Store) ListMetrics(host, metric string, from, to time.Time) ([]MetricSample, error) {
	prefix := fmt.Sprintf("m:%s:%s:", host, metric)
	return s.rangeQueryMetrics(prefix, from, to)
}

// SaveMetric is a wrapper for backward compatibility
func (s *Store) SaveMetric(host, name string, value float64, ts time.Time) error {
	return s.PutMetric(host, name, ts, value)
}

// MetricSample is a timestamp-value pair
type MetricSample struct {
	Timestamp time.Time `json:"timestamp"`
	Value     float64   `json:"value"`
}

// TimeValue is an alias for MetricSample for backward compatibility with retention engine
type TimeValue MetricSample

// GetMetricRange is a wrapper for backward compatibility
func (s *Store) GetMetricRange(host, metric string, from, to time.Time) ([]TimeValue, error) {
	samples, err := s.ListMetrics(host, metric, from, to)
	if err != nil {
		return nil, err
	}
	res := make([]TimeValue, len(samples))
	for i, s := range samples {
		res[i] = TimeValue(s)
	}
	return res, nil
}

// GetKPIRange returns KPI data for the given host/name window.
// It first tries raw keys (kpi:{name}:{host}:); if the raw bucket is empty
// because compaction has already promoted the data, it falls back to the
// 5-minute rollup tier (kr5:{name}:{host}:).
func (s *Store) GetKPIRange(host, name string, from, to time.Time) ([]TimeValue, error) {
	samples, err := s.ListKPI(name, host, from, to)
	if err != nil {
		return nil, err
	}
	if len(samples) > 0 {
		res := make([]TimeValue, len(samples))
		for i, sv := range samples {
			res[i] = TimeValue{Timestamp: sv.Timestamp, Value: sv.Value}
		}
		return res, nil
	}
	// Raw data was compacted; try the 5-min rollup tier.
	// KPI rollup keys mirror the raw schema: kr5:{name}:{host}:{ts}.
	return s.rangeQuery(fmt.Sprintf("kr5:%s:%s:", name, host), from, to, 0)
}

// rangeQuery is a generic Seek-based range scan for backward compatibility
func (s *Store) rangeQuery(prefix string, from, to time.Time, _ time.Duration) ([]TimeValue, error) {
	// This is a bit of a hack, but should work for compatibility
	// We can use the existing ListMetrics/ListKPI logic
	// ... Actually, rangeQuery is called by getRollup.
	// I'll re-implement rangeQuery with the new schema.
	seekKey := []byte(tsKey(prefix, from))
	endKey := []byte(tsKey(prefix, to))
	pfxBytes := []byte(prefix)

	var results []TimeValue
	err := s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchSize = 100
		it := txn.NewIterator(opts)
		defer it.Close()

		for it.Seek(seekKey); it.Valid(); it.Next() {
			item := it.Item()
			k := item.Key()
			if string(k) > string(endKey) || !hasPrefix(k, pfxBytes) {
				break
			}
			keyStr := string(k)
			nanoStr := keyStr[len(prefix):]
			nanos, _ := strconv.ParseInt(nanoStr, 10, 64)
			ts := time.Unix(0, nanos)

			var v float64
			item.Value(func(val []byte) error {
				return json.Unmarshal(val, &v)
			})
			results = append(results, TimeValue{Timestamp: ts, Value: v})
		}
		return nil
	})
	return results, err
}

// rangeQueryMetrics is a Seek-based range scan for metric keys
func (s *Store) rangeQueryMetrics(prefix string, from, to time.Time) ([]MetricSample, error) {
	seekKey := []byte(tsKey(prefix, from))
	endKey := []byte(tsKey(prefix, to))
	pfxBytes := []byte(prefix)

	var results []MetricSample
	err := s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchSize = 100
		it := txn.NewIterator(opts)
		defer it.Close()

		for it.Seek(seekKey); it.Valid(); it.Next() {
			item := it.Item()
			k := item.Key()
			if string(k) > string(endKey) || !hasPrefix(k, pfxBytes) {
				break
			}

			keyStr := string(k)
			nanoStr := keyStr[len(prefix):]
			nanos, _ := strconv.ParseInt(nanoStr, 10, 64)
			ts := time.Unix(0, nanos)

			var v float64
			item.Value(func(val []byte) error {
				return json.Unmarshal(val, &v)
			})
			results = append(results, MetricSample{Timestamp: ts, Value: v})
		}
		return nil
	})
	return results, err
}

func hasPrefix(key, prefix []byte) bool {
	if len(key) < len(prefix) {
		return false
	}
	for i, b := range prefix {
		if key[i] != b {
			return false
		}
	}
	return true
}

// --- KPI storage ---
// Key schema: kpi:{name}:{host}:{ts}

func (s *Store) PutKPI(name, host string, ts time.Time, value float64) error {
	prefix := fmt.Sprintf("kpi:%s:%s:", name, host)
	key := tsKey(prefix, ts)
	return s.set(key, value, KPIsTTL)
}

func (s *Store) ListKPI(name, host string, from, to time.Time) ([]KPISample, error) {
	prefix := fmt.Sprintf("kpi:%s:%s:", name, host)
	return s.rangeQueryKPI(prefix, from, to)
}

type KPISample struct {
	Timestamp time.Time `json:"timestamp"`
	Value     float64   `json:"value"`
}

func (s *Store) rangeQueryKPI(prefix string, from, to time.Time) ([]KPISample, error) {
	seekKey := []byte(tsKey(prefix, from))
	endKey := []byte(tsKey(prefix, to))
	pfxBytes := []byte(prefix)

	var results []KPISample
	err := s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchSize = 100
		it := txn.NewIterator(opts)
		defer it.Close()

		for it.Seek(seekKey); it.Valid(); it.Next() {
			item := it.Item()
			k := item.Key()
			if string(k) > string(endKey) || !hasPrefix(k, pfxBytes) {
				break
			}
			keyStr := string(k)
			nanoStr := keyStr[len(prefix):]
			nanos, _ := strconv.ParseInt(nanoStr, 10, 64)
			ts := time.Unix(0, nanos)

			var v float64
			item.Value(func(val []byte) error {
				return json.Unmarshal(val, &v)
			})
			results = append(results, KPISample{Timestamp: ts, Value: v})
		}
		return nil
	})
	return results, err
}

// --- Failure history ---
//
//	ff:{workload}:{ts}   failure time of a workload   35d
const failureTTL = 35 * 24 * time.Hour

// PutFailure stores the time of one workload failure.
func (s *Store) PutFailure(workload string, at time.Time) error {
	return s.set(tsKey("ff:"+workload+":", at), at.UnixNano(), failureTTL)
}

// ListFailures returns failure times per workload, oldest first.
func (s *Store) ListFailures() (map[string][]time.Time, error) {
	out := map[string][]time.Time{}
	err := s.listByPrefix("ff:", func(key, val []byte) error {
		var nanos int64
		if err := json.Unmarshal(val, &nanos); err != nil {
			return err
		}
		name := strings.TrimPrefix(string(key), "ff:")
		cut := strings.LastIndex(name, ":")
		if cut < 0 {
			return fmt.Errorf("failure key %q has no timestamp", key)
		}
		workload := name[:cut]
		out[workload] = append(out[workload], time.Unix(0, nanos).UTC())
		return nil
	})
	return out, err
}

// Outcome is a failure and how early it was warned.
type Outcome struct {
	At   time.Time
	Lead time.Duration
}

// PutOutcome stores one failure outcome under fo:{ts}, with the failure retention.
func (s *Store) PutOutcome(at time.Time, lead time.Duration) error {
	return s.set(tsKey("fo:", at), Outcome{At: at, Lead: lead}, failureTTL)
}

// ListOutcomes returns the stored outcomes, oldest first.
func (s *Store) ListOutcomes() ([]Outcome, error) {
	var out []Outcome
	err := s.listByPrefix("fo:", func(_, val []byte) error {
		var outcome Outcome
		if err := json.Unmarshal(val, &outcome); err != nil {
			return err
		}
		out = append(out, outcome)
		return nil
	})
	return out, err
}

// --- Failure journal ---
//
//	fj:{start ts}:{id}   one failure, typed, with its episode end   400d
const journalTTL = 400 * 24 * time.Hour

// PutJournal stores a journal entry; the same entry written again, such as an
// episode that ended, replaces it.
func (s *Store) PutJournal(e journal.Entry) error {
	return s.set(fmt.Sprintf("fj:%020d:%s", e.Start.UnixNano(), e.ID), e, journalTTL)
}

// ListJournal returns the journal entries that started at or after since,
// oldest first.
func (s *Store) ListJournal(since time.Time) ([]journal.Entry, error) {
	var out []journal.Entry
	err := s.listByPrefix("fj:", func(_, val []byte) error {
		var e journal.Entry
		if err := json.Unmarshal(val, &e); err != nil {
			return err
		}
		if !e.Start.Before(since) {
			out = append(out, e)
		}
		return nil
	})
	return out, err
}

// --- Alert outcomes ---
//
//	al:{first seen ts}:{id}   one alert shown and its outcome   400d
const alertTTL = 400 * 24 * time.Hour

// PutAlert stores an alert; the same alert written again, once resolved,
// replaces it.
func (s *Store) PutAlert(a outcomes.Alert) error {
	return s.set(fmt.Sprintf("al:%020d:%s", a.FirstSeen.UnixNano(), a.ID), a, alertTTL)
}

// ListAlerts returns the alerts first seen at or after since, oldest first.
func (s *Store) ListAlerts(since time.Time) ([]outcomes.Alert, error) {
	var out []outcomes.Alert
	err := s.listByPrefix("al:", func(_, val []byte) error {
		var a outcomes.Alert
		if err := json.Unmarshal(val, &a); err != nil {
			return err
		}
		if !a.FirstSeen.Before(since) {
			out = append(out, a)
		}
		return nil
	})
	return out, err
}

// --- Feedback ---
//
//	fb:{alert id}   a person's verdict on an alert, the latest one   400d
const feedbackTTL = 400 * 24 * time.Hour

// PutFeedback stores a verdict; a new verdict on the same alert replaces it.
func (s *Store) PutFeedback(f outcomes.Feedback) error {
	return s.set("fb:"+f.AlertID, f, feedbackTTL)
}

// GetFeedback returns the verdict on an alert, if one was given.
func (s *Store) GetFeedback(alertID string) (outcomes.Feedback, bool, error) {
	var f outcomes.Feedback
	err := s.get("fb:"+alertID, &f)
	if errors.Is(err, badger.ErrKeyNotFound) {
		return outcomes.Feedback{}, false, nil
	}
	return f, err == nil, err
}

// ListFeedback returns every verdict stored.
func (s *Store) ListFeedback() ([]outcomes.Feedback, error) {
	var out []outcomes.Feedback
	err := s.listByPrefix("fb:", func(_, val []byte) error {
		var f outcomes.Feedback
		if err := json.Unmarshal(val, &f); err != nil {
			return err
		}
		out = append(out, f)
		return nil
	})
	return out, err
}

// --- Event log ---
//
//	ev:{first ts}:{id}        one group of repeats of an object and reason
//	evl:{minute ts}:{ns}      events of a namespace the avalanche cap dropped
//	evmark                    time of the latest event recorded, for restarts
//
// EventLogTTL is 35 days: measured on the lab over 24 hours, 2,419 events made
// 581 stored groups in 210 KB, about 7.4 MB over 35 days.
const EventLogTTL = 35 * 24 * time.Hour

// PutEventGroup stores a group; the same group written again replaces it.
func (s *Store) PutEventGroup(g eventlog.Group) error {
	return s.set(fmt.Sprintf("ev:%020d:%s", g.First.UnixNano(), g.ID), g, EventLogTTL)
}

// PutEventLoss stores what the cap dropped in one namespace and minute.
func (s *Store) PutEventLoss(l eventlog.Loss) error {
	return s.set(fmt.Sprintf("evl:%020d:%s", l.Minute.UnixNano(), l.Namespace), l, EventLogTTL)
}

// PutEventMark stores the time of the latest event recorded.
func (s *Store) PutEventMark(t time.Time) error { return s.set("evmark", t, 0) }

// EventMark returns the stored time of the latest event recorded.
func (s *Store) EventMark() (time.Time, bool, error) {
	var t time.Time
	err := s.get("evmark", &t)
	if errors.Is(err, badger.ErrKeyNotFound) {
		return time.Time{}, false, nil
	}
	return t, err == nil, err
}

// ListEventGroups returns the groups whose last occurrence is at or after
// since, and that began at or before until, oldest first.
func (s *Store) ListEventGroups(since, until time.Time) ([]eventlog.Group, error) {
	var out []eventlog.Group
	err := s.listByPrefix("ev:", func(_, val []byte) error {
		var g eventlog.Group
		if err := json.Unmarshal(val, &g); err != nil {
			return err
		}
		if !g.Last.Before(since) && !g.First.After(until) {
			out = append(out, g)
		}
		return nil
	})
	return out, err
}

// ListEventLosses returns the cap losses at or after since.
func (s *Store) ListEventLosses(since time.Time) ([]eventlog.Loss, error) {
	var out []eventlog.Loss
	err := s.listByPrefix("evl:", func(_, val []byte) error {
		var l eventlog.Loss
		if err := json.Unmarshal(val, &l); err != nil {
			return err
		}
		if !l.Minute.Before(since) {
			out = append(out, l)
		}
		return nil
	})
	return out, err
}

// PrefixSize returns how many records a key prefix holds and their value bytes.
func (s *Store) PrefixSize(prefix string) (records, bytes int, err error) {
	err = s.listByPrefix(prefix, func(_, val []byte) error {
		records++
		bytes += len(val)
		return nil
	})
	return records, bytes, err
}

// --- Snapshots ---
//
//	fs:{ts}:{id}          one snapshot without its shared node metrics, snappy
//	fsm:{ts}:{id}         its index entry: trigger, category, sizes, statuses
//	fsn:{node}:{slot ts}  node metrics shared by the snapshots of a 10 min slot
//
// Retention by category (owner, 2026-11-29). A snapshot with human feedback
// has no expiry and is never removed by the size cap.
const (
	SnapshotTTLScored     = 400 * 24 * time.Hour
	SnapshotTTLDetectOnly = 90 * 24 * time.Hour
	SnapshotTTLUnscorable = 7 * 24 * time.Hour
	// NodePartTTL covers the longest category; parts no snapshot refers to
	// are removed by EnforceSnapshotCap.
	NodePartTTL = SnapshotTTLScored
)

// SnapshotTTL returns how long a snapshot of a category is kept.
func SnapshotTTL(category string) time.Duration {
	switch category {
	case snapshot.CategoryScored:
		return SnapshotTTLScored
	case snapshot.CategoryUnscorable:
		return SnapshotTTLUnscorable
	}
	return SnapshotTTLDetectOnly
}

// SnapshotMeta indexes one stored snapshot.
type SnapshotMeta struct {
	ID              string             `json:"id"`
	Trigger         string             `json:"trigger"`
	TriggerID       string             `json:"triggerId,omitempty"`
	Mode            string             `json:"mode"`
	Category        string             `json:"category"`
	Level           string             `json:"level"`
	Target          string             `json:"target"`
	At              time.Time          `json:"at"`
	RawBytes        int                `json:"rawBytes"`
	CompressedBytes int                `json:"compressedBytes"`
	Families        map[string]string  `json:"families"`
	NodeRefs        []snapshot.NodeRef `json:"nodeRefs,omitempty"`
	Feedback        bool               `json:"feedback,omitempty"`
}

func snapshotKey(m SnapshotMeta) string { return fmt.Sprintf("%020d:%s", m.At.UnixNano(), m.ID) }

func nodePartKey(node string, slot time.Time) string {
	return fmt.Sprintf("fsn:%s:%020d", node, slot.UnixNano())
}

// PutSnapshot stores a snapshot without its shared node metrics, compressed,
// and its index entry, kept as long as its category says.
func (s *Store) PutSnapshot(meta SnapshotMeta, snap snapshot.Snapshot) error {
	raw, err := json.Marshal(snapshot.Strip(snap))
	if err != nil {
		return fmt.Errorf("encode snapshot: %w", err)
	}
	compressed := snappy.Encode(nil, raw)
	meta.RawBytes, meta.CompressedBytes, meta.NodeRefs = len(raw), len(compressed), snap.NodeRefs
	if !meta.Feedback && meta.TriggerID != "" {
		// Feedback can come before a queued snapshot is written.
		_, given, err := s.GetFeedback(meta.TriggerID)
		if err != nil {
			return err
		}
		meta.Feedback = given
	}
	ttl := SnapshotTTL(meta.Category)
	if meta.Feedback {
		ttl = 0
	}
	if err := s.setRaw("fs:"+snapshotKey(meta), compressed, ttl); err != nil {
		return err
	}
	if err := s.set("fsm:"+snapshotKey(meta), meta, ttl); err != nil {
		return err
	}
	if meta.Feedback {
		return s.keepNodeParts(meta.NodeRefs)
	}
	return nil
}

// keepNodeParts removes the expiry of the node parts a kept snapshot uses.
func (s *Store) keepNodeParts(refs []snapshot.NodeRef) error {
	for _, r := range refs {
		raw, err := s.getRaw(nodePartKey(r.Node, r.Slot))
		if errors.Is(err, badger.ErrKeyNotFound) {
			continue
		}
		if err != nil {
			return err
		}
		if err := s.setRaw(nodePartKey(r.Node, r.Slot), raw, 0); err != nil {
			return err
		}
	}
	return nil
}

// PutNodePart stores the node metrics of one node and slot.
func (s *Store) PutNodePart(p snapshot.NodePart) error {
	raw, err := json.Marshal(p)
	if err != nil {
		return err
	}
	return s.setRaw(nodePartKey(p.Node, p.Slot), snappy.Encode(nil, raw), NodePartTTL)
}

// GetNodePart returns the node metrics of one node and slot.
func (s *Store) GetNodePart(node string, slot time.Time) (snapshot.NodePart, bool, error) {
	compressed, err := s.getRaw(nodePartKey(node, slot))
	if errors.Is(err, badger.ErrKeyNotFound) {
		return snapshot.NodePart{}, false, nil
	}
	if err != nil {
		return snapshot.NodePart{}, false, err
	}
	raw, err := snappy.Decode(nil, compressed)
	if err != nil {
		return snapshot.NodePart{}, false, err
	}
	var p snapshot.NodePart
	if err := json.Unmarshal(raw, &p); err != nil {
		return snapshot.NodePart{}, false, err
	}
	return p, true, nil
}

// ListSnapshots returns the index entries of snapshots taken at or after since.
func (s *Store) ListSnapshots(since time.Time) ([]SnapshotMeta, error) {
	var out []SnapshotMeta
	err := s.listByPrefix("fsm:", func(_, val []byte) error {
		var m SnapshotMeta
		if err := json.Unmarshal(val, &m); err != nil {
			return err
		}
		if !m.At.Before(since) {
			out = append(out, m)
		}
		return nil
	})
	return out, err
}

func (s *Store) snapshotMeta(id string) (SnapshotMeta, bool, error) {
	var found SnapshotMeta
	ok := false
	err := s.listByPrefix("fsm:", func(_, val []byte) error {
		var m SnapshotMeta
		if err := json.Unmarshal(val, &m); err == nil && m.ID == id {
			found, ok = m, true
		}
		return nil
	})
	return found, ok, err
}

// GetSnapshot returns the JSON of the snapshot with this id, rebuilt with its
// shared node metrics.
func (s *Store) GetSnapshot(id string) ([]byte, bool, error) {
	meta, ok, err := s.snapshotMeta(id)
	if err != nil || !ok {
		return nil, false, err
	}
	compressed, err := s.getRaw("fs:" + snapshotKey(meta))
	if err != nil {
		return nil, false, err
	}
	raw, err := snappy.Decode(nil, compressed)
	if err != nil {
		return nil, false, fmt.Errorf("decode snapshot: %w", err)
	}
	if len(meta.NodeRefs) == 0 {
		return raw, true, nil
	}
	var snap snapshot.Snapshot
	if err := json.Unmarshal(raw, &snap); err != nil {
		return nil, false, err
	}
	var parts []snapshot.NodePart
	for _, r := range meta.NodeRefs {
		if p, ok, err := s.GetNodePart(r.Node, r.Slot); err == nil && ok {
			parts = append(parts, p)
		}
	}
	out, err := json.Marshal(snapshot.Rebuild(snap, parts))
	return out, err == nil, err
}

// MarkSnapshotFeedback keeps the snapshots of an alert or failure that a
// person gave feedback on forever, with their node parts.
func (s *Store) MarkSnapshotFeedback(triggerID string) (int, error) {
	metas, err := s.ListSnapshots(time.Time{})
	if err != nil {
		return 0, err
	}
	marked := 0
	for _, m := range metas {
		if m.TriggerID != triggerID || m.Feedback {
			continue
		}
		compressed, err := s.getRaw("fs:" + snapshotKey(m))
		if err != nil {
			return marked, err
		}
		m.Feedback = true
		if err := s.setRaw("fs:"+snapshotKey(m), compressed, 0); err != nil {
			return marked, err
		}
		if err := s.set("fsm:"+snapshotKey(m), m, 0); err != nil {
			return marked, err
		}
		if err := s.keepNodeParts(m.NodeRefs); err != nil {
			return marked, err
		}
		marked++
	}
	return marked, nil
}

// CapResult is what one enforcement of the size cap did.
type CapResult struct {
	Bytes, Limit, Deleted, FreedBytes, OrphanParts int
	ProtectedOverCap                               bool
}

// capOrder ranks categories from the first to delete to the last.
var capOrder = map[string]int{snapshot.CategoryUnscorable: 0, snapshot.CategoryDetectOnly: 1, snapshot.CategoryScored: 2}

// EnforceSnapshotCap keeps snapshots and node parts under limit bytes: it
// deletes unscorable snapshots first, then detect-only, then scored, oldest
// first in each, never one with feedback, then the node parts no snapshot
// refers to. ProtectedOverCap reports that snapshots with feedback alone
// exceed the limit.
func (s *Store) EnforceSnapshotCap(limit int) (CapResult, error) {
	res := CapResult{Limit: limit}
	metas, err := s.ListSnapshots(time.Time{})
	if err != nil {
		return res, err
	}
	partBytes := map[string]int{}
	err = s.listByPrefix("fsn:", func(k, val []byte) error {
		partBytes[string(k)] = len(val)
		return nil
	})
	if err != nil {
		return res, err
	}
	for _, m := range metas {
		res.Bytes += m.CompressedBytes
	}
	for _, b := range partBytes {
		res.Bytes += b
	}
	sort.SliceStable(metas, func(i, j int) bool {
		if capOrder[metas[i].Category] != capOrder[metas[j].Category] {
			return capOrder[metas[i].Category] < capOrder[metas[j].Category]
		}
		return metas[i].At.Before(metas[j].At)
	})
	kept := map[string]bool{}
	for _, m := range metas {
		if res.Bytes > limit && !m.Feedback {
			if err := s.delete("fs:" + snapshotKey(m)); err != nil {
				return res, err
			}
			if err := s.delete("fsm:" + snapshotKey(m)); err != nil {
				return res, err
			}
			res.Bytes -= m.CompressedBytes
			res.FreedBytes += m.CompressedBytes
			res.Deleted++
			continue
		}
		for _, r := range m.NodeRefs {
			kept[nodePartKey(r.Node, r.Slot)] = true
		}
	}
	for key, b := range partBytes {
		if kept[key] {
			continue
		}
		if err := s.delete(key); err != nil {
			return res, err
		}
		res.Bytes -= b
		res.FreedBytes += b
		res.OrphanParts++
	}
	res.ProtectedOverCap = res.Bytes > limit
	return res, nil
}

// --- Failure mode tracker state ---
//
//	fts:state   recent readings of the failure mode tracker   1h
//
// One record, rewritten every minute and at shutdown, so an engine restart does
// not start every forecast from scratch.
const (
	trackerStateKey = "fts:state"
	trackerStateTTL = time.Hour
)

// PutTrackerState replaces the saved tracker state with data.
func (s *Store) PutTrackerState(data []byte) error {
	return s.setRaw(trackerStateKey, data, trackerStateTTL)
}

// GetTrackerState returns the saved tracker state, or nil when there is none.
func (s *Store) GetTrackerState() ([]byte, error) {
	var out []byte
	err := s.db.View(func(txn *badger.Txn) error {
		item, err := txn.Get([]byte(trackerStateKey))
		if err == badger.ErrKeyNotFound {
			return nil
		}
		if err != nil {
			return err
		}
		out, err = item.ValueCopy(nil)
		return err
	})
	return out, err
}

// --- Infra signal history (v8.0 Infrastructure & Cluster Intelligence Layer) ---
// Key schema (docs/v8.0.0/RUPTURA-PLATFORM-EXTENSION.md §6.4, additive-only,
// never change existing prefixes):
//
//	is:{group}:{scope}:{ns}:{kind}:{name}:{signal}:{ts}   raw object signal   7d
//	is5:  / is1h:                                          rollups            35d / 400d
//	gh:{group}:{ns}:{ts}                                   group health       35d
//	gni:{group}:{ts}                                       group noise index  35d
//	prop:{ts}                                              CGPM snapshot      24h
const (
	InfraSignalsTTL = 7 * 24 * time.Hour
	GroupHealthTTL  = 35 * 24 * time.Hour
	GroupNoiseTTL   = 35 * 24 * time.Hour
	PropagationTTL  = 24 * time.Hour
)

// PutInfraSignal stores one raw dual-axis object signal value.
func (s *Store) PutInfraSignal(group, scope, ns, kind, name, signal string, ts time.Time, value float64) error {
	prefix := fmt.Sprintf("is:%s:%s:%s:%s:%s:%s:", group, scope, ns, kind, name, signal)
	key := tsKey(prefix, ts)
	return s.set(key, value, InfraSignalsTTL)
}

// ListInfraSignal retrieves raw object signal values within [from, to].
func (s *Store) ListInfraSignal(group, scope, ns, kind, name, signal string, from, to time.Time) ([]MetricSample, error) {
	prefix := fmt.Sprintf("is:%s:%s:%s:%s:%s:%s:", group, scope, ns, kind, name, signal)
	return s.rangeQueryMetrics(prefix, from, to)
}

// PutGroupHealth stores one GroupSnapshot.Health value for a group within a
// namespace ("" for cluster-scoped groups).
func (s *Store) PutGroupHealth(group, ns string, ts time.Time, health float64) error {
	prefix := fmt.Sprintf("gh:%s:%s:", group, ns)
	key := tsKey(prefix, ts)
	return s.set(key, health, GroupHealthTTL)
}

// ListGroupHealth retrieves group health history within [from, to] — the
// timeline behind GET /api/v2/infra/groups/{group}/history.
func (s *Store) ListGroupHealth(group, ns string, from, to time.Time) ([]MetricSample, error) {
	prefix := fmt.Sprintf("gh:%s:%s:", group, ns)
	return s.rangeQueryMetrics(prefix, from, to)
}

// PutGroupNoise stores one GroupSnapshot.GNI (Group Noise Index) value,
// cluster-wide per group (not namespace-scoped, per the design's key schema).
func (s *Store) PutGroupNoise(group string, ts time.Time, gni float64) error {
	prefix := fmt.Sprintf("gni:%s:", group)
	key := tsKey(prefix, ts)
	return s.set(key, gni, GroupNoiseTTL)
}

// ListGroupNoise retrieves group noise index history within [from, to].
func (s *Store) ListGroupNoise(group string, from, to time.Time) ([]MetricSample, error) {
	prefix := fmt.Sprintf("gni:%s:", group)
	return s.rangeQueryMetrics(prefix, from, to)
}

// PutPropagationSnapshot stores one CGPM tick's propagation result payload
// (JSON-encoded by the caller — the dag package owns the shape).
func (s *Store) PutPropagationSnapshot(ts time.Time, payload []byte) error {
	key := tsKey("prop:", ts)
	// payload is already-encoded JSON (the dag package's caller marshals it) —
	// setRaw avoids double-encoding it through s.set's own json.Marshal.
	return s.setRaw(key, payload, PropagationTTL)
}

// ListPropagationSnapshots retrieves raw CGPM snapshot payloads within [from, to].
func (s *Store) ListPropagationSnapshots(from, to time.Time) ([][]byte, error) {
	prefix := "prop:"
	seekKey := []byte(tsKey(prefix, from))
	endKey := []byte(tsKey(prefix, to))

	var results [][]byte
	err := s.listByPrefix(prefix, func(key, val []byte) error {
		if string(key) < string(seekKey) || string(key) > string(endKey) {
			return nil
		}
		results = append(results, val)
		return nil
	})
	return results, err
}

// --- Rupture events ---
// Key schema: r:{id}

func (s *Store) PutRupture(id string, payload []byte) error {
	return s.set(fmt.Sprintf("r:%s", id), payload, MetricsTTL)
}

func (s *Store) GetRupture(id string) ([]byte, error) {
	var payload []byte
	err := s.get(fmt.Sprintf("r:%s", id), &payload)
	return payload, err
}

// Key schema: r:{host}:history:{ts}

func (s *Store) PutRuptureHistory(host string, ts time.Time, payload []byte) error {
	prefix := fmt.Sprintf("r:%s:history:", host)
	key := tsKey(prefix, ts)
	return s.set(key, payload, MetricsTTL)
}

func (s *Store) ListRuptureHistory(host string, from, to time.Time) ([][]byte, error) {
	prefix := fmt.Sprintf("r:%s:history:", host)
	seekKey := []byte(tsKey(prefix, from))
	endKey := []byte(tsKey(prefix, to))

	var results [][]byte
	err := s.listByPrefix(prefix, func(key, val []byte) error {
		if string(key) < string(seekKey) || string(key) > string(endKey) {
			return nil
		}
		results = append(results, val)
		return nil
	})
	return results, err
}

// --- Actions ---
// Key schema: ac:{id}

func (s *Store) PutAction(id string, payload []byte) error {
	return s.set(fmt.Sprintf("ac:%s", id), payload, MetricsTTL)
}

func (s *Store) GetAction(id string) ([]byte, error) {
	var payload []byte
	err := s.get(fmt.Sprintf("ac:%s", id), &payload)
	return payload, err
}

func (s *Store) ListActions() ([][]byte, error) {
	var results [][]byte
	err := s.listByPrefix("ac:", func(_, val []byte) error {
		results = append(results, val)
		return nil
	})
	return results, err
}

// --- Context entries ---
// Key schema: ctx:{id}

func (s *Store) PutContext(id string, payload []byte) error {
	return s.set(fmt.Sprintf("ctx:%s", id), payload, 0)
}

func (s *Store) GetContext(id string) ([]byte, error) {
	var payload []byte
	err := s.get(fmt.Sprintf("ctx:%s", id), &payload)
	return payload, err
}

func (s *Store) DeleteContext(id string) error {
	return s.delete(fmt.Sprintf("ctx:%s", id))
}

func (s *Store) ListContexts() ([][]byte, error) {
	var results [][]byte
	err := s.listByPrefix("ctx:", func(_, val []byte) error {
		results = append(results, val)
		return nil
	})
	return results, err
}

// --- Suppressions ---
// Key schema: sup:{id}

func (s *Store) PutSuppression(id string, payload []byte) error {
	return s.set(fmt.Sprintf("sup:%s", id), payload, 0)
}

func (s *Store) DeleteSuppression(id string) error {
	return s.delete(fmt.Sprintf("sup:%s", id))
}

func (s *Store) ListSuppressions() ([][]byte, error) {
	var results [][]byte
	err := s.listByPrefix("sup:", func(_, val []byte) error {
		results = append(results, val)
		return nil
	})
	return results, err
}

// --- JWT Token Revocation (blocklist) ---
// Key schema: rev:{jti}   — value is empty, TTL = remaining token lifetime.
// Auth middleware checks this list before accepting a JWT.

// RevokeToken adds a token JTI to the blocklist with the given TTL.
// TTL should equal the token's remaining lifetime so Badger GCs the entry automatically.
func (s *Store) RevokeToken(jti string, ttl time.Duration) error {
	if jti == "" || ttl <= 0 {
		return nil
	}
	return s.set(fmt.Sprintf("rev:%s", jti), struct{}{}, ttl)
}

// IsTokenRevoked returns true if the JTI is in the blocklist.
func (s *Store) IsTokenRevoked(jti string) bool {
	var dummy struct{}
	err := s.get(fmt.Sprintf("rev:%s", jti), &dummy)
	return err == nil // key exists → revoked
}

// GetStore returns the store itself, for StorageBackend compatibility
func (s *Store) GetStore() *Store { return s }

// --- Log storage ---
// Key: l:{service}:{20-digit-zero-padded-unix-ns}

// sanitizeKeySegment removes Badger key namespace separators from user-supplied input.
// Prevents key injection attacks where a crafted service name or trace ID could
// escape its intended key prefix (e.g. "l::" or "sp:" embedded in a service name).
func sanitizeKeySegment(s string) string {
	return strings.NewReplacer(":", "_", "/", "_", "\\", "_").Replace(s)
}

// SaveLog persists a structured log entry
func (s *Store) SaveLog(service string, entry interface{}, ts time.Time) error {
	prefix := fmt.Sprintf("l:%s:", sanitizeKeySegment(service))
	key := tsKey(prefix, ts)
	return s.set(key, entry, LogsTTL)
}

// QueryLogs returns log entries for a service in the given time range (newest first, up to limit).
// When service is empty, all log namespaces are scanned using the common "l:" prefix.
func (s *Store) QueryLogs(service string, from, to time.Time, limit int) ([]json.RawMessage, error) {
	var prefix, startKey, endKey string
	if service == "" {
		prefix = "l:"
		startKey = tsKey("l::", from)
		endKey = "l:~"
	} else {
		svc := sanitizeKeySegment(service)
		prefix = fmt.Sprintf("l:%s:", svc)
		startKey = tsKey(prefix, from)
		endKey = tsKey(prefix, to)
	}
	return s.queryLogsRaw(prefix, startKey, endKey, service != "", from, to, limit)
}

// queryLogsRaw is the shared implementation used by both Store.QueryLogs and
// OrgStore.QueryLogs. Callers supply fully-formed prefix/start/end keys.
func (s *Store) queryLogsRaw(prefix, startKey, endKey string, filterTime bool, _, _ time.Time, limit int) ([]json.RawMessage, error) {
	var results []json.RawMessage
	err := s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchSize = 100
		it := txn.NewIterator(opts)
		defer it.Close()

		for it.Seek([]byte(prefix)); it.Valid(); it.Next() {
			item := it.Item()
			key := string(item.Key())
			if !strings.HasPrefix(key, prefix) {
				break
			}
			if filterTime && (key < startKey || key >= endKey) {
				if key >= endKey {
					break
				}
				continue
			}
			err := item.Value(func(val []byte) error {
				cp := make([]byte, len(val))
				copy(cp, val)
				results = append(results, json.RawMessage(cp))
				return nil
			})
			if err != nil {
				return err
			}
			if limit > 0 && len(results) >= limit {
				break
			}
		}
		return nil
	})
	// Reverse so newest entries are first
	for i, j := 0, len(results)-1; i < j; i, j = i+1, j-1 {
		results[i], results[j] = results[j], results[i]
	}
	return results, err
}

// QueryAllLogs returns logs across all services in time range
func (s *Store) QueryAllLogs(from, to time.Time, limit int) ([]json.RawMessage, error) {
	return s.QueryLogs("", from, to, limit)
}

// --- Span/Trace storage ---
// Key: sp:{trace_id}:{span_id}

// SaveSpan persists a trace span
func (s *Store) SaveSpan(span interface{}, traceID, spanID string) error {
	key := fmt.Sprintf("sp:%s:%s", sanitizeKeySegment(traceID), sanitizeKeySegment(spanID))
	return s.set(key, span, LogsTTL) // reuse 30d TTL
}

// QuerySpansByTrace returns all spans for a trace ID
func (s *Store) QuerySpansByTrace(traceID string) ([]json.RawMessage, error) {
	prefix := fmt.Sprintf("sp:%s:", sanitizeKeySegment(traceID))
	var results []json.RawMessage
	err := s.listByPrefix(prefix, func(_, val []byte) error {
		cp := make([]byte, len(val))
		copy(cp, val)
		results = append(results, json.RawMessage(cp))
		return nil
	})
	return results, err
}

// TraceHeader is a lightweight trace summary for list views.
type TraceHeader struct {
	TraceID     string  `json:"traceId"`
	RootService string  `json:"rootService"`
	RootOp      string  `json:"rootOp"`
	StartTimeMs int64   `json:"startTimeMs"`
	DurationMs  float64 `json:"durationMs"`
	SpanCount   int     `json:"spanCount"`
	HasError    bool    `json:"hasError"`
}

// QueryTraceList returns lightweight trace summaries, newest first, up to limit.
// It scans the "sp:" prefix and groups spans by traceID.
func (s *Store) QueryTraceList(service string, limit int) ([]TraceHeader, error) {
	type spanMin struct {
		TraceID    string  `json:"trace_id"`
		SpanID     string  `json:"span_id"`
		ParentID   string  `json:"parent_id"`
		Service    string  `json:"service"`
		Operation  string  `json:"name"`
		StartMs    int64   `json:"start_time_ms"`
		DurationMs float64 `json:"duration_ms"`
		Status     string  `json:"status"`
	}

	byTrace := make(map[string][]spanMin)
	err := s.listByPrefix("sp:", func(_, val []byte) error {
		var sp spanMin
		if err := json.Unmarshal(val, &sp); err == nil {
			byTrace[sp.TraceID] = append(byTrace[sp.TraceID], sp)
		}
		return nil
	})
	if err != nil {
		return nil, err
	}

	var headers []TraceHeader
	for tid, spans := range byTrace {
		if service != "" {
			found := false
			for _, sp := range spans {
				if strings.EqualFold(sp.Service, service) {
					found = true
					break
				}
			}
			if !found {
				continue
			}
		}
		// Find root span (no parent or earliest start)
		var root spanMin
		var minStart int64 = 1 << 62
		hasError := false
		for _, sp := range spans {
			if sp.StartMs < minStart {
				minStart = sp.StartMs
				root = sp
			}
			if sp.Status == "error" || sp.Status == "ERROR" {
				hasError = true
			}
		}
		var totalDur float64
		for _, sp := range spans {
			if sp.StartMs+int64(sp.DurationMs) > minStart+int64(totalDur) {
				totalDur = float64(sp.StartMs+int64(sp.DurationMs)) - float64(minStart)
			}
		}
		headers = append(headers, TraceHeader{
			TraceID:     tid,
			RootService: root.Service,
			RootOp:      root.Operation,
			StartTimeMs: minStart,
			DurationMs:  totalDur,
			SpanCount:   len(spans),
			HasError:    hasError,
		})
	}

	// Sort newest first
	sort.Slice(headers, func(i, j int) bool {
		return headers[i].StartTimeMs > headers[j].StartTimeMs
	})
	if limit > 0 && len(headers) > limit {
		headers = headers[:limit]
	}
	return headers, nil
}

// --- Purge operations (used by DELETE /api/v2/ingest/purge) ---

// PurgeMetrics deletes raw metric keys (prefix "m:") within the given time range.
// If from is zero, purges from the beginning. If to is zero, purges up to now.
// Returns the number of keys deleted.
func (s *Store) PurgeMetrics(from, to time.Time) (int64, error) {
	return s.purgeByPrefix("m:", from, to)
}

// PurgeKPIs deletes KPI keys (all tiers: kpi:, kr5:, kr1h:) within the time range.
func (s *Store) PurgeKPIs(from, to time.Time) (int64, error) {
	var total int64
	for _, pfx := range []string{"kpi:", "kr5:", "kr1h:"} {
		n, err := s.purgeByPrefix(pfx, from, to)
		if err != nil {
			return total, err
		}
		total += n
	}
	return total, nil
}

// purgeByPrefix deletes all keys with the given prefix whose embedded timestamp
// falls within [from, to]. Timestamp is the last 20 characters of the key (nanoseconds).
func (s *Store) purgeByPrefix(prefix string, from, to time.Time) (int64, error) {
	var toDelete [][]byte

	err := s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.PrefetchValues = false
		it := txn.NewIterator(opts)
		defer it.Close()

		pfx := []byte(prefix)
		for it.Seek(pfx); it.ValidForPrefix(pfx); it.Next() {
			keyBytes := it.Item().KeyCopy(nil)
			keyStr := string(keyBytes)
			if len(keyStr) < len(prefix)+20 {
				continue
			}
			var nanos int64
			if _, err := fmt.Sscanf(keyStr[len(keyStr)-20:], "%d", &nanos); err != nil {
				continue
			}
			ts := time.Unix(0, nanos)
			if (!from.IsZero() && ts.Before(from)) || (!to.IsZero() && ts.After(to)) {
				continue
			}
			toDelete = append(toDelete, keyBytes)
		}
		return nil
	})
	if err != nil {
		return 0, err
	}

	var deleted int64
	// Delete in batches of 1000 to avoid large transactions.
	for i := 0; i < len(toDelete); i += 1000 {
		end := i + 1000
		if end > len(toDelete) {
			end = len(toDelete)
		}
		batch := toDelete[i:end]
		if err := s.db.Update(func(txn *badger.Txn) error {
			for _, k := range batch {
				if err := txn.Delete(k); err != nil && err != badger.ErrKeyNotFound {
					return err
				}
			}
			return nil
		}); err != nil {
			return deleted, err
		}
		deleted += int64(len(batch))
	}
	return deleted, nil
}
