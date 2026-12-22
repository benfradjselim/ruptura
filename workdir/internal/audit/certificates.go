package audit

import (
	"cmp"
	"context"
	"crypto/tls"
	"errors"
	"fmt"
	"math"
	"net"
	"net/url"
	"slices"
	"strings"
	"time"
)

const (
	// certificateNotice is how long before its expiry a certificate becomes a
	// risk. One that lives less than five times as long gets a fifth of its
	// life, so that a renewal still ahead is not a risk.
	certificateNotice = 30 * 24 * time.Hour
	lifetimeShare     = 5
	// certManagerNotice applies when its renewal date is unknown: cert-manager
	// renews a 90-day certificate 30 days before its expiry.
	certManagerNotice = 14 * 24 * time.Hour
	// certificateUrgent is the horizon of the certificate cards of the engine.
	certificateUrgent = 48 * time.Hour
	// maxListedCertificates bounds the list of expiry dates of a report.
	maxListedCertificates = 50
	handshakeTimeout      = 5 * time.Second
	certificateTime       = "2006-01-02 15:04 MST"
)

// Queries the expiry dates come from. None of them needs a Secret.
const (
	QueryKubeletClientCert  = `min by (node, instance) (kubelet_certificate_manager_client_ttl_seconds)`
	QueryKubeletServerCert  = `min by (node, instance) (kubelet_certificate_manager_server_ttl_seconds)`
	QueryServiceCA          = `min(service_ca_expiry_time_seconds)`
	QueryEtcdSigners        = `min by (name) (openshift_etcd_operator_signer_expiration_days)`
	QueryCertManager        = `min by (namespace, exported_namespace, name) (certmanager_certificate_expiration_timestamp_seconds)`
	QueryCertManagerRenewal = `min by (namespace, exported_namespace, name) (certmanager_certificate_renewal_timestamp_seconds)`
)

const (
	platformOpenShift    = "openshift"
	kubernetesAPICert    = "certificate of the Kubernetes API"
	gapApplicationCerts  = "certificates of applications"
	applicationsInSecret = "kept in Secrets, which Ruptura does not read"
	othersInSecret       = "only those of cert-manager are read; the others are kept in Secrets, which Ruptura does not read"
	noExpiryDate         = "no expiry date in the metrics"
	noAnswer             = "the address did not answer: "
)

// Certificate is a certificate and its expiry date.
type Certificate struct {
	Name    string
	Level   string
	Expires time.Time
	// Lifetime is how long the certificate is valid in all, zero when unknown.
	Lifetime time.Duration
	// Renewal is when its manager plans to renew it, zero when unknown.
	Renewal time.Time
	Source  string
	// Live marks a certificate whose deadline the engine already forecasts.
	Live bool
}

// certificateSource is one metric that gives expiry dates.
type certificateSource struct {
	query         string
	what          string
	openshiftOnly bool
	expires       func(v float64, now time.Time) time.Time
	describe      func(labels map[string]string, byIP map[string]string) Certificate
}

var certificateSources = []certificateSource{
	{query: QueryKubeletClientCert, what: "client certificates of the nodes", expires: afterSeconds, describe: ofNode("client certificate of node ")},
	{query: QueryKubeletServerCert, what: "server certificates of the nodes", expires: afterSeconds, describe: ofNode("server certificate of node ")},
	{query: QueryServiceCA, what: "internal certificate authority of the services", openshiftOnly: true, expires: atUnix,
		describe: func(_, _ map[string]string) Certificate {
			return Certificate{Name: "internal certificate authority of the services", Level: LevelCluster}
		}},
	{query: QueryEtcdSigners, what: "certificate authorities of etcd", openshiftOnly: true,
		expires: func(v float64, now time.Time) time.Time { return afterSeconds(v*24*3600, now) },
		describe: func(l, _ map[string]string) Certificate {
			return Certificate{Name: "certificate authority of etcd (" + l["name"] + ")", Level: LevelCluster}
		}},
}

func ofNode(prefix string) func(labels, byIP map[string]string) Certificate {
	return func(l, byIP map[string]string) Certificate {
		return Certificate{Name: prefix + nodeOf(l, byIP), Level: LevelNode, Live: true}
	}
}

func afterSeconds(v float64, now time.Time) time.Time {
	return now.Add(time.Duration(v * float64(time.Second)))
}

func atUnix(v float64, _ time.Time) time.Time { return time.Unix(int64(v), 0) }

