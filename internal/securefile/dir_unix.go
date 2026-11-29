//go:build linux || darwin

package securefile

import (
	"errors"
	"io/fs"
	"os"

	"golang.org/x/sys/unix"
)

// dirHandle is an open directory. Its [*os.File] keeps the descriptor valid
// while a walk duplicates it, and it refuses each use after a close, so that
// no operation reaches a descriptor number that a later open reuses.
type dirHandle struct{ f *os.File }

func (h dirHandle) setPrivateMode() error {
	return setMode("set private directory mode", ".", h.f, privateDirMode)
}

func (h dirHandle) checkOwner(forbidden fs.FileMode) error {
	return checkOwner(h.f, forbidden)
}

func checkFileOwner(file *os.File, private bool) error {
	forbidden := fs.FileMode(groupOrOtherWrite)
	if private {
		forbidden = groupOrOtherAccess
	}
	return checkOwner(file, forbidden)
}

func checkOwner(file *os.File, forbidden fs.FileMode) error {
	const op = "check ownership"
	conn, err := file.SyscallConn()
	if err != nil {
		return failure(op, file.Name(), err)
	}
	var st unix.Stat_t
	var statErr error
	var aclGrant bool
	var aclErr error
	controlErr := conn.Control(func(fd uintptr) {
		statErr = fstat(int(fd), &st)
		if statErr == nil && forbidden != 0 && int(st.Uid) == os.Geteuid() {
			aclGrant, aclErr = hasACLGrant(int(fd))
		}
	})
	if err := errors.Join(controlErr, statErr); err != nil {
		return failure(op, file.Name(), err)
	}
	if int(st.Uid) != os.Geteuid() {
		return &Error{Op: op, Path: file.Name(), Reason: ReasonWrongOwner}
	}
	if aclErr != nil {
		return failure(op, file.Name(), aclErr)
	}
	if statPerm(&st)&forbidden != 0 || aclGrant {
		return &Error{Op: op, Path: file.Name(), Reason: ReasonNotPrivate}
	}
	return nil
}

