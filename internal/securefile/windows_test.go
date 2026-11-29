//go:build windows

package securefile

import (
	"context"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"testing"
	"unsafe"

	"golang.org/x/sys/windows"
)

// attributeInfo models a reparse tag that Go does not classify as a symlink.
type attributeInfo struct {
	fs.FileInfo

	attributes syscall.Win32FileAttributeData
}

func (i attributeInfo) Sys() any { return &i.attributes }

func TestRegularInfoRefusesEveryReparseAttribute(t *testing.T) {
	root, _ := newTree(t)
	writeFile(t, root, "f", "data")
	info, err := os.Stat(filepath.Join(root, "f"))
	if err != nil {
		t.Fatal(err)
	}
	entry := attributeInfo{FileInfo: info}
	if err := regularInfo("open", "f", entry); err != nil {
		t.Fatalf("ordinary regular file = %v, want nil", err)
	}
	entry.attributes.FileAttributes = windows.FILE_ATTRIBUTE_REPARSE_POINT
	wantReason(t, regularInfo("open", "f", entry), ReasonSymlink)
}

func TestNativeOpenRefusesALinkBeforeAnyPathCheck(t *testing.T) {
	root, _ := newTree(t)
	writeFile(t, root, "target", "secret")
	symlink(t, root, "target", "link")
	parent, err := os.OpenRoot(root)
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, parent)
	symlink(t, root, "missing", "dangling")
	for _, leaf := range []string{"link", "dangling"} {
		for _, disposition := range []uint32{windows.FILE_OPEN, windows.FILE_OPEN_IF} {
			file, err := openEntry("open", leaf, parent, leaf, windows.FILE_GENERIC_READ|windows.FILE_GENERIC_WRITE, disposition)
			if file != nil {
				closeOnCleanup(t, file)
				t.Fatal("native open returned a link target before any path check")
			}
			wantReason(t, err, ReasonSymlink)
		}
	}
	if _, err := os.Stat(filepath.Join(root, "missing")); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("dangling link target = %v, want it to remain absent", err)
	}
}

func TestRestrictToOwnerSetsAProtectedReadOnlyList(t *testing.T) {
	root, d := newTree(t)
	writeFile(t, root, "key", "secret")
	if err := d.RestrictToOwner("key"); err != nil {
		t.Fatal(err)
	}
	checkOwnerReadList(t, root, d)
}

func TestCreateOwnerReadPublishesProtectedFile(t *testing.T) {
	root, d := newTree(t)
	if err := d.CreateOwnerRead("key", []byte("secret")); err != nil {
		t.Fatal(err)
	}
	checkOwnerReadList(t, root, d)

	if err := d.CreateOwnerRead("key", []byte("replacement")); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("existing key: %v, want fs.ErrExist", err)
	}
	checkOwnerReadList(t, root, d)
	if got := names(t, root, "."); len(got) != 1 || got[0] != "key" {
		t.Fatalf("unexpected directory contents after refusal: %v", got)
	}
}

