package socca

import (
	"bytes"
	"context"
	"crypto/rsa"
	"crypto/x509"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/OpenRAE/lilrae/internal/digest"
	"github.com/OpenRAE/lilrae/internal/securefile"
)

func TestRequests(t *testing.T) {
	t.Parallel()
	hosts := map[string][]string{"app": {"authored.example"}}
	requests, err := Requests([]string{"lab-ca.pem", "proxy/server.key", "app/server.pem", "app/server.key"}, hosts)
	want := []Request{{Service: "app", Hosts: []string{"authored.example"}}, {Service: "proxy"}}
	if err != nil || !reflect.DeepEqual(requests, want) {
		t.Fatalf("Requests() = %v, %v, want %v", requests, err, want)
	}
	hosts["app"][0] = "changed.example"
	if requests[0].Hosts[0] != "authored.example" {
		t.Fatal("the request retained the caller's host slice")
	}
	requests, err = Requests([]string{"lab-ca.key"}, nil)
	if err != nil || len(requests) != 0 {
		t.Fatalf("root-only Requests() = %v, %v", requests, err)
	}
	for _, outputs := range [][]string{
		{"app/keystore.p12"},
		{"app/other.pem"},
		{"somewhere/else/server.pem"},
		{"../server.pem"},
		{"wrong.pem"},
		{"app/server.key", "app/server.key"},
		{"app/server.key", "APP/server.pem"},
		{"LAB-CA.KEY/server.pem"},
	} {
		if _, err := Requests(outputs, nil); !errors.Is(err, ErrRequest) {
			t.Errorf("Requests(%v) error = %v, want ErrRequest", outputs, err)
		}
	}
}

func TestServiceNameBounds(t *testing.T) {
	t.Parallel()
	if !serviceName(strings.Repeat("a", 59)) || serviceName(strings.Repeat("a", 60)) {
		t.Fatal("service name did not use the 59-byte limit")
	}
	if !validDNS(strings.Repeat("a", 253)) || validDNS(strings.Repeat("a", 254)) {
		t.Fatal("DNS name did not use the 253-byte limit")
	}
}

func TestServiceSANTextBudget(t *testing.T) {
	t.Parallel()
	const fullHostLength = 253
	request := Request{Service: "app"}
	remaining := maxSANText - len("app") - len("localhost") - len("127.0.0.1")
	for i := 0; remaining >= fullHostLength; i++ {
		request.Hosts = append(request.Hosts, fmt.Sprintf("%s%03d", strings.Repeat("a", fullHostLength-3), i))
		remaining -= fullHostLength
	}
	request.Hosts = append(request.Hosts, strings.Repeat("b", remaining))
	if _, err := serviceNames(request); err != nil {
		t.Fatalf("SAN text at the size limit: %v", err)
	}
	request.Hosts[len(request.Hosts)-1] += "b"
	if _, err := serviceNames(request); !errors.Is(err, ErrRequest) {
		t.Fatalf("SAN text above the size limit: %v", err)
	}
}

func TestAuthorityWriteFailureDoesNotReportRotation(t *testing.T) {
	t.Parallel()
	_, project := openProject(t)
	dir, err := project.MakeSubdir(caKeyFile)
	if err != nil {
		t.Fatal(err)
	}
	if closeErr := dir.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	_, rotated, err := (storedPair{dir: project}).ensureCA(t.Context(), testInstant())
	if rotated || !errors.Is(err, ErrAccess) {
		t.Fatalf("failed authority replacement reported rotated=%t, error=%v", rotated, err)
	}
}

func TestStoredPairClosesOnlyAnOpenedDirectory(t *testing.T) {
	t.Parallel()
	if err := (storedPair{}).close(); err != nil {
		t.Fatal(err)
	}
	dir, err := securefile.OpenDir(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	if closeErr := (storedPair{dir: dir}).close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	if closeErr := dir.Close(); !errors.Is(closeErr, fs.ErrClosed) {
		t.Fatalf("closed directory reported %v, want ErrClosed", closeErr)
	}
}

func openProject(t *testing.T) (string, *securefile.Dir) {
	t.Helper()
	path := t.TempDir()
	dir, err := securefile.OpenDir(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := dir.Close(); err != nil {
			t.Error(err)
		}
	})
	return path, dir
}

