package storage

import (
	"fmt"
	"strings"
	"time"

	"github.com/dgraph-io/badger/v3"

	"github.com/benfradjselim/ruptura/internal/failuremodes"
)

// Reliability audit keys. Own samples (aus:) outlive the 15 day lookback by a
// day; reports (aur:) are kept like scored alerts.
const (
	auditSamplePrefix = "aus:"
	auditReportPrefix = "aur:"
	auditLedgerKey    = "aul"
	auditSampleTTL    = 16 * 24 * time.Hour
	auditReportTTL    = 400 * 24 * time.Hour
)

// AppendAuditSample stores one own sample of a reliability audit series.
func (s *Store) AppendAuditSample(key string, at time.Time, v float64) error {
	return s.set(tsKey(auditSamplePrefix+key+":", at), v, auditSampleTTL)
}

// AuditSamples returns the own samples of a series from a time on, oldest first.
func (s *Store) AuditSamples(key string, from time.Time) ([]failuremodes.Sample, error) {
	samples, err := s.rangeQueryMetrics(auditSamplePrefix+key+":", from, time.Now().Add(time.Hour))
	if err != nil {
		return nil, fmt.Errorf("audit samples %s: %w", key, err)
	}
	out := make([]failuremodes.Sample, len(samples))
	for i, m := range samples {
		out[i] = failuremodes.Sample{At: m.Timestamp, Ratio: m.Value}
	}
	return out, nil
}

// PutAuditReport stores a full report as JSON under its generation time.
func (s *Store) PutAuditReport(at time.Time, id string, data []byte) error {
	return s.setRaw(fmt.Sprintf("%s%020d:%s", auditReportPrefix, at.UnixNano(), id), data, auditReportTTL)
}

// AuditReport returns the report with this id.
func (s *Store) AuditReport(id string) ([]byte, bool, error) {
	var out []byte
	err := s.listByPrefix(auditReportPrefix, func(key, val []byte) error {
		if strings.HasSuffix(string(key), ":"+id) {
			out = append([]byte(nil), val...)
		}
		return nil
	})
	if err != nil {
		return nil, false, fmt.Errorf("audit report %s: %w", id, err)
	}
	return out, out != nil, nil
}

// LatestAuditReport returns the newest report, of a type when typ is set.
// Reports are matched on their JSON type field.
func (s *Store) LatestAuditReport(typ string) ([]byte, bool, error) {
	var out []byte
	err := s.db.View(func(txn *badger.Txn) error {
		opts := badger.DefaultIteratorOptions
		opts.Reverse = true
		opts.Prefix = []byte(auditReportPrefix)
		it := txn.NewIterator(opts)
		defer it.Close()
		for it.Seek([]byte(auditReportPrefix + "\xff")); it.ValidForPrefix([]byte(auditReportPrefix)); it.Next() {
			val, err := it.Item().ValueCopy(nil)
			if err != nil {
				return err
			}
			if typ == "" || strings.Contains(string(val), `"type":"`+typ+`"`) {
				out = val
				return nil
			}
		}
		return nil
	})
	if err != nil {
		return nil, false, fmt.Errorf("latest audit report: %w", err)
	}
	return out, out != nil, nil
}

// PutAuditLedger stores the predictions remembered across reports.
func (s *Store) PutAuditLedger(data []byte) error {
	return s.setRaw(auditLedgerKey, data, 0)
}

// AuditLedger returns the stored ledger, if any.
func (s *Store) AuditLedger() ([]byte, bool, error) {
	data, err := s.getRaw(auditLedgerKey)
	if err == badger.ErrKeyNotFound {
		return nil, false, nil
	}
	if err != nil {
		return nil, false, fmt.Errorf("audit ledger: %w", err)
	}
	return data, true, nil
}