// readCertificates gives the certificates whose date can be read without a
// Secret, and what could not be read.
func readCertificates(ctx context.Context, kube *Kube, prom Prom, d Discovery, nodes []Node, now time.Time) ([]Certificate, []Gap) {
	certs, gaps := servedCertificates(ctx, certificateEndpoints(kube.Base, d))
	if prom == nil {
		return certs, append(gaps, Gap{What: gapApplicationCerts, Reason: applicationsInSecret})
	}
	measured, unread := metricCertificates(ctx, prom, d, now, nodes...)
	return append(certs, measured...), append(gaps, unread...)
}

func metricCertificates(ctx context.Context, prom Prom, d Discovery, now time.Time, nodes ...Node) ([]Certificate, []Gap) {
	byIP := nodesByIP(nodes)
	var certs []Certificate
	var gaps []Gap
	for _, s := range certificateSources {
		if s.openshiftOnly && d.Platform != platformOpenShift {
			continue
		}
		found, reason := s.read(ctx, prom, byIP, now)
		if len(found) == 0 {
			gaps = append(gaps, Gap{What: s.what, Reason: reason})
		}
		certs = append(certs, found...)
	}
	managed, reason := certManagerCertificates(ctx, prom)
	return append(certs, managed...), append(gaps, Gap{What: gapApplicationCerts, Reason: reason})
}

func (s certificateSource) read(ctx context.Context, prom Prom, byIP map[string]string, now time.Time) ([]Certificate, string) {
	series, err := prom.QueryVector(ctx, s.query)
	if err != nil {
		return nil, "query failed: " + err.Error()
	}
	var out []Certificate
	for _, item := range series {
		// The kubelet gives +Inf for a certificate it does not manage.
		if math.IsNaN(item.Value) || math.IsInf(item.Value, 0) {
			continue
		}
		c := s.describe(item.Labels, byIP)
		c.Expires, c.Source = s.expires(item.Value, now), s.query
		out = append(out, c)
	}
	return out, noExpiryDate
}

// certManagerCertificates are the Certificates of cert-manager, and why the
// other certificates of the applications are not known.
func certManagerCertificates(ctx context.Context, prom Prom) ([]Certificate, string) {
	series, err := prom.QueryVector(ctx, QueryCertManager)
	if err != nil {
		return nil, "query failed: " + err.Error()
	}
	// Without the renewal date the notice alone decides.
	planned, _ := prom.QueryVector(ctx, QueryCertManagerRenewal)
	renewals := map[string]float64{}
	for _, item := range planned {
		renewals[certManagerName(item.Labels)] = item.Value
	}
	var out []Certificate
	for _, item := range series {
		name := certManagerName(item.Labels)
		// Zero is a Certificate not issued yet.
		if name == "" || !(item.Value > 0) || math.IsInf(item.Value, 0) {
			continue
		}
		c := Certificate{Name: name, Level: LevelNamespace, Expires: time.Unix(int64(item.Value), 0), Source: QueryCertManager}
		if at := renewals[name]; at > 0 {
			c.Renewal = time.Unix(int64(at), 0)
		}
		out = append(out, c)
	}
	if len(out) == 0 {
		return nil, applicationsInSecret
	}
	return out, othersInSecret
}

// certManagerName is namespace/name. Prometheus moves the namespace of the
// Certificate to exported_namespace when it labels the scraped pod.
func certManagerName(l map[string]string) string {
	if l["exported_namespace"] != "" {
		return joinLabels(l, "exported_namespace", "name")
	}
	return joinLabels(l, "namespace", "name")
}

// endpoint is an address that shows its certificate to who connects.
type endpoint struct{ name, addr string }

// certificateEndpoints are the API the engine already talks to and, on
// OpenShift, the outside addresses of the API and of the applications: the
// router shows its default certificate for a name that has no Route.
func certificateEndpoints(base string, d Discovery) []endpoint {
	var out []endpoint
	if u, err := url.Parse(base); err == nil && u.Scheme == "https" {
		name := kubernetesAPICert
		if d.Platform == platformOpenShift {
			name = "certificate of the API, inside address"
		}
		out = append(out, endpoint{name: name, addr: net.JoinHostPort(u.Hostname(), cmp.Or(u.Port(), "443"))})
	}
	// Without the right to read its domain, Cluster is a plain name.
	if d.Platform != platformOpenShift || !strings.Contains(d.Cluster, ".") {
		return out
	}
	return append(out,
		endpoint{name: "certificate of the API, outside address", addr: "api." + d.Cluster + ":6443"},
		endpoint{name: "certificate of the application addresses", addr: "ruptura.apps." + d.Cluster + ":443"})
}

