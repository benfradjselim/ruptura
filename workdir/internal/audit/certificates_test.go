package audit

import (
	"context"
	"math"
	"net"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/benfradjselim/ruptura/internal/sources"
)

const day = 24 * time.Hour

// vectorProm answers each instant query with fixed series.
type vectorProm struct {
	fakeProm
	vectors map[string][]sources.Series
}

func (p *vectorProm) QueryVector(_ context.Context, q string) ([]sources.Series, error) {
	return p.vectors[q], nil
}

func gapNames(gaps []Gap) string {
	names := make([]string, len(gaps))
	for i, g := range gaps {
		names[i] = g.What
	}
	return strings.Join(names, ",")
}

func TestReadCertificates_FromMetrics(t *testing.T) {
	unix := func(d time.Duration) float64 { return float64(now.Add(d).Unix()) }
	prom := &vectorProm{vectors: map[string][]sources.Series{
		QueryKubeletClientCert: {{Labels: map[string]string{"node": "n1"}, Value: (9 * day).Seconds()}},
		QueryKubeletServerCert: {{Labels: map[string]string{"node": "n1"}, Value: math.Inf(1)}},
		QueryServiceCA:         {{Value: unix(700 * day)}},
		QueryEtcdSigners:       {{Labels: map[string]string{"name": "signer-ca"}, Value: 1771.5}},
		QueryCertManager: {{Labels: map[string]string{"namespace": "cert-manager", "exported_namespace": "shop", "name": "shop-tls"}, Value: unix(80 * day)},
			{Labels: map[string]string{"namespace": "shop", "name": "not-issued"}, Value: 0}},
		QueryCertManagerRenewal: {{Labels: map[string]string{"namespace": "cert-manager", "exported_namespace": "shop", "name": "shop-tls"}, Value: unix(50 * day)}},
	}}

	certs, gaps := metricCertificates(context.Background(), prom, Discovery{Platform: "openshift"}, now)

	want := map[string]time.Duration{"client certificate of node n1": 9 * day, "internal certificate authority of the services": 700 * day,
		"certificate authority of etcd (signer-ca)": time.Duration(1771.5 * float64(day)), "shop/shop-tls": 80 * day}
	if len(certs) != len(want) {
		t.Fatalf("certificates = %+v", certs)
	}
	for _, c := range certs {
		if got := c.Expires.Sub(now); got != want[c.Name] {
			t.Errorf("%s expires in %s, want %s", c.Name, got, want[c.Name])
		}
		if c.Source == "" {
			t.Errorf("%s has no source", c.Name)
		}
		if c.Name == "shop/shop-tls" && !c.Renewal.Equal(now.Add(50*day)) {
			t.Errorf("renewal = %s", c.Renewal)
		}
	}
	if got := gapNames(gaps); got != "server certificates of the nodes,certificates of applications" {
		t.Fatalf("gaps = %s", got)
	}
}

func TestReadCertificates_MissingMetricsAreNotVerified(t *testing.T) {
	tests := []struct{ platform, want string }{
		{"kubernetes", "client certificates of the nodes,server certificates of the nodes,certificates of applications"},
		{"openshift", "client certificates of the nodes,server certificates of the nodes,internal certificate authority of the services,certificate authorities of etcd,certificates of applications"},
	}
	for _, tt := range tests {
		t.Run(tt.platform, func(t *testing.T) {
			certs, gaps := metricCertificates(context.Background(), &vectorProm{}, Discovery{Platform: tt.platform}, now)
			if len(certs) != 0 || gapNames(gaps) != tt.want {
				t.Fatalf("certificates = %+v, gaps = %s", certs, gapNames(gaps))
			}
			for _, g := range gaps {
				if translate(LangFrench, g.What) == g.What || translate(LangFrench, g.Reason) == g.Reason {
					t.Errorf("not translated: %+v", g)
				}
			}
		})
	}
}

func TestCollect_ReadsTheCertificateOfTheAPI(t *testing.T) {
	srv := httptest.NewTLSServer(newFakeAPI())
	defer srv.Close()

	c, gaps := Collect(context.Background(), NewKube(srv.URL, "", srv.Client()), nil, nil, Discovery{Platform: "kubernetes"}, now)

	leaf := srv.Certificate()
	if len(c.Certificates) != 1 || !c.Certificates[0].Expires.Equal(leaf.NotAfter) || c.Certificates[0].Lifetime != leaf.NotAfter.Sub(leaf.NotBefore) {
		t.Fatalf("certificates = %+v", c.Certificates)
	}
	if got := gapNames(gaps); got != "certificates of applications" {
		t.Fatalf("gaps = %s", got)
	}
}

func TestServedCertificates_UnreachableIsNotVerified(t *testing.T) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	addr := l.Addr().String()
	_ = l.Close()

	certs, gaps := servedCertificates(context.Background(), []endpoint{{name: "certificate of the application addresses", addr: addr}})

	if len(certs) != 0 || len(gaps) != 1 || !strings.HasPrefix(gaps[0].Reason, "the address did not answer: ") {
		t.Fatalf("certificates = %+v, gaps = %+v", certs, gaps)
	}
	if french := translate(LangFrench, gaps[0].Reason); !strings.HasPrefix(french, "l'adresse n'a pas répondu") {
		t.Fatalf("french = %q", french)
	}
}

