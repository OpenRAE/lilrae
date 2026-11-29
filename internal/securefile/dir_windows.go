//go:build windows

package securefile

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows"
)

// dirHandle is an open directory.
type dirHandle struct{ root *os.Root }

func (h dirHandle) setPrivateMode() error { return nil }

const (
	// FILE_DELETE_CHILD grants deletion through the parent directory.
	fileDeleteChild  = 0x0040
	untrustedChanges = windows.FILE_WRITE_DATA | windows.FILE_APPEND_DATA |
		windows.FILE_WRITE_EA | windows.FILE_WRITE_ATTRIBUTES | fileDeleteChild |
		windows.DELETE | windows.WRITE_DAC | windows.WRITE_OWNER | windows.GENERIC_WRITE | windows.GENERIC_ALL
)

func (h dirHandle) checkOwner(forbidden fs.FileMode) error {
	file, err := h.root.Open(".")
	if err != nil {
		return failure("check ownership", ".", err)
	}
	var denied windows.ACCESS_MASK
	if forbidden&groupOrOtherWrite != 0 {
		denied = untrustedChanges
	}
	return errors.Join(checkWindowsOwner(file, denied), file.Close())
}

func checkFileOwner(file *os.File, private bool) error {
	denied := windows.ACCESS_MASK(untrustedChanges)
	if private {
		denied = ^windows.ACCESS_MASK(0)
	}
	return checkWindowsOwner(file, denied)
}

func checkWindowsOwner(file *os.File, denied windows.ACCESS_MASK) error {
	op, name := "check ownership", file.Name()
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return failure(op, name, err)
	}
	access := windows.SECURITY_INFORMATION(windows.OWNER_SECURITY_INFORMATION)
	if denied != 0 {
		access |= windows.DACL_SECURITY_INFORMATION
	}
	sd, err := windows.GetSecurityInfo(windows.Handle(file.Fd()), windows.SE_FILE_OBJECT, access)
	if err != nil {
		return failure(op, name, err)
	}
	owner, _, err := sd.Owner()
	if err != nil {
		return failure(op, name, err)
	}
	if !trustedSID(owner, user.User.Sid) {
		return &Error{Op: op, Path: name, Reason: ReasonWrongOwner}
	}
	if denied != 0 && !trustedACL(sd, user.User.Sid, denied) {
		return &Error{Op: op, Path: name, Reason: ReasonNotPrivate}
	}
	return nil
}

func trustedACL(sd *windows.SECURITY_DESCRIPTOR, user *windows.SID, denied windows.ACCESS_MASK) bool {
	acl, _, err := sd.DACL()
	if err != nil || acl == nil {
		return false
	}
	for index := range uint32(acl.AceCount) {
		var entry *windows.ACCESS_ALLOWED_ACE
		if err := windows.GetAce(acl, index, &entry); err != nil {
			return false
		}
		if entry.Header.AceFlags&windows.INHERIT_ONLY_ACE != 0 {
			continue
		}
		switch entry.Header.AceType {
		case windows.ACCESS_DENIED_ACE_TYPE:
			continue
		case windows.ACCESS_ALLOWED_ACE_TYPE:
			sid := (*windows.SID)(unsafe.Pointer(&entry.SidStart)) //nolint:gosec // G103: Win32 stores the entry SID at SidStart.
			if entry.Mask&denied != 0 && !trustedSID(sid, user) {
				return false
			}
		default:
			return false
		}
	}
	return true
}

func openDirHandle(path string) (dirHandle, error) {
	root, err := os.OpenRoot(path)
	if err != nil {
		return dirHandle{}, &Error{Op: "open dir", Path: path, Reason: ReasonBaseDirUnavailable, Err: err}
	}
	return dirHandle{root: root}, nil
}

func (h dirHandle) close() error {
	return failure("close dir", ".", h.root.Close())
}

// walk opens the directories dirs below h one at a time, and refuses each
// link. It returns a new root of the last one, or of h when dirs is empty.
// The caller closes it.
func (h dirHandle) walk(op, path string, dirs []string, rule dirRule) (dirHandle, error) {
	root, err := h.root.OpenRoot(".")
	if err != nil {
		return dirHandle{}, failure(op, path, err)
	}
	cur := dirHandle{root: root}
	for _, name := range dirs {
		next, err := openDir(op, path, cur.root, name, rule)
		err = errors.Join(err, cur.close())
		if err != nil {
			return dirHandle{}, err
		}
		cur = next
	}
	return cur, nil
}

