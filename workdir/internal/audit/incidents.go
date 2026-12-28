package audit

import (
	"cmp"
	"slices"
	"time"
)

// Incident types.
const (
	IncidentOOM      = "out of memory kill"
	IncidentCrash    = "container crash"
	IncidentExit     = "container ended without error"
	IncidentRestart  = "container restart"
	IncidentImage    = "image pull failure"
	IncidentConfig   = "container configuration error"
	IncidentNodeDown = "node not ready"
)

// Incident is every failure of one type and cause on one workload over the
// period.
type Incident struct {
	Workload string `json:"workload"`
	Level    string `json:"level"`
	Type     string `json:"type"`
	// Count is how many times it happened. Confirmed is for how many of them
	// the reason was read.
	Count     int `json:"count"`
	Confirmed int `json:"confirmed"`
	// Earlier is how many of them Kubernetes counted before the period.
	Earlier int `json:"earlier,omitempty"`
	// First is the oldest one whose time is known.
	First time.Time `json:"first"`
	Last  time.Time `json:"last"`
	// StillFailing marks a workload that is also down now, not only slowed.
	StillFailing bool   `json:"stillFailing"`
	Cause        string `json:"cause,omitempty"`
	CauseProven  bool   `json:"causeProven"`
	Scope        string `json:"scope"`
}

func (i Incident) namespace() string { return namespaceOf(i.Level, i.Workload) }

// Incidents is what happened over the period really covered. From is unset
// when no history could be read: Kubernetes then only gives the last
// termination of each container.
type Incidents struct {
	From    *time.Time `json:"from,omitempty"`
	To      time.Time  `json:"to"`
	Covered Duration   `json:"covered"`
	Items   []Incident `json:"items"`
}

// reasonKinds says what a termination, waiting or node reason means. A cause is
// proven only when the reason itself names it.
var reasonKinds = map[string]struct{ typ, cause string }{
	"OOMKilled":                  {IncidentOOM, "the kernel killed the process because it had no memory left (reason OOMKilled)"},
	"Error":                      {IncidentCrash, ""},
	reasonCompleted:              {IncidentExit, ""},
	"ImagePullBackOff":           {IncidentImage, "the image could not be pulled (reason ImagePullBackOff)"},
	"InvalidImageName":           {IncidentImage, "the image name is not valid (reason InvalidImageName)"},
	"CreateContainerConfigError": {IncidentConfig, "a ConfigMap, a Secret or a key the container needs is missing or not valid (reason CreateContainerConfigError)"},
	"CreateContainerError":       {IncidentConfig, ""},
	reasonNodeNotReady:           {IncidentNodeDown, ""},
}

func kindOf(reason string) (typ, cause string) {
	kind, known := reasonKinds[reason]
	if !known {
		return IncidentRestart, ""
	}
	return kind.typ, kind.cause
}

// newIncidents groups a history by workload, type and cause.
func newIncidents(h history, ongoing []Ongoing) Incidents {
	failing := map[string]bool{}
	for _, o := range ongoing {
		failing[o.Workload] = failing[o.Workload] || isOutage(o)
	}
	type key struct{ workload, typ, cause string }
	groups := map[key]Incident{}
	for _, o := range h.items {
		typ, cause := kindOf(o.reason)
		k := key{o.workload, typ, cause}
		i, seen := groups[k]
		if !seen {
			i = Incident{Workload: o.workload, Level: o.level, Type: typ, First: o.at, Last: o.at, StillFailing: failing[o.workload]}
		}
		groups[k] = i.with(o, cause)
	}
	out := Incidents{To: h.to, Items: make([]Incident, 0, len(groups))}
	if !h.from.IsZero() {
		from := h.from
		out.From, out.Covered = &from, Duration(h.to.Sub(h.from))
	}
	for _, i := range groups {
		out.Items = append(out.Items, i)
	}
	slices.SortFunc(out.Items, func(a, b Incident) int {
		return cmp.Or(b.Last.Compare(a.Last), cmp.Compare(b.Count, a.Count), cmp.Compare(a.Workload, b.Workload), cmp.Compare(a.Type, b.Type), cmp.Compare(a.Cause, b.Cause))
	})
	return out
}

func (i Incident) with(o occurrence, cause string) Incident {
	i.Count += o.count
	if o.earlier {
		i.Earlier += o.count
	}
	if o.reason != "" {
		i.Confirmed++
	}
	if o.at.Before(i.First) {
		i.First = o.at
	}
	if o.at.After(i.Last) {
		i.Last = o.at
	}
	if cause != "" {
		i.Cause, i.CauseProven = cause, true
	}
	return i
}
