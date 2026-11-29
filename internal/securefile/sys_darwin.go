package securefile

import (
	"encoding/binary"
	"errors"
	"fmt"
	"io/fs"
	"math"

	"github.com/ebitengine/purego"
	"golang.org/x/sys/unix"
)

// searchFlag opens a directory to search it, which needs execute permission
// only (O_SEARCH).
const searchFlag = unix.O_SEARCH

const (
	aclReplyHeader = 12 // reply length followed by one attrreference
	aclFileHeader  = 44 // kauth_filesec metadata before the first ACE
	aclEntrySize   = 24 // size of one kauth_ace
	aclMaxEntries  = 128
	aclMagic       = 0x012cc16d
	aclDeny        = 2
	aclKindMask    = 0xf
)

// hasACLGrant reads the extended ACL from an opened descriptor. Mode bits on
// Darwin do not bound the access that an ACL can grant.
func hasACLGrant(fd int) (bool, error) {
	attr := unix.Attrlist{Bitmapcount: unix.ATTR_BIT_MAP_COUNT, Commonattr: unix.ATTR_CMN_EXTENDED_SECURITY}
	var data [aclReplyHeader + aclFileHeader + aclEntrySize*aclMaxEntries]byte
	if err := getDarwinACLAttributes(fd, &attr, data[:]); err != nil {
		return false, err
	}
	return aclGrant(data[:])
}

var errACLRead = errors.New("cannot read extended file security")
var errACLReply = errors.New("invalid extended file security reply")

func getDarwinACLAttributes(fd int, attr *unix.Attrlist, data []byte) (err error) {
	if fd < 0 || fd > math.MaxInt32 {
		return errACLRead
	}
	lib, err := purego.Dlopen("/usr/lib/libSystem.B.dylib", purego.RTLD_NOW|purego.RTLD_LOCAL)
	if err != nil {
		return fmt.Errorf("open macOS system library: %w", err)
	}
	defer func() {
		if closeErr := purego.Dlclose(lib); closeErr != nil {
			err = errors.Join(err, fmt.Errorf("close macOS system library: %w", closeErr))
		}
	}()
	symbol, err := purego.Dlsym(lib, "fgetattrlist")
	if err != nil {
		return fmt.Errorf("find extended file security reader: %w", err)
	}
	var get func(int32, *unix.Attrlist, *byte, uintptr, uintptr) int32
	purego.RegisterFunc(&get, symbol)
	if get(int32(fd), attr, &data[0], uintptr(len(data)), unix.FSOPT_REPORT_FULLSIZE) != 0 {
		return errACLRead
	}
	return nil
}

func aclGrant(data []byte) (bool, error) {
	if len(data) < aclReplyHeader {
		return false, errACLReply
	}
	total := int(binary.NativeEndian.Uint32(data[:4]))
	if total < aclReplyHeader || total > len(data) {
		return false, errACLReply
	}
	size := int(binary.NativeEndian.Uint32(data[8:12]))
	if size == 0 {
		return false, nil
	}
	// attrreference offsets are relative to the reference at byte four.
	start := 4 + int(binary.NativeEndian.Uint32(data[4:8]))
	if start < aclReplyHeader || size < aclFileHeader || start > total || size > total-start {
		return false, errACLReply
	}
	return aclEntriesGrant(data[start : start+size])
}

func aclEntriesGrant(acl []byte) (bool, error) {
	if binary.NativeEndian.Uint32(acl[:4]) != aclMagic {
		return false, errACLReply
	}
	count := binary.NativeEndian.Uint32(acl[36:40])
	if count == math.MaxUint32 {
		count = 0 // XNU reports no ACL with this count.
	}
	if count > aclMaxEntries || len(acl) != aclFileHeader+int(count)*aclEntrySize {
		return false, errACLReply
	}
	for i := range int(count) {
		flagStart := aclFileHeader + i*aclEntrySize + 16
		flags := binary.NativeEndian.Uint32(acl[flagStart : flagStart+4])
		if flags&aclKindMask != aclDeny {
			return true, nil
		}
	}
	return false, nil
}

// statMode returns the mode of a file status.
func statMode(st *unix.Stat_t) uint32 {
	return uint32(st.Mode)
}

// chmodLeaf sets the mode of the regular file leaf under parent. It needs no
// access to the content of the file: fchmodat with AT_SYMLINK_NOFOLLOW
// changes the entry itself and follows no link.
func chmodLeaf(op, path string, parent int, leaf string, perm uint32) error {
	var st unix.Stat_t
	if err := lstatat(parent, leaf, &st); err != nil {
		return componentError(op, path, parent, leaf, err)
	}
	if err := regularEntry(op, path, statMode(&st)); err != nil {
		return err
	}
	chmodErr := fchmodat(parent, leaf, perm, unix.AT_SYMLINK_NOFOLLOW)
	var after unix.Stat_t
	statErr := lstatat(parent, leaf, &after)
	return errors.Join(failure(op, path, errors.Join(chmodErr, statErr)), keptPerm(op, path, statPerm(&after), fs.FileMode(perm)))
}
