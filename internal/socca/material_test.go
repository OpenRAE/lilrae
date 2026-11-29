package socca

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/asn1"
	"encoding/pem"
	"net"
	"net/netip"
	"testing"
	"time"

	"github.com/OpenRAE/lilrae/internal/certverify"
)

func TestReadPEMBounds(t *testing.T) {
	t.Parallel()
	_, project := openProject(t)
	atLimit := bytes.Repeat([]byte("x"), maxPEMSize)
	if err := project.ReplaceOwned(serviceCertFile, atLimit, true); err != nil {
		t.Fatal(err)
	}
	got, err := readPEM(project, serviceCertFile, false, false)
	if err != nil || !bytes.Equal(got, atLimit) {
		t.Fatalf("readPEM at the size limit returned %d bytes, %v", len(got), err)
	}
	if writeErr := project.ReplaceOwned(serviceCertFile, append(atLimit, 'x'), true); writeErr != nil {
		t.Fatal(writeErr)
	}
	got, err = readPEM(project, serviceCertFile, false, false)
	if err != nil || got != nil {
		t.Fatalf("readPEM above the size limit returned %d bytes, %v", len(got), err)
	}
}

func testInstant() time.Time { return time.Date(2026, 1, 15, 0, 0, 0, 0, time.UTC) }

const expectedRenewalWindow = 30 * 24 * time.Hour

func testCA(t *testing.T, at time.Time) pair {
	t.Helper()
	cert := template("test root", at, 365)
	cert.IsCA, cert.MaxPathLenZero = true, true
	cert.KeyUsage = x509.KeyUsageCertSign
	p, err := issue(cert, pair{}, 1024)
	if err != nil {
		t.Fatal(err)
	}
	return p
}

func profileAt(at time.Time) *x509.Certificate {
	cert := template("aptl-app", at, 365)
	cert.DNSNames = []string{"app", "localhost"}
	cert.IPAddresses = []net.IP{{127, 0, 0, 1}}
	cert.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	cert.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
	return cert
}

func resign(t *testing.T, template *x509.Certificate, key *rsa.PrivateKey, issuer pair) pair {
	t.Helper()
	der, err := x509.CreateCertificate(rand.Reader, template, issuer.cert, &key.PublicKey, issuer.key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return pair{cert: cert, key: key}
}

func TestLeafReuse(t *testing.T) {
	t.Parallel()
	at := testInstant()
	root, foreign := testCA(t, at), testCA(t, at)
	leaf, err := issue(profileAt(at), root, 1024)
	if err != nil {
		t.Fatal(err)
	}
	names := certverify.Names{DNS: []string{"app", "localhost"}, IP: []netip.Addr{netip.MustParseAddr("127.0.0.1")}}
	for _, tc := range []struct {
		name   string
		change func(*x509.Certificate)
		signer pair
		want   bool
	}{
		{name: "valid at not-before", want: true},
		{name: "extra SAN", change: func(c *x509.Certificate) { c.DNSNames = append(c.DNSNames, "extra") }, want: true},
		{name: "outside renewal", change: func(c *x509.Certificate) {
			c.NotAfter = at.Add(expectedRenewalWindow + time.Second)
		}, want: true},
		{name: "at renewal", change: func(c *x509.Certificate) { c.NotAfter = at.Add(expectedRenewalWindow) }},
		{name: "future", change: func(c *x509.Certificate) { c.NotBefore = at.Add(time.Second) }},
		{name: "expired", change: func(c *x509.Certificate) {
			c.NotBefore, c.NotAfter = at.Add(-time.Hour), at.Add(-time.Second)
		}},
		{name: "absent SAN", change: func(c *x509.Certificate) { c.DNSNames, c.IPAddresses = nil, nil }},
		{name: "missing DNS", change: func(c *x509.Certificate) { c.DNSNames = []string{"localhost"} }},
		{name: "missing IP", change: func(c *x509.Certificate) { c.IPAddresses = nil }},
		{name: "IP in DNS", change: func(c *x509.Certificate) {
			c.DNSNames, c.IPAddresses = append(c.DNSNames, "127.0.0.1"), nil
		}},
		{name: "right issuer wrong signature", signer: foreign},
		{name: "client only", change: func(c *x509.Certificate) {
			c.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
		}},
		{name: "wrong signing usage", change: func(c *x509.Certificate) {
			c.KeyUsage = x509.KeyUsageCRLSign
		}},
		{name: "critical extension", change: func(c *x509.Certificate) {
			c.ExtraExtensions = []pkix.Extension{{Id: asn1.ObjectIdentifier{1, 2, 3, 9}, Critical: true, Value: []byte{5, 0}}}
		}},
		{name: "PSS", change: func(c *x509.Certificate) { c.SignatureAlgorithm = x509.SHA256WithRSAPSS }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			profile := profileAt(at)
			if tc.change != nil {
				tc.change(profile)
			}
			issuer := tc.signer
			if issuer.cert == nil {
				issuer = root
			}
			p := resign(t, profile, leaf.key, issuer)
			if got := p.reusableLeaf(root.cert, at, names); got != tc.want {
				t.Fatalf("reusableLeaf() = %t, want %t", got, tc.want)
			}
		})
	}
	for _, p := range []pair{{cert: leaf.cert}, {key: leaf.key}, {cert: leaf.cert, key: root.key}} {
		if p.reusableLeaf(root.cert, at, names) {
			t.Error("a missing or mismatched leaf component was accepted")
		}
	}
}