// walkParent walks to the parent of the last component of parts and returns
// it with the name of the last component.
func (h dirHandle) walkParent(op, path string, parts []string, rule dirRule) (dirHandle, string, error) {
	parent, err := h.walk(op, path, parts[:len(parts)-1], rule)
	return parent, parts[len(parts)-1], err
}

// openDir opens the directory name under parent, and refuses it when the
// entry is a link or is not the directory that the open reached. Modes do
// not apply on Windows, so each rule from ruleCreate on only creates a
// missing directory.
func openDir(op, path string, parent *os.Root, name string, rule dirRule) (result dirHandle, err error) {
	if rule >= ruleCreate {
		if mkdirErr := parent.Mkdir(name, privateDirMode); mkdirErr != nil && !errors.Is(mkdirErr, fs.ErrExist) {
			return dirHandle{}, componentError(op, path, parent, name, mkdirErr)
		}
	}
	// Hold a no-follow handle until the new Root has been tied to that object.
	// A following open followed only by Lstat can accept a link-to-target swap.
	entry, err := openEntry(op, path, parent, name, 0, windows.FILE_OPEN)
	if err != nil {
		return dirHandle{}, err
	}
	defer func() {
		closeErr := failure(op, path, entry.Close())
		if closeErr != nil && result.root != nil {
			closeErr = errors.Join(closeErr, result.close())
			result = dirHandle{}
		}
		err = errors.Join(err, closeErr)
	}()
	verified, err := entry.Stat()
	if err != nil {
		return dirHandle{}, failure(op, path, err)
	}
	if !verified.IsDir() {
		return dirHandle{}, &Error{Op: op, Path: path, Reason: ReasonNotFound, Err: syscall.ENOTDIR}
	}
	sub, err := parent.OpenRoot(name)
	if err != nil {
		return dirHandle{}, componentError(op, path, parent, name, err)
	}
	d := dirHandle{root: sub}
	opened, err := sub.Stat(".")
	if err == nil && !os.SameFile(verified, opened) {
		err = &Error{Op: op, Path: path, Reason: ReasonSymlink}
	}
	if err == nil {
		err = sameEntry(op, path, parent, name, opened)
	}
	if err != nil {
		return dirHandle{}, errors.Join(failure(op, path, err), d.close())
	}
	return d, nil
}

// sameEntry refuses the entry name under parent when it is a link or another
// reparse point, or when it is not the file that the open reached.
func sameEntry(op, path string, parent *os.Root, name string, opened fs.FileInfo) error {
	entry, err := parent.Lstat(name)
	if err != nil {
		return componentError(op, path, parent, name, err)
	}
	if isLink(entry) || !os.SameFile(entry, opened) {
		return &Error{Op: op, Path: path, Reason: ReasonSymlink}
	}
	return nil
}

// isLink reports whether an entry is a link or another reparse point, for
// example a junction.
func isLink(entry fs.FileInfo) bool {
	attrs, ok := entry.Sys().(*syscall.Win32FileAttributeData)
	return entry.Mode()&(fs.ModeSymlink|fs.ModeIrregular) != 0 ||
		(ok && attrs.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0)
}

// componentError reports why name could not be opened under parent.
func componentError(op, path string, parent *os.Root, name string, err error) error {
	entry, lerr := parent.Lstat(name)
	return &Error{Op: op, Path: path, Reason: openReason(err, lerr == nil && isLink(entry)), Err: err}
}

func (h dirHandle) openFile(op, path string, parts []string) (file *os.File, err error) {
	parent, leaf, err := h.walkParent(op, path, parts, ruleSearch)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, parent.close()) }()
	file, err = openForMetadata(op, path, parent.root, leaf, windows.FILE_GENERIC_READ)
	if err != nil {
		return nil, err
	}
	if err = checkOpened(op, path, parent.root, leaf, file); err != nil {
		return nil, errors.Join(err, failure(op, path, file.Close()))
	}
	return file, nil
}

// checkOpened refuses an opened leaf that is not a regular file, or whose
// entry is a link or another file.
func checkOpened(op, path string, parent *os.Root, leaf string, file *os.File) error {
	opened, err := file.Stat()
	if err != nil {
		return failure(op, path, err)
	}
	if err := sameEntry(op, path, parent, leaf, opened); err != nil {
		return err
	}
	if !opened.Mode().IsRegular() {
		return &Error{Op: op, Path: path, Reason: ReasonNotRegularFile}
	}
	return nil
}

