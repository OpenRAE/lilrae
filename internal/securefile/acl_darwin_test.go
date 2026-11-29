package securefile

import (
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"testing"
)

func addTestACL(t *testing.T, path, entry string) {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "/bin/chmod", "+a", entry, path) //nolint:gosec // G204: the synthetic ACL and fixture path are test-owned arguments.
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("set test access rule: %v: %s", err, output)
	}
}

func TestOwnershipChecksMacOSExtendedAccess(t *testing.T) {
	t.Parallel()
	root, dir := newTree(t)
	addTestACL(t, root, "everyone deny writeextattr")
	if err := dir.CheckOwner(0o022); err != nil {
		t.Fatalf("an ACL with only a deny entry grants no extra access: %v", err)
	}
	if err := dir.ReplaceOwned("key", []byte("synthetic test key"), false); err != nil {
		t.Fatal(err)
	}
	addTestACL(t, filepath.Join(root, "key"), "everyone allow read")
	file, err := dir.Open("key")
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, file)
	wantReason(t, CheckFileOwner(file, true), ReasonNotPrivate)
}

func TestOwnedMacOSReplacementDoesNotWriteThroughAnInheritedGrant(t *testing.T) {
	t.Parallel()
	root, dir := newTree(t)
	addTestACL(t, root, "everyone allow read,file_inherit")
	wantReason(t, dir.CheckOwner(0o022), ReasonNotPrivate)
	wantReason(t, dir.ReplaceOwned("key", []byte("synthetic test key"), false), ReasonNotPrivate)
	if _, err := os.Stat(filepath.Join(root, "key")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("an unsafe key was published: %v", err)
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) != 0 {
		t.Fatal("an unsafe staging file remains")
	}
}
