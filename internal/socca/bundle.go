// Package socca issues the local SOC authority and service certificates.
package socca

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"syscall"
	"time"

	"github.com/OpenRAE/lilrae/internal/digest"
	"github.com/OpenRAE/lilrae/internal/securefile"
)

const (
	// Directory is the bundle path below the project root.
	Directory       = configDirectory + "/" + bundleDirectory
	configDirectory = "config"
	bundleDirectory = "soc_certs"
)

var (
	// ErrRequest identifies an unsupported or inconsistent request.
	ErrRequest = errors.New("invalid SOC certificate request")
	// ErrAccess identifies a failure to open or store managed material safely.
	ErrAccess = errors.New("SOC certificate storage is unavailable")
	// ErrIssue identifies a failure to issue valid material.
	ErrIssue = errors.New("SOC certificate issuance failed")
	// ErrInconsistent identifies a bundle that is missing or ineligible for reuse.
	ErrInconsistent = errors.New("SOC certificate bundle is inconsistent")
)

// Evidence describes a verified SOC bundle without exposing a path or a key.
type Evidence struct {
	PublicRootSHA256 string `json:"public_root_sha256"`
	ChainValid       bool   `json:"chain_valid"`
	SANValid         bool   `json:"san_valid"`
}

// Ensure preserves reusable material and issues missing or ineligible pairs.
// The caller owns the opened project root and holds its lifecycle mutation lock.
// The result reports whether any pair was replaced, including on cancellation.
func Ensure(ctx context.Context, project *securefile.Dir, requests []Request, at time.Time) (generated bool, err error) {
	bundle, err := openBundle(ctx, project, requests, at, true)
	if err != nil {
		return false, err
	}
	defer func() {
		err = errors.Join(err, bundle.close())
	}()
	return bundle.ensure(ctx, at)
}

// Inspect verifies the same reuse rules as Ensure and returns public evidence.
// The caller holds the lifecycle observation boundary. Inspect changes no files.
func Inspect(ctx context.Context, project *securefile.Dir, requests []Request, at time.Time) (evidence Evidence, err error) {
	bundle, err := openBundle(ctx, project, requests, at, false)
	if err != nil {
		return Evidence{}, err
	}
	defer func() {
		err = errors.Join(err, bundle.close())
		if err != nil {
			evidence = Evidence{}
		}
	}()
	if cause := bundleCancellation(ctx); cause != nil {
		return Evidence{}, cause
	}
	if !bundle.authority.pair.reusableCA(at) {
		return Evidence{}, ErrInconsistent
	}
	root := bundle.authority.pair.cert
	for _, service := range bundle.services {
		if err := bundleCancellation(ctx); err != nil {
			return Evidence{}, err
		}
		if !service.pair.reusableLeaf(root, at, service.plan.names) {
			return Evidence{}, ErrInconsistent
		}
	}
	if err := bundleCancellation(ctx); err != nil {
		return Evidence{}, err
	}
	return Evidence{PublicRootSHA256: digest.SHA256Hex(root.Raw), ChainValid: true, SANValid: true}, nil
}

type storedPair struct {
	dir  *securefile.Dir
	pair pair
}

type servicePair struct {
	storedPair

	plan servicePlan
}

type bundleFiles struct {
	authority storedPair
	services  []servicePair
}

func bundleCancellation(ctx context.Context) error {
	if err := ctx.Err(); err != nil {
		return fmt.Errorf("certificate operation canceled: %w", err)
	}
	return nil
}

func openBundle(ctx context.Context, project *securefile.Dir, requests []Request, at time.Time, forWrite bool) (*bundleFiles, error) {
	if err := bundleCancellation(ctx); err != nil {
		return nil, err
	}
	if project == nil || at.IsZero() {
		return nil, ErrRequest
	}
	plans, err := prepare(requests)
	if err != nil {
		return nil, err
	}
	if ownerErr := project.CheckOwner(0o022); ownerErr != nil {
		return nil, bounded(ErrAccess, ownerErr)
	}
	config, err := openConfig(ctx, project, forWrite)
	if err != nil {
		return nil, err
	}
	authority, openErr := openPair(ctx, config, bundleDirectory, caFiles(), forWrite)
	if closeErr := config.Close(); closeErr != nil {
		err = errors.Join(openErr, bounded(ErrAccess, closeErr))
		if openErr == nil {
			err = errors.Join(err, bounded(ErrAccess, authority.dir.Close()))
		}
		return nil, err
	}
	if openErr != nil {
		return nil, openErr
	}
	bundle := &bundleFiles{authority: authority, services: make([]servicePair, 0, len(plans))}
	for _, plan := range plans {
		service, openErr := openPair(ctx, authority.dir, plan.service, serviceFiles(), forWrite)
		if openErr != nil {
			return nil, errors.Join(openErr, bundle.close())
		}
		bundle.services = append(bundle.services, servicePair{plan: plan, storedPair: service})
	}
	return bundle, nil
}