func checkOwnerReadList(t *testing.T, root string, d *Dir) {
	t.Helper()
	sd, err := windows.GetNamedSecurityInfo(filepath.Join(root, "key"), windows.SE_FILE_OBJECT, windows.DACL_SECURITY_INFORMATION)
	if err != nil {
		t.Fatal(err)
	}
	control, _, err := sd.Control()
	if err != nil {
		t.Fatal(err)
	}
	if control&windows.SE_DACL_PROTECTED == 0 {
		t.Errorf("the access list %s inherits entries, want a protected list", sd)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if dacl.AceCount != 1 {
		t.Fatalf("the access list %s has %d entries, want 1", sd, dacl.AceCount)
	}
	var ace *windows.ACCESS_ALLOWED_ACE
	if aceErr := windows.GetAce(dacl, 0, &ace); aceErr != nil {
		t.Fatal(aceErr)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sid := (*windows.SID)(unsafe.Pointer(&ace.SidStart)) //nolint:gosec // G103: the Win32 layout of an access entry puts its SID at SidStart.
	// FILE_GENERIC_READ is the right that icacls grants with R.
	if ace.Header.AceType != windows.ACCESS_ALLOWED_ACE_TYPE || ace.Mask != windows.FILE_GENERIC_READ || !sid.Equals(user.User.Sid) {
		t.Errorf("the access list is %s, want one entry that lets only the current user read", sd)
	}
	if got, err := d.ReadFile("key"); err != nil || string(got) != "secret" {
		t.Errorf("ReadFile() = %q, %v, want the owner to read the key", got, err)
	}
}

func TestOwnerOnlyReplacementRefusesInheritedReadAccess(t *testing.T) {
	root, dir := newTree(t)
	setTestInheritedAccess(t, root, "OICI", "FR")
	writeFile(t, root, "key", "synthetic old key")
	wantReason(t, checkWindowsFile(t, dir, "key", true), ReasonNotPrivate)

	staging, err := openTemporary("test", "stage", dir.h.root, "stage", privateFileMode, true)
	if err != nil {
		t.Fatal(err)
	}
	if err := errors.Join(CheckFileOwner(staging, true), staging.Close()); err != nil {
		t.Fatalf("the empty staging file inherited public access: %v", err)
	}
	if err := dir.ReplaceOwned("key", []byte("synthetic new key"), false); err != nil {
		t.Fatal(err)
	}
	if err := checkWindowsFile(t, dir, "key", true); err != nil {
		t.Fatalf("the replaced key inherited public access: %v", err)
	}
}

func TestManagedStorageRefusesInheritedWriteAccess(t *testing.T) {
	root, dir := newTree(t)
	setTestInheritedAccess(t, root, "OICI", "FW")
	wantReason(t, dir.CheckOwner(0o022), ReasonNotPrivate)
	writeFile(t, root, "cert", "synthetic old trust anchor")
	wantReason(t, checkWindowsFile(t, dir, "cert", false), ReasonNotPrivate)

	if err := dir.ReplaceOwned("cert", []byte("synthetic new trust anchor"), true); err != nil {
		t.Fatal(err)
	}
	if err := checkWindowsFile(t, dir, "cert", false); err != nil {
		t.Fatalf("the public certificate inherited write access: %v", err)
	}
	wantReason(t, checkWindowsFile(t, dir, "cert", true), ReasonNotPrivate)
	setTestInheritedAccess(t, root, "OICI", "FR")
	if err := dir.CheckOwner(0o022); err != nil {
		t.Fatalf("the directory only grants read access: %v", err)
	}
}

func TestDirectoryChecksEffectiveWritesSeparatelyFromChildInheritance(t *testing.T) {
	root, dir := newTree(t)
	setTestInheritedAccess(t, root, "OICIIO", "FW")
	if err := dir.CheckOwner(0o022); err != nil {
		t.Fatalf("inherit-only permission changed access to the parent: %v", err)
	}
	child, err := dir.MakeSubdir("child")
	if err != nil {
		t.Fatal(err)
	}
	closeOnCleanup(t, child)
	wantReason(t, child.CheckOwner(0o022), ReasonNotPrivate)
}

func setTestInheritedAccess(t *testing.T, root, flags, access string) {
	t.Helper()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	sddl := "D:P(A;OICI;FA;;;" + user.User.Sid.String() + ")(A;" + flags + ";" + access + ";;;WD)"
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		t.Fatal(err)
	}
	acl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	if err := windows.SetNamedSecurityInfo(root, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil); err != nil {
		t.Fatal(err)
	}
}

func checkWindowsFile(t *testing.T, dir *Dir, name string, private bool) error {
	t.Helper()
	file, err := dir.Open(name)
	if err != nil {
		t.Fatal(err)
	}
	err = CheckFileOwner(file, private)
	if closeErr := file.Close(); closeErr != nil {
		t.Fatal(closeErr)
	}
	return err
}

func TestMetadataNeedsNoAccessToTheContent(t *testing.T) {
	root, d := newTree(t)
	writeFile(t, root, "key", "secret")
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		t.Fatal(err)
	}
	// The owner keeps the rights of a metadata change, but not the right to
	// read the content.
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: windows.FILE_READ_ATTRIBUTES | windows.FILE_WRITE_ATTRIBUTES | windows.READ_CONTROL | windows.WRITE_DAC | windows.SYNCHRONIZE,
		AccessMode:        windows.SET_ACCESS,
		Inheritance:       windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(user.User.Sid),
		},
	}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	err = windows.SetNamedSecurityInfo(filepath.Join(root, "key"), windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
	if err != nil {
		t.Fatal(err)
	}
	requireNoReadAccess(t, filepath.Join(root, "key"))
	if err := d.Chmod("key", 0o444); err != nil {
		t.Fatalf("Chmod() without access to the content = %v, want nil", err)
	}
	if err := d.RestrictToOwner("key"); err != nil {
		t.Fatalf("RestrictToOwner() without access to the content = %v, want nil", err)
	}
	if got, err := d.ReadFile("key"); err != nil || string(got) != "secret" {
		t.Errorf("ReadFile() = %q, %v, want the owner to read the key after RestrictToOwner", got, err)
	}
}