func servedCertificates(ctx context.Context, endpoints []endpoint) ([]Certificate, []Gap) {
	var certs []Certificate
	var gaps []Gap
	for _, e := range endpoints {
		c, err := servedCertificate(ctx, e)
		if err != nil {
			gaps = append(gaps, Gap{What: e.name, Reason: noAnswer + err.Error()})
			continue
		}
		certs = append(certs, c)
	}
	return certs, gaps
}

// servedCertificate opens a TLS connection, reads the certificate shown and
// closes it. Nothing is sent, so the certificate is not verified: an expired
// one is what the audit looks for.
func servedCertificate(ctx context.Context, e endpoint) (Certificate, error) {
	ctx, cancel := context.WithTimeout(ctx, handshakeTimeout)
	defer cancel()
	dialer := tls.Dialer{Config: &tls.Config{InsecureSkipVerify: true}} // #nosec G402 -- only the date is read, no data is sent
	conn, err := dialer.DialContext(ctx, "tcp", e.addr)
	if err != nil {
		return Certificate{}, err
	}
	defer conn.Close()
	secure, ok := conn.(*tls.Conn)
	if !ok || len(secure.ConnectionState().PeerCertificates) == 0 {
		return Certificate{}, errors.New("no certificate shown")
	}
	leaf := secure.ConnectionState().PeerCertificates[0]
	return Certificate{Name: e.name, Level: LevelCluster, Expires: leaf.NotAfter, Lifetime: leaf.NotAfter.Sub(leaf.NotBefore), Source: "TLS connection to " + e.addr}, nil
}

// C4 and NS4: certificates close to their expiry and not renewed, then the list
// of every date read.
func certificatesExpiring(c Cluster) []Risk {
	if len(c.Certificates) == 0 {
		return nil
	}
	sorted := slices.SortedFunc(slices.Values(c.Certificates), func(a, b Certificate) int {
		return cmp.Or(a.Expires.Compare(b.Expires), cmp.Compare(a.Name, b.Name))
	})
	var out []Risk
	for _, cert := range sorted {
		if cert.closeToExpiry(c.Now) {
			out = append(out, cert.risk(c.Now))
		}
	}
	return append(out, certificateList(sorted))
}

// closeToExpiry leaves out the certificates of the nodes, whose deadline is a
// forecast of the engine, and those whose renewal is still ahead.
func (c Certificate) closeToExpiry(now time.Time) bool {
	if c.Live || c.Renewal.After(now) {
		return false
	}
	notice := certificateNotice
	if c.Source == QueryCertManager {
		notice = certManagerNotice
	}
	if c.Lifetime > 0 {
		notice = min(notice, c.Lifetime/lifetimeShare)
	}
	return c.Expires.Sub(now) <= notice
}

func (c Certificate) risk(now time.Time) Risk {
	r := Risk{ID: "C4", Level: c.Level, Target: c.Name, Card: CardCertificateExpiry, Severity: SeverityWarning,
		Summary:  "once this certificate expires, the connections that check it are refused",
		Evidence: []Evidence{c.evidence()},
		Action:   "Renew the certificate and check its automation"}
	if c.Level == LevelNamespace {
		r.ID = "NS4"
	}
	if c.Expires.Sub(now) <= certificateUrgent {
		r.Severity = SeverityCritical
	}
	if !c.Expires.After(now) {
		r.Summary = "this certificate has expired: the connections that check it are refused"
		r.Evidence[0].Value = "expired on " + c.Expires.UTC().Format(certificateTime)
		return r
	}
	deadline := c.Expires
	r.Deadline, r.Calibration, r.Confidence = &deadline, Ready, ConfidenceHigh
	return r
}

func (c Certificate) evidence() Evidence {
	return Evidence{Query: c.Source, Value: "expires on " + c.Expires.UTC().Format(certificateTime)}
}

// certificateList tells every date read, the first to expire first.
func certificateList(sorted []Certificate) Risk {
	first := sorted[0]
	r := Risk{ID: "C4", Level: LevelCluster, Target: "certificates", Card: CardCertificateExpiry, Severity: SeverityInfo,
		Summary: fmt.Sprintf("%d certificate%s read; the first to expire is the %s, on %s", len(sorted), plural(len(sorted)), first.Name, first.Expires.UTC().Format("2006-01-02")),
		Action:  "Check that each one is renewed before its date"}
	for _, c := range sorted[:min(len(sorted), maxListedCertificates)] {
		e := c.evidence()
		e.Value = c.Name + ": " + e.Value
		r.Evidence = append(r.Evidence, e)
	}
	if more := len(sorted) - maxListedCertificates; more > 0 {
		r.Evidence = append(r.Evidence, Evidence{Value: fmt.Sprintf("and %d more, later", more)})
	}
	return r
}