func requireEnsure(t *testing.T, project *securefile.Dir, requests []Request, at time.Time, want bool) {
	t.Helper()
	if generated, err := Ensure(t.Context(), project, requests, at); err != nil || generated != want {
		t.Fatalf("Ensure() = %t, %v, want %t, nil", generated, err, want)
	}
}

func TestCancelledBundleDoesNotChangeStorage(t *testing.T) {
	t.Parallel()
	path, project := openProject(t)
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	generated, err := Ensure(ctx, project, []Request{{Service: "app"}}, testInstant())
	if generated || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Ensure() = %t, %v", generated, err)
	}
	if _, err := Inspect(ctx, project, nil, testInstant()); !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled Inspect() = %v", err)
	}
	if _, err := os.Stat(filepath.Join(path, "config")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("cancelled issuance changed storage: %v", err)
	}
}

type cancelOnFile struct {
	cancel context.CancelFunc
	done   <-chan struct{}
	err    func() error
	path   string
}

func (c cancelOnFile) Deadline() (time.Time, bool) { return time.Time{}, false }
func (c cancelOnFile) Done() <-chan struct{}       { return c.done }
func (c cancelOnFile) Value(_ any) any             { return nil }

func (c cancelOnFile) Err() error {
	if _, err := os.Stat(c.path); err == nil {
		c.cancel()
	}
	return c.err()
}