func (h dirHandle) openLockFile(op, path string, parts []string) (file *os.File, err error) {
	parent, leaf, err := h.walkParent(op, path, parts, ruleCreate)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, parent.close()) }()
	// FILE_OPEN_IF creates a missing entry without truncating an existing one.
	// The native opener rejects reparse points through the opened handle.
	file, err = openEntry(op, path, parent.root, leaf, windows.FILE_GENERIC_READ|windows.FILE_GENERIC_WRITE, windows.FILE_OPEN_IF)
	if err != nil {
		return nil, err
	}
	if err := checkOpened(op, path, parent.root, leaf, file); err != nil {
		return nil, errors.Join(err, failure(op, path, file.Close()))
	}
	return file, nil
}

func (h dirHandle) readDirNames(op, path string, parts []string) (names []string, err error) {
	d, err := h.walk(op, path, parts, ruleOpen)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, d.close()) }()
	dir, err := d.root.Open(".")
	if err != nil {
		return nil, failure(op, path, err)
	}
	defer func() { err = errors.Join(err, failure(op, path, dir.Close())) }()
	names, err = dir.Readdirnames(-1)
	return names, failure(op, path, err)
}

func (h dirHandle) subdir(op, path string, parts []string, rule dirRule) (dirHandle, error) {
	return h.walk(op, path, parts, rule)
}

func (h dirHandle) createOnce(op, path string, parts []string, data []byte) (err error) {
	parent, leaf, err := h.walkParent(op, path, parts, ruleCreate)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, parent.close()) }()
	name, err := writeTemp(op, path, parent.root, leaf, data, privateFileMode, false)
	if err != nil {
		return err
	}
	// A hard link publishes the complete file and fails when the name exists.
	published := parent.root.Link(name, leaf)
	return failure(op, path, errors.Join(published, parent.root.Remove(name)))
}

// replace walks with rule. rulePrivate protects the replacement's ACL.
func (h dirHandle) replace(op, path string, parts []string, data []byte, perm fs.FileMode, rule dirRule) error {
	parent, leaf, err := h.walkParent(op, path, parts, rule)
	if err != nil {
		return err
	}
	err = replaceIn(op, path, parent.root, leaf, data, perm, rule == rulePrivate)
	return errors.Join(err, parent.close())
}

// replaceIn replaces leaf under parent.
func replaceIn(op, path string, parent *os.Root, leaf string, data []byte, perm fs.FileMode, protected bool) error {
	if err := checkLeaf(op, path, parent, leaf); err != nil {
		return err
	}
	return publish(op, path, parent, leaf, data, perm, protected)
}

// publish writes a temporary file beside leaf and renames it onto leaf.
func publish(op, path string, parent *os.Root, leaf string, data []byte, perm fs.FileMode, protected bool) error {
	name, err := writeTemp(op, path, parent, leaf, data, perm, protected)
	if err != nil {
		return err
	}
	if err := parent.Rename(name, leaf); err != nil {
		return failure(op, path, errors.Join(err, parent.Remove(name)))
	}
	return nil
}

// checkLeaf refuses an existing leaf that is a link or not a regular file.
func checkLeaf(op, path string, parent *os.Root, leaf string) error {
	entry, err := parent.Lstat(leaf)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return &Error{Op: op, Path: path, Reason: ReasonOpenFailed, Err: err}
	}
	return regularInfo(op, path, entry)
}

// writeTemp writes data to a new temporary file beside leaf, gives it the
// mode perm, syncs it, and returns its name. It removes the file after a
// failure.
func writeTemp(op, path string, parent *os.Root, leaf string, data []byte, perm fs.FileMode, protected bool) (string, error) {
	name := tempName(leaf)
	file, err := openTemporary(op, path, parent, name, perm, protected)
	if err != nil {
		return "", &Error{Op: op, Path: path, Reason: ReasonOpenFailed, Err: err}
	}
	if err := errors.Join(fill(op, path, file, data, perm), failure(op, path, file.Close())); err != nil {
		return "", errors.Join(err, failure(op, path, parent.Remove(name)))
	}
	return name, nil
}