func openDirHandle(path string) (dirHandle, error) {
	fd, err := ignoringEINTR2(func() (int, error) {
		return unix.Open(path, unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
	})
	if err != nil {
		return dirHandle{}, &Error{Op: "open dir", Path: path, Reason: ReasonBaseDirUnavailable, Err: err}
	}
	return dirHandle{f: os.NewFile(uintptr(fd), path)}, nil
}

func (h dirHandle) close() error {
	return failure("close dir", ".", h.f.Close())
}

// dup returns a new descriptor of the directory. The caller closes it.
func (h dirHandle) dup(op, path string) (int, error) {
	raw, err := h.f.SyscallConn()
	if err != nil {
		return 0, failure(op, path, err)
	}
	var fd int
	var dupErr error
	err = raw.Control(func(sysfd uintptr) {
		fd, dupErr = unix.FcntlInt(sysfd, unix.F_DUPFD_CLOEXEC, 0)
	})
	return fd, failure(op, path, errors.Join(err, dupErr))
}

// walk opens the directories dirs below h one at a time, without following a
// link, and returns a descriptor of the last one, or a new descriptor of h
// when dirs is empty. The caller closes it. After an error, the descriptor
// is 0 and the caller must not use it.
func (h dirHandle) walk(op, path string, dirs []string, rule dirRule) (int, error) {
	fd, err := h.dup(op, path)
	if err != nil {
		return 0, err
	}
	for _, name := range dirs {
		next, err := openDir(op, path, fd, name, rule)
		if err != nil {
			return 0, errors.Join(err, closeFd(op, path, fd))
		}
		if err := closeFd(op, path, fd); err != nil {
			return 0, errors.Join(err, closeFd(op, path, next))
		}
		fd = next
	}
	return fd, nil
}

// walkParent walks to the parent of the last component of parts and returns
// it with the name of the last component.
func (h dirHandle) walkParent(op, path string, parts []string, rule dirRule) (parent int, leaf string, err error) {
	parent, err = h.walk(op, path, parts[:len(parts)-1], rule)
	return parent, parts[len(parts)-1], err
}

// closeFd closes a descriptor that a walk opened.
func closeFd(op, path string, fd int) error {
	return failure(op, path, unix.Close(fd))
}

// openDir opens the directory name under parent without following a link,
// with the rule of the walk.
func openDir(op, path string, parent int, name string, rule dirRule) (int, error) {
	flags := unix.O_RDONLY | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	if rule == ruleSearch {
		flags = searchFlag | unix.O_DIRECTORY | unix.O_NOFOLLOW | unix.O_CLOEXEC
	}
	fd, err := openat(parent, name, flags, 0)
	if errors.Is(err, unix.ENOENT) && rule >= ruleCreate {
		err = mkdirat(parent, name, privateDirMode)
		if err == nil || errors.Is(err, unix.EEXIST) {
			fd, err = openat(parent, name, flags, 0)
		}
	}
	if err != nil {
		return 0, componentError(op, path, parent, name, err)
	}
	if rule >= ruleRestrict {
		if err := restrictDir(op, path, fd, groupOrOtherWrite, rule.requiresOwner()); err != nil {
			return 0, errors.Join(err, closeFd(op, path, fd))
		}
	}
	return fd, nil
}

// requiresOwner reports whether the rule demands that the caller owns each
// directory, also when no mode bit needs clearing.
func (r dirRule) requiresOwner() bool {
	return r == rulePrivate
}

// componentError reports why name could not be opened under parent.
func componentError(op, path string, parent int, name string, err error) error {
	var st unix.Stat_t
	isLink := lstatat(parent, name, &st) == nil && st.Mode&unix.S_IFMT == unix.S_IFLNK
	return &Error{Op: op, Path: path, Reason: openReason(err, isLink), Err: err}
}

// restrictDir clears the forbidden mode bits of an open directory, or
// refuses it.
func restrictDir(op, path string, fd int, forbidden uint32, owned bool) error {
	var st unix.Stat_t
	if err := fstat(fd, &st); err != nil {
		return &Error{Op: op, Path: path, Reason: ReasonOpenFailed, Err: err}
	}
	mode := statMode(&st) & 0o7777
	want, ok := restrictedMode(mode, st.Uid, os.Geteuid(), forbidden, owned)
	if !ok {
		return &Error{Op: op, Path: path, Reason: ReasonNotPrivate}
	}
	if want == mode {
		return nil
	}
	if err := fchmod(fd, want); err != nil {
		return &Error{Op: op, Path: path, Reason: ReasonNotPrivate, Err: err}
	}
	if err := fstat(fd, &st); err != nil {
		return &Error{Op: op, Path: path, Reason: ReasonOpenFailed, Err: err}
	}
	if statMode(&st)&forbidden != 0 {
		return &Error{Op: op, Path: path, Reason: ReasonNotPrivate}
	}
	return nil
}

// restrictedMode returns mode without the forbidden bits, and false when the
// rule refuses the directory: clearing bits needs ownership, and owned
// demands ownership also when no bit needs clearing.
func restrictedMode(mode, owner uint32, euid int, forbidden uint32, owned bool) (uint32, bool) {
	if (owned || mode&forbidden != 0) && int(owner) != euid {
		return 0, false
	}
	return mode &^ forbidden, true
}

func (h dirHandle) openFile(op, path string, parts []string) (file *os.File, err error) {
	parent, leaf, err := h.walkParent(op, path, parts, ruleSearch)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, closeFd(op, path, parent)) }()
	// O_NONBLOCK keeps a FIFO from blocking the open.
	fd, err := openat(parent, leaf, unix.O_RDONLY|unix.O_NOFOLLOW|unix.O_NONBLOCK|unix.O_CLOEXEC, 0)
	if err != nil {
		return nil, componentError(op, path, parent, leaf, err)
	}
	if err := checkRegular(op, path, fd); err != nil {
		return nil, errors.Join(err, closeFd(op, path, fd))
	}
	return os.NewFile(uintptr(fd), path), nil
}

// checkRegular refuses an open file that is not a regular file, and it
// clears the O_NONBLOCK flag of the open.
func checkRegular(op, path string, fd int) error {
	var st unix.Stat_t
	if err := fstat(fd, &st); err != nil {
		return &Error{Op: op, Path: path, Reason: ReasonOpenFailed, Err: err}
	}
	if st.Mode&unix.S_IFMT != unix.S_IFREG {
		return &Error{Op: op, Path: path, Reason: ReasonNotRegularFile}
	}
	return failure(op, path, unix.SetNonblock(fd, false))
}