// requireNoReadAccess stops the test when a plain open can read the file. It
// opens without backup semantics: [os.Open] and [os.Root] use them, and an
// administrator with the backup privilege passes the access list with them.
func requireNoReadAccess(t *testing.T, path string) {
	t.Helper()
	name, err := windows.UTF16PtrFromString(path)
	if err != nil {
		t.Fatal(err)
	}
	handle, err := windows.CreateFile(name, windows.GENERIC_READ, windows.FILE_SHARE_READ, nil, windows.OPEN_EXISTING, windows.FILE_ATTRIBUTE_NORMAL, 0)
	if err == nil {
		t.Fatalf("a plain open can read the file: %v", windows.CloseHandle(handle))
	}
	if !errors.Is(err, windows.ERROR_ACCESS_DENIED) {
		t.Fatalf("a plain open of the file = %v, want ERROR_ACCESS_DENIED", err)
	}
}

func TestModesSetTheReadOnlyAttribute(t *testing.T) {
	root, d := newTree(t)
	writeFile(t, root, "f", "x")
	tests := []struct {
		perm fs.FileMode
		want fs.FileMode
	}{{0o444, 0o444}, {0o644, 0o666}, {0o400, 0o444}, {0o600, 0o666}}
	for _, tt := range tests {
		if err := d.Chmod("f", tt.perm); err != nil {
			t.Fatal(err)
		}
		info, err := os.Stat(filepath.Join(root, "f"))
		if err != nil {
			t.Fatal(err)
		}
		if got := info.Mode().Perm(); got != tt.want {
			t.Errorf("Chmod(%v) gave the mode %v, want %v", tt.perm, got, tt.want)
		}
	}
	if err := d.Replace("g", []byte("x"), 0o444); err != nil {
		t.Fatal(err)
	}
	info, err := os.Stat(filepath.Join(root, "g"))
	if err != nil {
		t.Fatal(err)
	}
	if got := info.Mode().Perm(); got != 0o444 {
		t.Errorf("Replace(0444) gave the mode %v, want the read-only attribute", got)
	}
}

func TestRefusesAJunction(t *testing.T) {
	root, d := newTree(t)
	writeFile(t, root, "real/f", "data")
	junction, target := filepath.Join(root, "junction"), filepath.Join(root, "real")
	out, err := exec.CommandContext(context.Background(), "cmd", "/c", "mklink", "/J", junction, target).CombinedOutput() //nolint:gosec // G204: fixed program; the arguments are paths in the temporary directory of the test.
	if err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
	_, err = d.ReadFile("junction/f")
	wantReason(t, err, ReasonSymlink)
	_, err = d.Subdir("junction")
	wantReason(t, err, ReasonSymlink)
	_, err = d.OpenLockFile("junction/f")
	wantReason(t, err, ReasonSymlink)
	wantReason(t, d.RemoveAll("junction"), ReasonSymlink)
	if got := readFile(t, root, "real/f"); got != "data" {
		t.Errorf("the junction target holds %q, want data", got)
	}
}

func TestOwnerAccessRefusesPublicFileOrDirectoryWithOtherWriters(t *testing.T) {
	root, dir := newTree(t)
	writeFile(t, root, "known_hosts", "test pins")
	pin := filepath.Join(root, "known_hosts")
	setWindowsWriteGrant(t, pin)
	file, err := dir.OpenOwned("known_hosts", false)
	if file != nil {
		closeOnCleanup(t, file)
		t.Fatal("accepted a pin file writable by another account")
	}
	wantReason(t, err, ReasonNotPrivate)
	setWindowsWriteGrant(t, root)
	wantReason(t, dir.CheckWriteOwner(), ReasonNotPrivate)
}

func setWindowsWriteGrant(t *testing.T, path string) {
	t.Helper()
	sd, err := windows.SecurityDescriptorFromString("D:(A;;FA;;;OW)(A;;FA;;;BA)(A;;FA;;;SY)(A;;FW;;;WD)")
	if err != nil {
		t.Fatal(err)
	}
	dacl, _, err := sd.DACL()
	if err != nil {
		t.Fatal(err)
	}
	err = windows.SetNamedSecurityInfo(path, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, dacl, nil)
	if err != nil {
		t.Fatal(err)
	}
}