func TestCancellationReportsCompletedPairAndStopsBeforeNextPair(t *testing.T) {
	t.Parallel()
	path, project := openProject(t)
	at := testInstant()
	root := testCA(t, at)
	storeTestPair(t, project, Directory, caFiles(), root)
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	firstLeaf := filepath.Join(path, Directory, "app", serviceCertFile)
	requests := []Request{{Service: "app"}, {Service: "proxy"}}
	generated, err := Ensure(cancelOnFile{cancel: cancel, done: ctx.Done(), err: ctx.Err, path: firstLeaf}, project, requests, at)
	if !generated || !errors.Is(err, context.Canceled) {
		t.Fatalf("partially completed Ensure() = %t, %v", generated, err)
	}
	if _, err := os.Stat(filepath.Join(path, Directory, "proxy", serviceCertFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("issuance continued after cancellation: %v", err)
	}
	requireEvidence(t, project, requests[:1], at, root.cert)
}

func readCert(t *testing.T, project *securefile.Dir, path string) *x509.Certificate {
	t.Helper()
	data, err := project.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	cert := parseCertificate(data)
	if cert == nil {
		t.Fatal("certificate did not parse")
	}
	return cert
}

func requireMode(t *testing.T, path string, want fs.FileMode) {
	t.Helper()
	if runtime.GOOS == "windows" {
		return
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != want {
		t.Fatalf("mode %o, want %o", got, want)
	}
}

func TestEnsureAndInspect(t *testing.T) {
	t.Parallel()
	projectPath, project := openProject(t)
	at := testInstant()
	requests := []Request{{Service: "app", Hosts: []string{"authored.example", "2001:db8::1"}}, {Service: "proxy"}}
	requireEnsure(t, project, requests, at, true)
	ca := readCert(t, project, Directory+"/"+caCertFile)
	app := readCert(t, project, Directory+"/app/"+serviceCertFile)
	proxy := readCert(t, project, Directory+"/proxy/"+serviceCertFile)
	requireIssuedProfiles(t, ca, app, at)
	if !slices.Equal(app.DNSNames, []string{"app", "localhost", "authored.example"}) ||
		len(app.IPAddresses) != 2 || app.IPAddresses[0].String() != "127.0.0.1" ||
		app.IPAddresses[1].String() != "2001:db8::1" {
		t.Fatal("the issued SANs do not match the admitted service names")
	}

	keyPath := Directory + "/app/" + serviceKeyFile
	bundlePath := filepath.Join(projectPath, Directory)
	requireMode(t, bundlePath, 0o700)
	requireMode(t, filepath.Join(bundlePath, "app"), 0o700)
	requireMode(t, filepath.Join(bundlePath, caKeyFile), 0o600)
	requireMode(t, filepath.Join(bundlePath, caCertFile), 0o644)
	requireMode(t, filepath.Join(projectPath, keyPath), 0o600)
	requireMode(t, filepath.Join(bundlePath, "app", serviceCertFile), 0o644)
	requireEnsure(t, project, requests, at, false)
	if runtime.GOOS != "windows" {
		app = requireExposedLeafRotation(t, bundlePath, project, requests, app)
	}
	requireMode(t, filepath.Join(projectPath, keyPath), 0o600)
	requireMode(t, filepath.Join(bundlePath, "app"), 0o700)
	requireEvidence(t, project, requests, at, ca)

	appDir, err := project.Subdir(Directory + "/app")
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(appDir.ReplaceOwned(serviceKeyFile, make([]byte, maxPEMSize+1), false), appDir.Close()); err != nil {
		t.Fatal(err)
	}
	if evidence, err := Inspect(t.Context(), project, requests, at); !errors.Is(err, ErrInconsistent) || evidence != (Evidence{}) {
		t.Fatalf("Inspect() on the damaged pair = %v, %v", evidence, err)
	}
	requireEnsure(t, project, requests, at, true)
	if got := readCert(t, project, Directory+"/app/"+serviceCertFile); got.Equal(app) {
		t.Fatal("the damaged leaf was not replaced")
	}
	if got := readCert(t, project, Directory+"/proxy/"+serviceCertFile); !got.Equal(proxy) {
		t.Fatal("the valid sibling leaf was replaced")
	}
	requireEvidence(t, project, requests, at, ca)
}

func requireExposedLeafRotation(t *testing.T, bundlePath string, project *securefile.Dir, requests []Request, before *x509.Certificate) *x509.Certificate {
	t.Helper()
	at := testInstant()
	key := filepath.Join(bundlePath, "app", serviceKeyFile)
	if err := os.Chmod(key, 0o644); err != nil { //nolint:gosec // G302: a synthetic key is exposed to test renewal.
		t.Fatal(err)
	}
	if _, err := Inspect(t.Context(), project, requests, at); !errors.Is(err, ErrAccess) {
		t.Fatalf("Inspect() accepted a loose key: %v", err)
	}
	requireMode(t, key, 0o644)
	if err := os.Chmod(filepath.Join(bundlePath, "app"), 0o755); err != nil { //nolint:gosec // G302: a temporary directory is made loose to test mode repair.
		t.Fatal(err)
	}
	requireEnsure(t, project, requests, at, true)
	after := readCert(t, project, Directory+"/app/"+serviceCertFile)
	if after.Equal(before) {
		t.Fatal("Ensure reused the exposed leaf key")
	}
	return after
}

func TestInspectMissingAndInvalidDirectories(t *testing.T) {
	t.Parallel()
	path, project := openProject(t)
	at := testInstant()
	if _, err := Inspect(t.Context(), project, nil, at); !errors.Is(err, ErrInconsistent) {
		t.Fatalf("Inspect() on a fresh project = %v", err)
	}
	if err := os.MkdirAll(filepath.Join(path, Directory), 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(t.Context(), project, []Request{{Service: "app"}}, at); !errors.Is(err, ErrInconsistent) {
		t.Fatalf("Inspect() with no service directory = %v", err)
	}
	if err := project.Replace(Directory+"/app", []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := Inspect(t.Context(), project, []Request{{Service: "app"}}, at); !errors.Is(err, ErrAccess) {
		t.Fatalf("Inspect() with a non-directory service = %v", err)
	}
}

func TestEnsureKeepsConfigMode(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode bits")
	}
	path, project := openProject(t)
	config := filepath.Join(path, "config")
	if err := os.Mkdir(config, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(config, 0o775); err != nil { //nolint:gosec // G302: this is a temporary directory with a deliberately unsafe mode.
		t.Fatal(err)
	}
	if _, err := Ensure(t.Context(), project, nil, testInstant()); !errors.Is(err, ErrAccess) {
		t.Fatalf("Ensure() with a writable configuration parent = %v", err)
	}
	requireMode(t, config, 0o775)
	if _, err := os.Stat(filepath.Join(path, Directory)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("Ensure() created a bundle under the refused parent: %v", err)
	}
}

func TestEnsureReplacesClientOnlyAuthority(t *testing.T) {
	t.Parallel()
	_, project := openProject(t)
	at := testInstant()
	profile := template("restricted root", at, 365)
	profile.IsCA = true
	profile.KeyUsage = x509.KeyUsageCertSign
	profile.ExtKeyUsage = []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}
	root, err := issue(profile, pair{}, 1024)
	if err != nil {
		t.Fatal(err)
	}
	storeTestPair(t, project, Directory, caFiles(), root)
	requests := []Request{{Service: "app"}}
	requireEnsure(t, project, requests, at, true)
	if ca := readCert(t, project, Directory+"/"+caCertFile); ca.Equal(root.cert) {
		t.Fatal("Ensure retained a client-only authority")
	}
	requireEnsure(t, project, requests, at, false)
}

func TestEnsureReplacesLeafWithoutSigningUsage(t *testing.T) {
	t.Parallel()
	_, project := openProject(t)
	at := testInstant()
	root := testCA(t, at)
	profile := profileAt(at)
	profile.KeyUsage = x509.KeyUsageCRLSign
	leaf, err := issue(profile, root, 1024)
	if err != nil {
		t.Fatal(err)
	}
	storeTestPair(t, project, Directory, caFiles(), root)
	storeTestPair(t, project, Directory+"/app", serviceFiles(), leaf)
	requests := []Request{{Service: "app"}}
	if _, err := Inspect(t.Context(), project, requests, at); !errors.Is(err, ErrInconsistent) {
		t.Fatalf("Inspect() accepted a leaf without signing usage: %v", err)
	}
	requireEnsure(t, project, requests, at, true)
	actual := readCert(t, project, Directory+"/app/"+serviceCertFile)
	if actual.Equal(leaf.cert) || actual.KeyUsage&x509.KeyUsageDigitalSignature == 0 {
		t.Fatal("Ensure did not replace the leaf with a server signing certificate")
	}
	requireEvidence(t, project, requests, at, root.cert)
}

func storeTestPair(t *testing.T, project *securefile.Dir, path string, files pairFiles, p pair) {
	t.Helper()
	dir, err := project.PrivateSubdir(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(files.write(dir, p), dir.Close()); err != nil {
		t.Fatal(err)
	}
}

func requireIssuedProfiles(t *testing.T, ca, leaf *x509.Certificate, at time.Time) {
	t.Helper()
	if !ca.IsCA || !ca.MaxPathLenZero || ca.Subject.CommonName != "APTL Lab Local CA" ||
		!ca.NotAfter.Equal(at.AddDate(0, 0, 3650)) || !leaf.NotAfter.Equal(at.AddDate(0, 0, 1825)) ||
		leaf.Subject.CommonName != "aptl-app" ||
		!bytes.Equal(leaf.AuthorityKeyId, ca.SubjectKeyId) {
		t.Fatal("the installed certificate profiles differ from the SOC contract")
	}
	for cert, want := range map[*x509.Certificate]int{ca: 4096, leaf: 2048} {
		public, ok := cert.PublicKey.(*rsa.PublicKey)
		if !ok || public.N.BitLen() != want || cert.SignatureAlgorithm != x509.SHA256WithRSA {
			t.Fatal("the installed RSA key or signature is wrong")
		}
	}
}

func requireEvidence(t *testing.T, project *securefile.Dir, requests []Request, at time.Time, ca *x509.Certificate) {
	t.Helper()
	evidence, err := Inspect(t.Context(), project, requests, at)
	want := Evidence{PublicRootSHA256: digest.SHA256Hex(ca.Raw), ChainValid: true, SANValid: true}
	if err != nil || evidence != want {
		t.Fatalf("Inspect() = %v, %v, want %v", evidence, err, want)
	}
}

func testReissueAfterRootDamage(t *testing.T, damage func(*testing.T, string, *securefile.Dir)) {
	t.Helper()
	path, project := openProject(t)
	at := testInstant()
	root := testCA(t, at)
	storeTestPair(t, project, Directory, caFiles(), root)
	requests := []Request{{Service: "app"}}
	requireEnsure(t, project, requests, at, true)
	before := readCert(t, project, Directory+"/app/"+serviceCertFile)
	damage(t, path, project)
	requireEnsure(t, project, requests, at, true)
	ca := readCert(t, project, Directory+"/"+caCertFile)
	after := readCert(t, project, Directory+"/app/"+serviceCertFile)
	if ca.Equal(root.cert) || after.Equal(before) {
		t.Fatal("both the root and leaf must change after root key damage")
	}
	requireEvidence(t, project, requests, at, ca)
}

func TestEnsureReissuesLeavesAfterRootLoss(t *testing.T) {
	t.Parallel()
	testReissueAfterRootDamage(t, func(t *testing.T, _ string, project *securefile.Dir) {
		t.Helper()
		if err := project.Remove(Directory + "/" + caKeyFile); err != nil {
			t.Fatal(err)
		}
	})
}

func TestEnsureReissuesLeavesAfterRootExposure(t *testing.T) {
	t.Parallel()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX mode bits")
	}
	testReissueAfterRootDamage(t, func(t *testing.T, path string, _ *securefile.Dir) {
		t.Helper()
		if err := os.Chmod(filepath.Join(path, Directory, caKeyFile), 0o644); err != nil { //nolint:gosec // G302: expose a synthetic test key to exercise the renewal rule.
			t.Fatal(err)
		}
	})
}

func TestEnsureRefusesBeforeWriting(t *testing.T) {
	t.Parallel()
	path, project := openProject(t)
	for _, requests := range [][]Request{
		{{Service: "../outside"}},
		{{Service: "a"}, {Service: "A"}},
		{{Service: "app", Hosts: []string{"https://not-a-host"}}},
		{{Service: caKeyFile}},
	} {
		if _, err := Ensure(t.Context(), project, requests, testInstant()); !errors.Is(err, ErrRequest) {
			t.Fatalf("invalid Ensure() = %v, want ErrRequest", err)
		}
	}
	if _, err := os.Stat(filepath.Join(path, "config")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("invalid requests created config: %v", err)
	}

	bundle := filepath.Join(path, Directory)
	if err := os.MkdirAll(bundle, 0o700); err != nil {
		t.Fatal(err)
	}
	outside := t.TempDir()
	if err := os.Symlink(outside, filepath.Join(bundle, "app")); err != nil {
		if runtime.GOOS == "windows" && errors.Is(err, fs.ErrPermission) {
			t.Skip("link creation is unavailable")
		}
		t.Fatal(err)
	}
	if _, err := Ensure(t.Context(), project, []Request{{Service: "app"}}, testInstant()); !errors.Is(err, ErrAccess) ||
		strings.Contains(err.Error(), outside) {
		t.Fatalf("linked Ensure() returned %v", err)
	}
	if _, err := os.Stat(filepath.Join(bundle, caKeyFile)); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a refused request created CA material: %v", err)
	}
}