func TestCertificateEndpoints(t *testing.T) {
	tests := []struct {
		name, base string
		d          Discovery
		want       string
	}{
		{"kubernetes", "https://10.0.0.1", Discovery{Platform: "kubernetes"}, "10.0.0.1:443"},
		{"plain http", "http://10.0.0.1:8001", Discovery{Platform: "kubernetes"}, ""},
		{"ipv6", "https://[fd00::1]:443", Discovery{Platform: "kubernetes"}, "[fd00::1]:443"},
		{"openshift", "https://172.30.0.1:443", Discovery{Platform: "openshift", Cluster: "lab.example.com"},
			"172.30.0.1:443,api.lab.example.com:6443,ruptura.apps.lab.example.com:443"},
		{"openshift without a domain", "https://172.30.0.1:443", Discovery{Platform: "openshift", Cluster: "lab-x7k"}, "172.30.0.1:443"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var got []string
			for _, e := range certificateEndpoints(tt.base, tt.d) {
				got = append(got, e.addr)
				if translate(LangFrench, e.name) == e.name {
					t.Errorf("%q is not translated", e.name)
				}
			}
			if strings.Join(got, ",") != tt.want {
				t.Fatalf("endpoints = %v, want %s", got, tt.want)
			}
		})
	}
}

func TestCertificateRisks(t *testing.T) {
	tests := []struct {
		name string
		cert Certificate
		want string
	}{
		{"far away", Certificate{Expires: now.Add(31 * day)}, ""},
		{"within a month", Certificate{Expires: now.Add(20 * day)}, SeverityWarning},
		{"within two days", Certificate{Expires: now.Add(day)}, SeverityCritical},
		{"expired", Certificate{Expires: now.Add(-day)}, SeverityCritical},
		{"short life, renewed later", Certificate{Expires: now.Add(22 * day), Lifetime: 30 * day}, ""},
		{"short life, not renewed", Certificate{Expires: now.Add(5 * day), Lifetime: 30 * day}, SeverityWarning},
		{"renewal planned", Certificate{Expires: now.Add(5 * day), Renewal: now.Add(day)}, ""},
		{"renewal overdue", Certificate{Expires: now.Add(5 * day), Renewal: now.Add(-day)}, SeverityWarning},
		{"watched by the engine", Certificate{Expires: now.Add(day), Live: true}, ""},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cert := tt.cert
			cert.Name, cert.Level = "certificate of the application addresses", LevelCluster

			risks, findings, _ := Evaluate(Cluster{Now: now, Certificates: []Certificate{cert}})

			got := ""
			for _, r := range append(risks, findings...) {
				if r.Target == cert.Name {
					got = r.Severity
					if dated := r.Deadline != nil; dated != cert.Expires.After(now) {
						t.Errorf("deadline = %v", r.Deadline)
					}
				}
			}
			if got != tt.want {
				t.Fatalf("severity = %q, want %q", got, tt.want)
			}
			list := findings[len(findings)-1]
			if list.Target != "certificates" || list.Severity != SeverityInfo || len(list.Evidence) != 1 {
				t.Fatalf("list = %+v", list)
			}
		})
	}
}

func TestCertificateRisks_ListsTheFirstToExpireFirst(t *testing.T) {
	c := Cluster{Now: now, Certificates: []Certificate{
		{Name: "b", Expires: now.Add(90 * day), Source: "q1"}, {Name: "a", Expires: now.Add(60 * day), Source: "q2"}}}

	_, findings, _ := Evaluate(c)

	if len(findings) != 1 || !strings.Contains(findings[0].Summary, "2 certificates read") || !strings.Contains(findings[0].Summary, "a, on 2027-02-14") {
		t.Fatalf("findings = %+v", findings)
	}
	if e := findings[0].Evidence; e[0].Query != "q2" || e[1].Query != "q1" {
		t.Fatalf("evidence = %+v", e)
	}
	if c.Certificates[0].Name != "b" {
		t.Fatal("the input was reordered")
	}
}

func TestCertificateRisk_OnTheFrenchFirstPage(t *testing.T) {
	c := Cluster{Now: now, Certificates: []Certificate{
		{Name: "certificate of the application addresses", Level: LevelCluster, Expires: now.Add(20 * day)},
		{Name: "shop/shop-tls", Level: LevelNamespace, Expires: now.Add(3 * day)}}}
	risks, findings, ongoing := Evaluate(c)
	report, _ := Build(Input{Now: now, Coverage: seenCoverage(), Cluster: c, Risks: risks, Findings: findings, Ongoing: ongoing}, NewLedger())

	page := MarkdownIn(report, LangFrench)

	page, _, _ = strings.Cut(page, "# Détail technique")
	for _, want := range []string{"certificat des adresses des applications", "namespace shop (shop-tls)", "le certificat n'a pas été renouvelé", "expire le 2026-12-19 12:00 UTC", "Renouveler le certificat"} {
		if !strings.Contains(page, want) {
			t.Errorf("page lacks %q:\n%s", want, page)
		}
	}
	for _, r := range report.Risks {
		if r.Advice == nil || !strings.HasPrefix(r.Advice.Command, "oc ") || r.Advice.Cause == causeNotProven {
			t.Errorf("%s advice = %+v", r.Target, r.Advice)
		}
	}
}

func TestCertificate_CertManagerWithoutARenewalDateHasAShorterNotice(t *testing.T) {
	for days, want := range map[time.Duration]bool{20: false, 14: true} {
		c := Certificate{Name: "shop/shop-tls", Level: LevelNamespace, Expires: now.Add(days * day), Source: QueryCertManager}
		if got := c.closeToExpiry(now); got != want {
			t.Errorf("%d days left: risk = %v, want %v", days, got, want)
		}
	}
}
