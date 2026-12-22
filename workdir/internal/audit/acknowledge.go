package audit

import (
	"encoding/json"
	"strings"
)

const (
	// AnnotationAcknowledged marks an object whose failures and findings its
	// owner knows. Its value is a note, or "true". "false" withdraws it.
	AnnotationAcknowledged = "ruptura.io/acknowledged"
	// maxNote is the longest note shown, in characters.
	maxNote = 200
)

// Acknowledgement marks an entry its owner knows. The entry stays listed,
// counted and scored.
type Acknowledgement struct {
	Acknowledged     bool   `json:"acknowledged,omitempty"`
	AcknowledgedNote string `json:"acknowledgedNote,omitempty"`
}

// Kinds of acknowledged objects, the key prefixes of Cluster.Acknowledged.
const (
	ackWorkload  = "workload"
	ackNode      = "node"
	ackNamespace = "namespace"
	ackQuota     = "quota"
	ackPDB       = "pdb"
)

// ackKinds names each kind of objectPaths that can be acknowledged by its name.
var ackKinds = map[string]string{
	"deployments":          ackWorkload,
	"statefulsets":         ackWorkload,
	"daemonsets":           ackWorkload,
	"nodes":                ackNode,
	"namespaces":           ackNamespace,
	"resourcequotas":       ackQuota,
	"poddisruptionbudgets": ackPDB,
}

func ackKey(kind, ref string) string { return kind + "|" + ref }

// acknowledgement reads the annotation of an object, with a note safe to show.
func (m meta) acknowledgement() (note string, ok bool) {
	raw, ok := m.Annotations[AnnotationAcknowledged]
	value := cleanNote(raw)
	if !ok || strings.EqualFold(value, "false") {
		return "", false
	}
	if strings.EqualFold(value, "true") {
		return "", true
	}
	return value, true
}

// cleanNote keeps a note on one line, without markup, and cuts it to maxNote.
func cleanNote(raw string) string {
	plain := strings.Map(func(r rune) rune {
		if r < ' ' || strings.ContainsRune("`|<>[]\\\u007f", r) {
			return ' '
		}
		return r
	}, raw)
	note := []rune(strings.Join(strings.Fields(plain), " "))
	return string(note[:min(len(note), maxNote)])
}

// readAcknowledgement keeps the acknowledgement of one object. The one of a pod
// stands for its workload.
func (c *Cluster) readAcknowledgement(kind string, raw json.RawMessage) error {
	m, err := parseMeta(raw)
	if err != nil {
		return err
	}
	note, ok := m.acknowledgement()
	if !ok {
		return nil
	}
	ref := m.Name
	if m.Namespace != "" {
		ref = m.Namespace + "/" + m.Name
	}
	if kind == "pods" {
		p, err := parsePod(raw)
		if err != nil {
			return err
		}
		c.Acknowledged[ackKey(ackWorkload, p.Workload())] = note
		return nil
	}
	if known, can := ackKinds[kind]; can {
		c.Acknowledged[ackKey(known, ref)] = note
	}
	return nil
}

// acknowledge marks the entries whose object is acknowledged.
func acknowledge(r Report, notes map[string]string) Report {
	find := func(level, target, workload string) Acknowledgement {
		for _, key := range ackKeys(level, target, workload) {
			if note, ok := notes[key]; ok {
				return Acknowledgement{Acknowledged: true, AcknowledgedNote: note}
			}
		}
		return Acknowledgement{}
	}
	risk := func(k Risk) Risk { k.Acknowledgement = find(k.Level, k.Target, k.Workload); return k }
	out := r
	out.Risks, out.Findings = mapped(r.Risks, risk), mapped(r.Findings, risk)
	out.Ongoing = mapped(r.Ongoing, func(o Ongoing) Ongoing {
		o.Acknowledgement = find(o.Level, o.Target, o.Workload)
		return o
	})
	return out
}

// ackKeys are the objects whose acknowledgement covers an entry, the closest
// first. The one of a namespace does not cover its workloads.
func ackKeys(level, target, workload string) []string {
	switch level {
	case LevelWorkload:
		if workload == "" {
			workload = target
		}
		return []string{ackKey(ackWorkload, workload)}
	case LevelNode:
		node, _, _ := strings.Cut(target, ":")
		return []string{ackKey(ackNode, node)}
	case LevelNamespace:
		ns, rest, _ := strings.Cut(target, "/")
		quota, _, _ := strings.Cut(rest, "/")
		return []string{ackKey(ackQuota, ns+"/"+quota), ackKey(ackNamespace, ns)}
	}
	return []string{ackKey(ackPDB, target)}
}