func (h dirHandle) openLockFile(op, path string, parts []string) (file *os.File, err error) {
	parent, leaf, err := h.walkParent(op, path, parts, ruleCreate)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, closeFd(op, path, parent)) }()
	// O_NOFOLLOW also keeps O_CREAT from creating the target of a link, and
	// O_NONBLOCK keeps a FIFO from blocking the open.
	const flags = unix.O_RDWR | unix.O_NOFOLLOW | unix.O_NONBLOCK | unix.O_CLOEXEC
	fd, err := openat(parent, leaf, flags|unix.O_CREAT|unix.O_EXCL, uint32(privateFileMode))
	if errors.Is(err, unix.EEXIST) {
		fd, err = openat(parent, leaf, flags, 0)
	}
	if err != nil {
		return nil, componentError(op, path, parent, leaf, err)
	}
	if err := checkRegular(op, path, fd); err != nil {
		return nil, errors.Join(err, closeFd(op, path, fd))
	}
	file = os.NewFile(uintptr(fd), path)
	if err := setMode(op, path, file, privateFileMode); err != nil {
		return nil, errors.Join(err, failure(op, path, file.Close()))
	}
	return file, nil
}

func (h dirHandle) readDirNames(op, path string, parts []string) (names []string, err error) {
	parent, leaf, err := h.walkParent(op, path, parts, ruleSearch)
	if err != nil {
		return nil, err
	}
	defer func() { err = errors.Join(err, closeFd(op, path, parent)) }()
	d, err := openDir(op, path, parent, leaf, ruleOpen)
	if err != nil {
		return nil, err
	}
	dir := os.NewFile(uintptr(d), path)
	defer func() { err = errors.Join(err, failure(op, path, dir.Close())) }()
	names, err = dir.Readdirnames(-1)
	return names, failure(op, path, err)
}

func (h dirHandle) subdir(op, path string, parts []string, rule dirRule) (dirHandle, error) {
	fd, err := h.walk(op, path, parts, rule)
	if err != nil {
		return dirHandle{}, err
	}
	if rule == rulePrivate {
		if err := restrictDir(op, path, fd, groupOrOtherAccess, true); err != nil {
			return dirHandle{}, errors.Join(err, closeFd(op, path, fd))
		}
	}
	return dirHandle{f: os.NewFile(uintptr(fd), path)}, nil
}

func (h dirHandle) createOnce(op, path string, parts []string, data []byte) (err error) {
	return h.createOnceWithAccess(op, path, parts, data, nil)
}

func (h dirHandle) createOnceWithAccess(op, path string, parts []string, data []byte, check func(*os.File) error) (err error) {
	parent, leaf, err := h.walkParent(op, path, parts, ruleCreate)
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeFd(op, path, parent)) }()
	name, err := writeTemp(op, path, parent, leaf, data, privateFileMode, check)
	if err != nil {
		return err
	}
	// linkat publishes the complete file and fails when the name exists.
	published := linkat(parent, name, parent, leaf)
	removed := unlinkat(parent, name, 0)
	return failure(op, path, errors.Join(published, removed, fsync(parent)))
}

func (h dirHandle) createOwnerRead(op, path string, parts []string, data []byte) error {
	return h.createOnceWithAccess(op, path, parts, data, func(file *os.File) error {
		return checkOwnedAccess(file, true)
	})
}

// replace walks with rule. Under ruleRestrict it also applies the private
// rules to the parent of the leaf, unless the parent is the trusted
// directory, which never changes.
func (h dirHandle) replace(op, path string, parts []string, data []byte, perm fs.FileMode, rule dirRule) error {
	parent, leaf, err := h.walkParent(op, path, parts, rule)
	if err != nil {
		return err
	}
	err = replaceIn(op, path, parent, leaf, data, perm, rule == ruleRestrict && len(parts) > 1, rule == rulePrivate)
	return errors.Join(err, closeFd(op, path, parent))
}

// replaceIn replaces leaf under parent. privateParent applies the private
// rules to parent first.
func replaceIn(op, path string, parent int, leaf string, data []byte, perm fs.FileMode, privateParent, protected bool) error {
	if privateParent {
		if err := restrictDir(op, path, parent, groupOrOtherAccess, true); err != nil {
			return err
		}
	}
	if err := checkLeaf(op, path, parent, leaf); err != nil {
		return err
	}
	return publish(op, path, parent, leaf, data, perm, protected, fsync)
}

// publish writes a temporary file beside leaf and renames it onto leaf.
// renameat replaces the entry and never follows it, so a link that appears at
// leaf after the check is replaced.
func publish(op, path string, parent int, leaf string, data []byte, perm fs.FileMode, protected bool, syncDirectory func(int) error) error {
	var check func(*os.File) error
	if protected {
		check = func(file *os.File) error { return checkFileOwner(file, true) }
	}
	name, err := writeTemp(op, path, parent, leaf, data, perm, check)
	if err != nil {
		return err
	}
	if err := renameat(parent, name, parent, leaf); err != nil {
		return failure(op, path, errors.Join(err, unlinkat(parent, name, 0)))
	}
	if err := syncDirectory(parent); err != nil {
		return &Error{Op: op, Path: path, Reason: ReasonDurability, Err: err}
	}
	return nil
}