func openTemporary(op, path string, parent *os.Root, name string, perm fs.FileMode, protected bool) (*os.File, error) {
	if !protected {
		file, err := parent.OpenFile(name, os.O_RDWR|os.O_CREATE|os.O_EXCL, privateFileMode)
		return file, failure(op, path, err)
	}
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, failure(op, path, err)
	}
	sid := user.User.Sid.String()
	sddl := "O:" + sid + "D:P(A;;FA;;;" + sid + ")"
	if perm&0o044 != 0 {
		sddl += "(A;;FR;;;WD)"
	}
	sd, err := windows.SecurityDescriptorFromString(sddl)
	if err != nil {
		return nil, failure(op, path, err)
	}
	return openEntryWithSecurity(op, path, parent, name, windows.FILE_GENERIC_READ|windows.FILE_GENERIC_WRITE, windows.FILE_CREATE, sd)
}

// setMode sets the read-only attribute of an open file from perm, as
// [os.Chmod] does on Windows.
func setMode(op, path string, file *os.File, perm fs.FileMode) error {
	return failure(op, path, file.Chmod(perm))
}

func (h dirHandle) chmod(op, path string, parts []string, perm fs.FileMode) error {
	return h.withMetadata(op, path, parts, windows.FILE_WRITE_ATTRIBUTES, func(file *os.File) error {
		return setMode(op, path, file, perm)
	})
}

func (h dirHandle) restrictToOwner(op, path string, parts []string) error {
	return h.withMetadata(op, path, parts, windows.READ_CONTROL|windows.WRITE_DAC, func(file *os.File) error {
		handle := windows.Handle(file.Fd())
		if err := checkOwnedFile(handle); err != nil {
			return &Error{Op: op, Path: path, Reason: ReasonNotPrivate, Err: err}
		}
		return failure(op, path, setOwnerOnlyACL(handle))
	})
}

// withMetadata opens the regular file of parts with access and with no
// access to its content, and calls fn with the open file.
func (h dirHandle) withMetadata(op, path string, parts []string, access uint32, fn func(*os.File) error) (err error) {
	parent, leaf, err := h.walkParent(op, path, parts, ruleSearch)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, parent.close()) }()
	file, err := openForMetadata(op, path, parent.root, leaf, access)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, failure(op, path, file.Close())) }()
	return fn(file)
}

// openForMetadata opens the entry leaf under parent with access, relative to
// the handle of the verified parent, so that no path is resolved again. It
// follows no reparse point, and it refuses a link and a file that is not
// regular.
func openForMetadata(op, path string, parent *os.Root, leaf string, access uint32) (file *os.File, err error) {
	file, err = openEntry(op, path, parent, leaf, access, windows.FILE_OPEN)
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err == nil {
		err = regularInfo(op, path, info)
	}
	if err != nil {
		return nil, errors.Join(failure(op, path, err), failure(op, path, file.Close()))
	}
	return file, nil
}

// openEntry opens or creates one entry relative to its retained parent,
// according to disposition, without reparse processing. It rejects every
// reparse point through the opened handle.
func openEntry(op, path string, parent *os.Root, leaf string, access, disposition uint32) (file *os.File, err error) {
	return openEntryWithSecurity(op, path, parent, leaf, access, disposition, nil)
}

func openEntryWithSecurity(op, path string, parent *os.Root, leaf string, access, disposition uint32, sd *windows.SECURITY_DESCRIPTOR) (file *os.File, err error) {
	dir, err := parent.Open(".")
	if err != nil {
		return nil, failure(op, path, err)
	}
	defer func() { err = errors.Join(err, failure(op, path, dir.Close())) }()
	file, err = openRelative(windows.Handle(dir.Fd()), leaf, access, disposition, sd)
	if err != nil {
		return nil, componentError(op, path, parent, leaf, err)
	}
	info, err := file.Stat()
	if err == nil && isLink(info) {
		err = &Error{Op: op, Path: path, Reason: ReasonSymlink}
	}
	if err != nil {
		return nil, errors.Join(failure(op, path, err), failure(op, path, file.Close()))
	}
	return file, nil
}

