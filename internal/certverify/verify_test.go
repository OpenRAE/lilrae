package certverify

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"errors"
	"net"
	"net/netip"
	"testing"
	"time"
)

type fixture struct {
	cert *x509.Certificate
	key  *rsa.PrivateKey
}

func sign(t *testing.T, tmpl *x509.Certificate, parent fixture) fixture {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	if parent.cert == nil {
		parent = fixture{tmpl, key}
	}
	der, err := x509.CreateCertificate(rand.Reader, tmpl, parent.cert, &key.PublicKey, parent.key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return fixture{cert, key}
}

func authority(name string, at time.Time) *x509.Certificate {
	return &x509.Certificate{
		Subject: pkix.Name{CommonName: name}, IsCA: true, BasicConstraintsValid: true,
		KeyUsage: x509.KeyUsageCertSign, NotBefore: at.Add(-time.Hour), NotAfter: at.Add(time.Hour),
	}
}

func TestCallerPolicy(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	root := sign(t, authority("test CA", at), fixture{})
	foreign := sign(t, authority("test CA", at), fixture{})
	profile := &x509.Certificate{
		Subject: pkix.Name{CommonName: "admin"}, DNSNames: []string{"node.example", "192.0.2.8"},
		IPAddresses: []net.IP{{192, 0, 2, 7}}, ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		KeyUsage: x509.KeyUsageDigitalSignature, NotBefore: at.Add(-time.Minute), NotAfter: at.Add(time.Minute),
	}
	leaf := sign(t, profile, root)
	other := sign(t, profile, root)
	client := []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	for _, tc := range []struct {
		name  string
		apply func(*Policy)
		want  error
	}{
		{name: "explicit admin client policy", apply: func(p *Policy) {
			p.CommonName, p.Hostname, p.Exact = "admin", "NODE.EXAMPLE", leaf.cert
			p.Names = Names{DNS: []string{"node.example"}, IP: []netip.Addr{netip.MustParseAddr("192.0.2.7")}}
			p.KeyUsage = x509.KeyUsageDigitalSignature
		}},
		{name: "certification only", apply: func(p *Policy) { p.Usages = []x509.ExtKeyUsage{x509.ExtKeyUsageAny} }},
		{name: "missing roots", apply: func(p *Policy) { p.Roots = nil }, want: ErrPolicy},
		{name: "missing time", apply: func(p *Policy) { p.Time = time.Time{} }, want: ErrPolicy},
		{name: "missing usage", apply: func(p *Policy) { p.Usages = nil }, want: ErrPolicy},
		{name: "nil root", apply: func(p *Policy) { p.Roots = []*x509.Certificate{nil} }, want: ErrPolicy},
		{name: "foreign root with the same subject", apply: func(p *Policy) {
			p.Roots = []*x509.Certificate{foreign.cert}
		}, want: ErrChain},
		{name: "wrong purpose", apply: func(p *Policy) {
			p.Usages = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
		}, want: ErrChain},
		{name: "wrong key usage", apply: func(p *Policy) { p.KeyUsage = x509.KeyUsageKeyEncipherment }, want: ErrChain},
		{name: "expired", apply: func(p *Policy) { p.Time = at.Add(2 * time.Minute) }, want: ErrChain},
		{name: "wrong admin CN", apply: func(p *Policy) { p.CommonName = "root" }, want: ErrIdentity},
		{name: "CN is not a SAN", apply: func(p *Policy) { p.Names.DNS = []string{"admin"} }, want: ErrIdentity},
		{name: "literal DNS is case sensitive", apply: func(p *Policy) {
			p.Names.DNS = []string{"NODE.EXAMPLE"}
		}, want: ErrIdentity},
		{name: "IP in the DNS SAN", apply: func(p *Policy) {
			p.Names.IP = []netip.Addr{netip.MustParseAddr("192.0.2.8")}
		}, want: ErrIdentity},
		{name: "IP SAN is not DNS", apply: func(p *Policy) { p.Names.DNS = []string{"192.0.2.7"} }, want: ErrIdentity},
		{name: "wrong endpoint name", apply: func(p *Policy) { p.Hostname = "other.example" }, want: ErrChain},
		{name: "same names different leaf", apply: func(p *Policy) { p.Exact = other.cert }, want: ErrIdentity},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			p := Policy{Roots: []*x509.Certificate{root.cert}, Time: at, Usages: client, Path: DirectLeaf}
			tc.apply(&p)
			if err := Verify(leaf.cert, p); !errors.Is(err, tc.want) {
				t.Fatalf("Verify() = %v, want %v", err, tc.want)
			}
		})
	}
}

func TestAuthorityAndIntermediate(t *testing.T) {
	t.Parallel()
	at := time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC)
	root := sign(t, authority("root", at), fixture{})
	child := sign(t, authority("child", at), root)
	leaf := sign(t, &x509.Certificate{
		Subject: pkix.Name{CommonName: "node"}, NotBefore: at.Add(-time.Minute), NotAfter: at.Add(time.Minute),
	}, child)
	p := Policy{Roots: []*x509.Certificate{root.cert}, Time: at, Usages: []x509.ExtKeyUsage{x509.ExtKeyUsageAny}}
	p.Path, p.Exact = SelfSignedCA, root.cert
	alias, err := x509.ParseCertificate(root.cert.Raw)
	if err != nil {
		t.Fatal(err)
	}
	if err := Verify(alias, p); err != nil {
		t.Fatal(err)
	}
	p.Exact = child.cert
	if err := Verify(alias, p); !errors.Is(err, ErrIdentity) {
		t.Fatalf("root alias = %v, want identity refusal", err)
	}
	p.Exact = nil
	p.Roots = []*x509.Certificate{child.cert}
	if err := Verify(child.cert, p); !errors.Is(err, ErrChain) {
		t.Fatalf("non-self-signed CA = %v, want chain refusal", err)
	}
	p.Path = Chain
	p.Roots, p.Intermediates = []*x509.Certificate{root.cert}, []*x509.Certificate{child.cert}
	if err := Verify(leaf.cert, p); err != nil {
		t.Fatal(err)
	}
	p.Path = DirectLeaf
	if err := Verify(leaf.cert, p); !errors.Is(err, ErrChain) {
		t.Fatalf("intermediate is not allowed for a direct leaf: %v", err)
	}
	if !MatchesKey(root.cert, root.key.Public()) || MatchesKey(root.cert, child.key.Public()) || MatchesKey(nil, root.key.Public()) {
		t.Fatal("incorrect public key match")
	}
}
