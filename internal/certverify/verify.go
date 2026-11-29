// Package certverify verifies offline X.509 material with caller-supplied trust.
package certverify

import (
	"bytes"
	"crypto"
	"crypto/x509"
	"encoding/asn1"
	"errors"
	"net/netip"
	"slices"
	"time"
)

// Path selects the allowed relationship between the certificate and the roots.
type Path uint8

const (
	// Chain accepts a path through intermediates to an explicit root.
	Chain Path = iota
	// DirectLeaf requires an end-entity certificate directly issued by a root.
	DirectLeaf
	// SelfSignedCA requires a self-signed authority present among the roots.
	SelfSignedCA
)

// Names requires literal SAN entries. DNS text is case-sensitive here.
type Names struct {
	DNS []string
	IP  []netip.Addr
}

// Policy supplies the entire trust and identity decision for Verify. Use
// ExtKeyUsageAny explicitly when the caller does not constrain extended usage.
type Policy struct {
	Roots         []*x509.Certificate
	Intermediates []*x509.Certificate
	Time          time.Time
	Usages        []x509.ExtKeyUsage
	KeyUsage      x509.KeyUsage
	Path          Path
	Names         Names
	Hostname      string
	CommonName    string
	Exact         *x509.Certificate
}

var (
	// ErrPolicy identifies missing or invalid trust inputs.
	ErrPolicy = errors.New("certificate verification policy is incomplete")
	// ErrChain identifies a certificate that fails path or purpose checks.
	ErrChain = errors.New("certificate chain is invalid")
	// ErrIdentity identifies a certificate that fails an explicit identity pin.
	ErrIdentity = errors.New("certificate identity does not match")
)

// Verify checks the path and identities without consulting system roots or the
// wall clock. Failures do not include the certificate or its field values.
func Verify(cert *x509.Certificate, policy Policy) error {
	if len(policy.Roots) == 0 || policy.Time.IsZero() || len(policy.Usages) == 0 || policy.Path > SelfSignedCA {
		return ErrPolicy
	}
	roots, err := pool(policy.Roots)
	if err != nil {
		return err
	}
	intermediates, err := pool(policy.Intermediates)
	if err != nil {
		return err
	}
	if cert == nil || len(cert.Raw) == 0 || cert.KeyUsage&policy.KeyUsage != policy.KeyUsage {
		return ErrChain
	}
	chains, err := cert.Verify(x509.VerifyOptions{
		Roots: roots, Intermediates: intermediates, CurrentTime: policy.Time,
		KeyUsages: policy.Usages, DNSName: policy.Hostname,
	})
	if err != nil || !allowsPath(cert, policy.Path, chains) {
		return ErrChain
	}
	if !matchesIdentity(cert, policy) {
		return ErrIdentity
	}
	return nil
}

func pool(certs []*x509.Certificate) (*x509.CertPool, error) {
	result := x509.NewCertPool()
	for _, cert := range certs {
		if cert == nil || len(cert.Raw) == 0 {
			return nil, ErrPolicy
		}
		result.AddCert(cert)
	}
	return result, nil
}

func allowsPath(cert *x509.Certificate, path Path, chains [][]*x509.Certificate) bool {
	switch path {
	case Chain:
		return true
	case DirectLeaf:
		return !cert.IsCA && slices.ContainsFunc(chains, func(chain []*x509.Certificate) bool {
			return len(chain) == 2
		})
	case SelfSignedCA:
		return cert.BasicConstraintsValid && cert.IsCA &&
			bytes.Equal(cert.RawSubject, cert.RawIssuer) &&
			cert.CheckSignatureFrom(cert) == nil &&
			slices.ContainsFunc(chains, func(chain []*x509.Certificate) bool {
				return len(chain) == 1
			})
	default:
		return false
	}
}

func matchesIdentity(cert *x509.Certificate, policy Policy) bool {
	return (policy.Exact == nil || cert.Equal(policy.Exact)) &&
		(policy.CommonName == "" || soleCommonName(cert) == policy.CommonName) &&
		containsNames(cert, policy.Names)
}

func soleCommonName(cert *x509.Certificate) string {
	commonName := asn1.ObjectIdentifier{2, 5, 4, 3}
	var name string
	found := false
	for _, attribute := range cert.Subject.Names {
		if attribute.Type.Equal(commonName) {
			value, ok := attribute.Value.(string)
			if found || !ok {
				return ""
			}
			name, found = value, true
		}
	}
	return name
}

func containsNames(cert *x509.Certificate, names Names) bool {
	for _, required := range names.DNS {
		if !slices.Contains(cert.DNSNames, required) {
			return false
		}
	}
	for _, required := range names.IP {
		found := false
		for _, candidate := range cert.IPAddresses {
			if addr, ok := netip.AddrFromSlice(candidate); ok && addr.Unmap() == required.Unmap() {
				found = true
				break
			}
		}
		if !found {
			return false
		}
	}
	return true
}

// MatchesKey checks a public key derived from a private key against cert.
func MatchesKey(cert *x509.Certificate, public crypto.PublicKey) bool {
	if cert == nil {
		return false
	}
	key, ok := cert.PublicKey.(interface {
		Equal(other crypto.PublicKey) bool
	})
	return ok && key.Equal(public)
}