func openRelative(dir windows.Handle, leaf string, access, disposition uint32, security *windows.SECURITY_DESCRIPTOR) (*os.File, error) {
	name, err := windows.NewNTUnicodeString(leaf)
	if err != nil {
		return nil, fmt.Errorf("encode native file name: %w", err)
	}
	attrs := windows.OBJECT_ATTRIBUTES{
		RootDirectory:      dir,
		ObjectName:         name,
		Attributes:         windows.OBJ_CASE_INSENSITIVE,
		SecurityDescriptor: security,
	}
	attrs.Length = uint32(unsafe.Sizeof(attrs))
	var handle windows.Handle
	var status windows.IO_STATUS_BLOCK
	err = windows.NtCreateFile(&handle, access|windows.FILE_READ_ATTRIBUTES|windows.SYNCHRONIZE, &attrs, &status, nil, 0,
		windows.FILE_SHARE_READ|windows.FILE_SHARE_WRITE|windows.FILE_SHARE_DELETE, disposition,
		windows.FILE_OPEN_REPARSE_POINT|windows.FILE_SYNCHRONOUS_IO_NONALERT, 0, 0)
	if err != nil {
		return nil, ntError(err)
	}
	return os.NewFile(uintptr(handle), leaf), nil
}

// ntError returns the Win32 error of an NTSTATUS, which the os package and
// [fs.ErrNotExist] match.
func ntError(err error) error {
	if status, ok := errors.AsType[windows.NTStatus](err); ok {
		return fmt.Errorf("NtCreateFile: %w", status.Errno())
	}
	return err
}

// regularInfo refuses an entry that is a link or another reparse point, or
// that is not a regular file.
func regularInfo(op, path string, info fs.FileInfo) error {
	if isLink(info) {
		return &Error{Op: op, Path: path, Reason: ReasonSymlink}
	}
	if !info.Mode().IsRegular() {
		return &Error{Op: op, Path: path, Reason: ReasonNotRegularFile}
	}
	return nil
}

// setOwnerOnlyACL gives a file a protected access list that lets only the
// current user read it, as `icacls <file> /inheritance:r /grant:r <user>:R`
// does in core/ssh.py.
func setOwnerOnlyACL(handle windows.Handle) error {
	acl, err := currentUserACL(windows.FILE_GENERIC_READ)
	if err != nil {
		return err
	}
	err = windows.SetSecurityInfo(handle, windows.SE_FILE_OBJECT,
		windows.DACL_SECURITY_INFORMATION|windows.PROTECTED_DACL_SECURITY_INFORMATION, nil, nil, acl, nil)
	if err != nil {
		return fmt.Errorf("set owner-only DACL: %w", err)
	}
	return nil
}

func currentUserACL(access windows.ACCESS_MASK) (*windows.ACL, error) {
	user, err := windows.GetCurrentProcessToken().GetTokenUser()
	if err != nil {
		return nil, fmt.Errorf("GetTokenUser: %w", err)
	}
	acl, err := windows.ACLFromEntries([]windows.EXPLICIT_ACCESS{{
		AccessPermissions: access,
		AccessMode:        windows.SET_ACCESS,
		Inheritance:       windows.NO_INHERITANCE,
		Trustee: windows.TRUSTEE{
			TrusteeForm:  windows.TRUSTEE_IS_SID,
			TrusteeType:  windows.TRUSTEE_IS_USER,
			TrusteeValue: windows.TrusteeValueFromSID(user.User.Sid),
		},
	}}, nil)
	if err != nil {
		return nil, fmt.Errorf("build current user DACL: %w", err)
	}
	return acl, nil
}

func (h dirHandle) remove(op, path string, parts []string) (err error) {
	parent, leaf, err := h.walkParent(op, path, parts, ruleOpen)
	if IsReason(err, ReasonNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, parent.close()) }()
	if err := checkLeaf(op, path, parent.root, leaf); err != nil {
		return err
	}
	return absentIsDone(op, path, parent.root.Remove(leaf))
}

func (h dirHandle) removeAll(op, path string, parts []string) (err error) {
	parent, leaf, err := h.walkParent(op, path, parts, ruleOpen)
	if IsReason(err, ReasonNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, parent.close()) }()
	entry, err := parent.root.Lstat(leaf)
	if err != nil {
		return absentIsDone(op, path, err)
	}
	if isLink(entry) {
		return &Error{Op: op, Path: path, Reason: ReasonSymlink}
	}
	// [os.Root.RemoveAll] removes a link inside the tree and never follows it.
	return failure(op, path, parent.root.RemoveAll(leaf))
}