// checkLeaf refuses an existing leaf that is a link or not a regular file.
func checkLeaf(op, path string, parent int, leaf string) error {
	var st unix.Stat_t
	err := lstatat(parent, leaf, &st)
	if errors.Is(err, unix.ENOENT) {
		return nil
	}
	if err != nil {
		return &Error{Op: op, Path: path, Reason: ReasonOpenFailed, Err: err}
	}
	return regularEntry(op, path, statMode(&st))
}

// regularEntry refuses the status mode of an entry that is a link or not a
// regular file.
func regularEntry(op, path string, mode uint32) error {
	if mode&unix.S_IFMT == unix.S_IFLNK {
		return &Error{Op: op, Path: path, Reason: ReasonSymlink}
	}
	if mode&unix.S_IFMT != unix.S_IFREG {
		return &Error{Op: op, Path: path, Reason: ReasonNotRegularFile}
	}
	return nil
}

// keptPerm reports mode_not_kept when the permission bits mode of a file are
// not perm.
func keptPerm(op, path string, mode, perm fs.FileMode) error {
	if mode != perm {
		return &Error{Op: op, Path: path, Reason: ReasonModeNotKept}
	}
	return nil
}

// statPerm returns the permission bits of a file status.
func statPerm(st *unix.Stat_t) fs.FileMode {
	return fs.FileMode(statMode(st)) & fs.ModePerm
}

// writeTemp writes data to a new temporary file beside leaf, gives it the
// mode perm, syncs it, and returns its name. It removes the file after a
// failure.
func writeTemp(op, path string, parent int, leaf string, data []byte, perm fs.FileMode, check func(*os.File) error) (string, error) {
	name := tempName(leaf)
	fd, err := openat(parent, name, unix.O_WRONLY|unix.O_CREAT|unix.O_EXCL|unix.O_NOFOLLOW|unix.O_CLOEXEC, uint32(privateFileMode))
	if err != nil {
		return "", &Error{Op: op, Path: path, Reason: ReasonOpenFailed, Err: err}
	}
	file := os.NewFile(uintptr(fd), name)
	if check != nil {
		err = check(file)
	}
	if err == nil {
		err = fill(op, path, file, data, perm)
	}
	if writeErr := errors.Join(err, failure(op, path, file.Close())); writeErr != nil {
		return "", errors.Join(writeErr, failure(op, path, unlinkat(parent, name, 0)))
	}
	return name, nil
}

// setMode sets the mode of an open file, reads the mode back, and reports
// each failure, also a mode that the file system did not keep.
func setMode(op, path string, file *os.File, perm fs.FileMode) error {
	chmodErr := file.Chmod(perm)
	info, statErr := file.Stat()
	var mode fs.FileMode
	if info != nil {
		mode = info.Mode().Perm()
	}
	return errors.Join(failure(op, path, errors.Join(chmodErr, statErr)), keptPerm(op, path, mode, perm))
}

func (h dirHandle) chmod(op, path string, parts []string, perm fs.FileMode) error {
	return h.chmodOwned(op, path, parts, perm, false)
}

func (h dirHandle) chmodOwned(op, path string, parts []string, perm fs.FileMode, requireOwner bool) error {
	parent, leaf, err := h.walkParent(op, path, parts, ruleSearch)
	if err != nil {
		return err
	}
	err = chmodLeaf(op, path, parent, leaf, uint32(perm), requireOwner)
	return errors.Join(err, closeFd(op, path, parent))
}

func (h dirHandle) restrictToOwner(op, path string, parts []string) error {
	return h.chmodOwned(op, path, parts, privateFileMode, true)
}

func checkOwnedLeaf(op, path string, st *unix.Stat_t) error {
	if st.Nlink != 1 || int64(st.Uid) != int64(os.Geteuid()) {
		return &Error{Op: op, Path: path, Reason: ReasonNotPrivate}
	}
	return nil
}

func (h dirHandle) remove(op, path string, parts []string) (err error) {
	parent, leaf, err := h.walkParent(op, path, parts, ruleOpen)
	if IsReason(err, ReasonNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeFd(op, path, parent)) }()
	if err := checkLeaf(op, path, parent, leaf); err != nil {
		return err
	}
	if err := absentIsDone(op, path, unlinkat(parent, leaf, 0)); err != nil {
		return err
	}
	return failure(op, path, fsync(parent))
}