func TestRootReuse(t *testing.T) {
	t.Parallel()
	at := testInstant()
	root := testCA(t, at)
	if !root.reusableCA(at) || root.reusableCA(at.Add(-time.Second)) ||
		root.reusableCA(root.cert.NotAfter.Add(-expectedRenewalWindow)) ||
		!root.reusableCA(root.cert.NotAfter.Add(-expectedRenewalWindow-time.Second)) ||
		root.reusableCA(root.cert.NotAfter.Add(time.Second)) {
		t.Fatal("the authority validity or renewal boundary is wrong")
	}
	unusable := template("not a CA", at, 365)
	badConstraints := resign(t, unusable, root.key, pair{cert: unusable, key: root.key})
	for _, p := range []pair{{cert: root.cert}, {key: root.key}, badConstraints, {
		cert: root.cert, key: testCA(t, at).key,
	}} {
		if p.reusableCA(at) {
			t.Error("an invalid authority pair was accepted")
		}
	}
}

func TestPEMParsing(t *testing.T) {
	t.Parallel()
	key := testCA(t, testInstant()).key
	pkcs1 := pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)})
	if parsed := parseRSAKey(pkcs1); parsed == nil || !parsed.Equal(key) {
		t.Fatal("a legacy PKCS#1 RSA key cannot be read")
	}
	invalid := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: []byte("invalid ASN.1")})
	if parseRSAKey(invalid) != nil || parseRSAKey([]byte("invalid PEM")) != nil ||
		parseCertificate(invalid) != nil || parseCertificate([]byte("invalid PEM")) != nil {
		t.Fatal("invalid material was parsed")
	}
}

func TestLegacyMappedIPv6SANIsReplaced(t *testing.T) {
	t.Parallel()
	_, project := openProject(t)
	at := testInstant()
	root := testCA(t, at)
	profile := profileAt(at)
	// Python writes a mapped IPv6 address as 16 bytes in an IP SAN.
	// Override Go's usual encoding to reproduce that on-disk form.
	const address = "::ffff:192.0.2.99"
	names, err := asn1.Marshal([]asn1.RawValue{
		{Class: asn1.ClassContextSpecific, Tag: 2, Bytes: []byte("app")},
		{Class: asn1.ClassContextSpecific, Tag: 2, Bytes: []byte("localhost")},
		{Class: asn1.ClassContextSpecific, Tag: 7, Bytes: []byte{127, 0, 0, 1}},
		{Class: asn1.ClassContextSpecific, Tag: 7, Bytes: netip.MustParseAddr(address).AsSlice()},
	})
	if err != nil {
		t.Fatal(err)
	}
	profile.ExtraExtensions = []pkix.Extension{{Id: asn1.ObjectIdentifier{2, 5, 29, 17}, Value: names}}
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	der, err := x509.CreateCertificate(rand.Reader, profile, root.cert, &key.PublicKey, root.key)
	if err != nil {
		t.Fatal(err)
	}
	leaf := pair{cert: &x509.Certificate{Raw: der}, key: key}
	storeTestPair(t, project, Directory, caFiles(), root)
	storeTestPair(t, project, Directory+"/app", serviceFiles(), leaf)
	requests := []Request{{Service: "app", Hosts: []string{address}}}
	requireEnsure(t, project, requests, at, true)
	if actual := readCert(t, project, Directory+"/app/"+serviceCertFile); actual.Equal(leaf.cert) {
		t.Fatal("Ensure reused a leaf with a legacy mapped IP SAN")
	}
	requireEvidence(t, project, requests, at, root.cert)
	requireEnsure(t, project, requests, at, false)
}