func openConfig(ctx context.Context, project *securefile.Dir, forWrite bool) (*securefile.Dir, error) {
	dir, err := project.Subdir(configDirectory)
	if forWrite && directoryMissing(err) {
		if cause := bundleCancellation(ctx); cause != nil {
			return nil, cause
		}
		dir, err = project.MakeSubdir(configDirectory)
	}
	if err != nil {
		return nil, directoryError(err, forWrite)
	}
	if err := dir.CheckOwner(0o022); err != nil {
		return nil, bounded(ErrAccess, errors.Join(err, dir.Close()))
	}
	return dir, nil
}

func openPair(ctx context.Context, parent *securefile.Dir, path string, files pairFiles, forWrite bool) (storedPair, error) {
	if err := bundleCancellation(ctx); err != nil {
		return storedPair{}, err
	}
	dir, err := openDirectory(parent, path, forWrite)
	if err != nil {
		return storedPair{}, directoryError(err, forWrite)
	}
	material, err := files.read(dir, forWrite)
	if err != nil {
		return storedPair{}, bounded(ErrAccess, errors.Join(err, dir.Close()))
	}
	return storedPair{dir: dir, pair: material}, nil
}

func openDirectory(parent *securefile.Dir, path string, forWrite bool) (*securefile.Dir, error) {
	dir, err := parent.Subdir(path)
	if forWrite && directoryMissing(err) {
		dir, err = parent.MakeSubdir(path)
	}
	if err != nil {
		return nil, err
	}
	if err := checkDirectory(dir, forWrite); err != nil {
		return nil, errors.Join(err, dir.Close())
	}
	return dir, nil
}

func checkDirectory(dir *securefile.Dir, forWrite bool) error {
	if !forWrite {
		return dir.CheckOwner(0o077)
	}
	if err := dir.CheckOwner(0o022); err != nil {
		return err
	}
	return dir.SetPrivateMode()
}

func directoryError(err error, forWrite bool) error {
	if !forWrite && directoryMissing(err) {
		return bounded(ErrInconsistent, err)
	}
	return bounded(ErrAccess, err)
}

func directoryMissing(err error) bool {
	// Windows also matches ErrNotExist for an existing non-directory entry.
	return errors.Is(err, fs.ErrNotExist) && !errors.Is(err, syscall.ENOTDIR)
}

func (b *bundleFiles) close() error {
	closeErr := b.authority.dir.Close()
	for _, service := range b.services {
		closeErr = errors.Join(closeErr, service.dir.Close())
	}
	return bounded(ErrAccess, closeErr)
}

func (b *bundleFiles) ensure(ctx context.Context, at time.Time) (bool, error) {
	authority, rotated, err := b.authority.ensureCA(ctx, at)
	if err != nil {
		return rotated, err
	}
	generated := rotated
	for _, service := range b.services {
		changed, err := service.ensure(ctx, at, authority)
		generated = generated || changed
		if err != nil {
			return generated, err
		}
	}
	return generated, bundleCancellation(ctx)
}

func (p storedPair) ensureCA(ctx context.Context, at time.Time) (pair, bool, error) {
	if cause := bundleCancellation(ctx); cause != nil {
		return pair{}, false, cause
	}
	files := caFiles()
	if p.pair.reusableCA(at) {
		return p.pair, false, bounded(ErrAccess, files.restrict(p.dir))
	}
	authority, err := createCA(at)
	if err != nil {
		return pair{}, false, bounded(ErrIssue, err)
	}
	if !authority.reusableCA(at) {
		return pair{}, false, ErrIssue
	}
	if cause := bundleCancellation(ctx); cause != nil {
		return pair{}, false, cause
	}
	err = bounded(ErrAccess, files.write(p.dir, authority))
	return authority, err == nil, err
}

func (p servicePair) ensure(ctx context.Context, at time.Time, authority pair) (bool, error) {
	if cause := bundleCancellation(ctx); cause != nil {
		return false, cause
	}
	files := serviceFiles()
	if p.pair.reusableLeaf(authority.cert, at, p.plan.names) {
		return false, bounded(ErrAccess, files.restrict(p.dir))
	}
	leaf, err := createLeaf(at, p.plan, authority)
	if err != nil {
		return false, bounded(ErrIssue, err)
	}
	if !leaf.reusableLeaf(authority.cert, at, p.plan.names) {
		return false, ErrIssue
	}
	if cause := bundleCancellation(ctx); cause != nil {
		return false, cause
	}
	err = bounded(ErrAccess, files.write(p.dir, leaf))
	return err == nil, err
}

type failure struct {
	kind  error
	cause error
}

func (f failure) Error() string   { return f.kind.Error() }
func (f failure) Unwrap() []error { return []error{f.kind, f.cause} }

func bounded(kind, cause error) error {
	if cause == nil {
		return nil
	}
	return failure{kind, cause}
}