func (h dirHandle) removeAll(op, path string, parts []string) (err error) {
	parent, leaf, err := h.walkParent(op, path, parts, ruleOpen)
	if IsReason(err, ReasonNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	defer func() { err = errors.Join(err, closeFd(op, path, parent)) }()
	var st unix.Stat_t
	if err := lstatat(parent, leaf, &st); err != nil {
		return absentIsDone(op, path, err)
	}
	if st.Mode&unix.S_IFMT == unix.S_IFLNK {
		return &Error{Op: op, Path: path, Reason: ReasonSymlink}
	}
	return removeEntry(op, path, parent, leaf, st.Mode&unix.S_IFMT == unix.S_IFDIR)
}

// removeEntry removes the entry name under dir, and a directory with all
// that it holds. It never follows a link.
func removeEntry(op, path string, dir int, name string, isDir bool) error {
	flags := 0
	if isDir {
		if err := removeContent(op, path, dir, name); err != nil {
			return err
		}
		flags = unix.AT_REMOVEDIR
	}
	return absentIsDone(op, path, unlinkat(dir, name, flags))
}

// removeContent removes each entry of the directory name under parent. A
// directory that another process removed first is done.
func removeContent(op, path string, parent int, name string) (err error) {
	d, err := openDir(op, path, parent, name, ruleOpen)
	if IsReason(err, ReasonNotFound) {
		return nil
	}
	if err != nil {
		return err
	}
	dir := os.NewFile(uintptr(d), name)
	defer func() { err = errors.Join(err, failure(op, path, dir.Close())) }()
	entries, err := dir.Readdirnames(-1)
	if err != nil {
		return failure(op, path, err)
	}
	return removeEntries(op, path, d, entries)
}

// removeEntries removes the entries of the directory dir. An entry that
// another process removed first is done, and the removal goes on with the
// next entry.
func removeEntries(op, path string, dir int, entries []string) error {
	for _, entry := range entries {
		var st unix.Stat_t
		err := lstatat(dir, entry, &st)
		if errors.Is(err, unix.ENOENT) {
			continue
		}
		if err != nil {
			return failure(op, path, err)
		}
		if err := removeEntry(op, path, dir, entry, st.Mode&unix.S_IFMT == unix.S_IFDIR); err != nil {
			return err
		}
	}
	return nil
}

// The system calls below call again after EINTR, as the os package does: the
// runtime sends signals that can interrupt a call on a network or FUSE file
// system.

func openat(dir int, name string, flags int, mode uint32) (int, error) {
	return ignoringEINTR2(func() (int, error) { return unix.Openat(dir, name, flags, mode) })
}

func mkdirat(dir int, name string, mode uint32) error {
	return ignoringEINTR(func() error { return unix.Mkdirat(dir, name, mode) })
}

// lstatat reads the status of the entry name under dir and does not follow
// a link.
func lstatat(dir int, name string, st *unix.Stat_t) error {
	return ignoringEINTR(func() error { return unix.Fstatat(dir, name, st, unix.AT_SYMLINK_NOFOLLOW) })
}

func fstat(fd int, st *unix.Stat_t) error {
	return ignoringEINTR(func() error { return unix.Fstat(fd, st) })
}

func fchmod(fd int, mode uint32) error {
	return ignoringEINTR(func() error { return unix.Fchmod(fd, mode) })
}

func fchmodat(dir int, name string, mode uint32, flags int) error {
	return ignoringEINTR(func() error { return unix.Fchmodat(dir, name, mode, flags) })
}

func linkat(oldDir int, oldName string, newDir int, newName string) error {
	return ignoringEINTR(func() error { return unix.Linkat(oldDir, oldName, newDir, newName, 0) })
}

func renameat(oldDir int, oldName string, newDir int, newName string) error {
	return ignoringEINTR(func() error { return unix.Renameat(oldDir, oldName, newDir, newName) })
}

func unlinkat(dir int, name string, flags int) error {
	return ignoringEINTR(func() error { return unix.Unlinkat(dir, name, flags) })
}

func fsync(fd int) error {
	return ignoringEINTR(func() error { return unix.Fsync(fd) })
}

func ignoringEINTR(fn func() error) error {
	for {
		if err := fn(); !errors.Is(err, unix.EINTR) {
			return err
		}
	}
}

func ignoringEINTR2(fn func() (int, error)) (int, error) {
	for {
		fd, err := fn()
		if !errors.Is(err, unix.EINTR) {
			return fd, err
		}
	}
}
