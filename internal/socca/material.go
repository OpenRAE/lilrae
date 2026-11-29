package socca

import (
	"bytes"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"time"

	"github.com/OpenRAE/lilrae/internal/certverify"
	"github.com/OpenRAE/lilrae/internal/securefile"
)

const (
	caCertFile                    = "lab-ca.pem"
	caKeyFile                     = "lab-ca.key"
	serviceCertFile               = "server.pem"
	serviceKeyFile                = "server.key"
	maxPEMSize                    = 128 << 10
	maxSANText                    = 32 << 10
	certMode                      = 0o644
	keyMode                       = 0o600
	renewalWindow   time.Duration = 2_592_000_000_000_000 // 30 days in nanoseconds.
)

type pair struct {
	cert *x509.Certificate
	key  *rsa.PrivateKey
}

type pairFiles struct {
	cert string
	key  string
}

func caFiles() pairFiles      { return pairFiles{caCertFile, caKeyFile} }
func serviceFiles() pairFiles { return pairFiles{serviceCertFile, serviceKeyFile} }

func (files pairFiles) read(dir *securefile.Dir, forWrite bool) (pair, error) {
	certPEM, certErr := readPEM(dir, files.cert, false, forWrite)
	keyPEM, keyErr := readPEM(dir, files.key, true, forWrite)
	defer clear(keyPEM)
	if err := errors.Join(certErr, keyErr); err != nil {
		return pair{}, err
	}
	return pair{cert: parseCertificate(certPEM), key: parseRSAKey(keyPEM)}, nil
}

func readPEM(dir *securefile.Dir, name string, private, forWrite bool) ([]byte, error) {
	file, err := dir.Open(name)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if err := securefile.CheckFileOwner(file, private); err != nil {
		closeErr := file.Close()
		if forWrite && closeErr == nil && securefile.IsReason(err, securefile.ReasonNotPrivate) {
			// Ownership passed, but the permissions may have exposed the material.
			return nil, nil
		}
		return nil, errors.Join(err, closeErr)
	}
	data, readErr := io.ReadAll(io.LimitReader(file, maxPEMSize+1))
	if err := errors.Join(readErr, file.Close()); err != nil {
		clear(data)
		return nil, err
	}
	if len(data) > maxPEMSize {
		clear(data)
		return nil, nil
	}
	return data, nil
}

func parseCertificate(data []byte) *x509.Certificate {
	block, rest := pem.Decode(data)
	if block == nil || block.Type != "CERTIFICATE" || len(bytes.TrimSpace(rest)) != 0 {
		return nil
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil
	}
	return cert
}

func parseRSAKey(data []byte) *rsa.PrivateKey {
	block, rest := pem.Decode(data)
	if block == nil || len(bytes.TrimSpace(rest)) != 0 {
		return nil
	}
	defer clear(block.Bytes)
	if block.Type == "RSA PRIVATE KEY" {
		key, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil
		}
		return key
	}
	if block.Type != "PRIVATE KEY" {
		return nil
	}
	key, err := x509.ParsePKCS8PrivateKey(block.Bytes)
	if err != nil {
		return nil
	}
	rsaKey, ok := key.(*rsa.PrivateKey)
	if !ok {
		return nil
	}
	return rsaKey
}

func (p pair) reusable(policy certverify.Policy) bool {
	if p.cert == nil || p.key == nil || p.cert.NotAfter.Sub(policy.Time) <= renewalWindow {
		return false
	}
	return certverify.MatchesKey(p.cert, p.key.Public()) && certverify.Verify(p.cert, policy) == nil
}

func (p pair) reusableCA(at time.Time) bool {
	return p.reusable(certverify.Policy{
		Roots: []*x509.Certificate{p.cert}, Time: at,
		Usages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, Path: certverify.SelfSignedCA,
	})
}

func (p pair) reusableLeaf(root *x509.Certificate, at time.Time, names certverify.Names) bool {
	if p.cert == nil || !rsaPKCS1Signature(p.cert.SignatureAlgorithm) {
		return false
	}
	return p.reusable(certverify.Policy{
		Roots: []*x509.Certificate{root}, Time: at, Names: names,
		Usages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}, Path: certverify.DirectLeaf,
		KeyUsage: x509.KeyUsageDigitalSignature,
	})
}

func rsaPKCS1Signature(algorithm x509.SignatureAlgorithm) bool {
	return algorithm == x509.SHA256WithRSA ||
		algorithm == x509.SHA384WithRSA || algorithm == x509.SHA512WithRSA
}

func (files pairFiles) restrict(dir *securefile.Dir) error {
	return errors.Join(dir.Chmod(files.key, keyMode), dir.Chmod(files.cert, certMode))
}

func (files pairFiles) write(dir *securefile.Dir, p pair) error {
	der, err := x509.MarshalPKCS8PrivateKey(p.key)
	if err != nil {
		return fmt.Errorf("encode private key: %w", err)
	}
	defer clear(der)
	private := pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der})
	defer clear(private)
	if err := dir.ReplaceOwned(files.key, private, false); err != nil {
		return err
	}
	public := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: p.cert.Raw})
	return dir.ReplaceOwned(files.cert, public, true)
}

func createCA(at time.Time) (pair, error) {
	profile := template("APTL Lab Local CA", at, 3650)
	profile.IsCA, profile.MaxPathLenZero = true, true
	profile.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageCertSign | x509.KeyUsageCRLSign
	return issue(profile, pair{}, 4096)
}

func createLeaf(at time.Time, plan servicePlan, authority pair) (pair, error) {
	profile := template("aptl-"+plan.service, at, 1825)
	profile.KeyUsage = x509.KeyUsageDigitalSignature | x509.KeyUsageKeyEncipherment
	profile.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}
	profile.DNSNames = plan.names.DNS
	for _, address := range plan.names.IP {
		profile.IPAddresses = append(profile.IPAddresses, net.IP(address.AsSlice()))
	}
	return issue(profile, authority, 2048)
}

func template(name string, at time.Time, days int) *x509.Certificate {
	return &x509.Certificate{
		Subject:   pkix.Name{Organization: []string{"APTL"}, CommonName: name},
		NotBefore: at.UTC(), NotAfter: at.UTC().AddDate(0, 0, days),
		BasicConstraintsValid: true, SignatureAlgorithm: x509.SHA256WithRSA,
	}
}

func issue(profile *x509.Certificate, authority pair, bits int) (pair, error) {
	key, err := rsa.GenerateKey(rand.Reader, bits)
	if err != nil {
		return pair{}, fmt.Errorf("generate RSA key: %w", err)
	}
	id := sha256.Sum256(x509.MarshalPKCS1PublicKey(&key.PublicKey))
	profile.SubjectKeyId = id[:20]
	if profile.IsCA {
		authority = pair{cert: profile, key: key}
	}
	der, err := x509.CreateCertificate(rand.Reader, profile, authority.cert, &key.PublicKey, authority.key)
	if err != nil {
		return pair{}, fmt.Errorf("issue X.509 certificate: %w", err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		return pair{}, fmt.Errorf("parse issued certificate: %w", err)
	}
	return pair{cert: cert, key: key}, nil
}
