//go:build windows

package projectstate

import (
	"errors"

	"github.com/OpenRAE/lilrae/internal/filelock"
)

// textSharedUnsupported is the Python text of a missing shared lock.
const textSharedUnsupported = "the shared lifecycle lock is not supported on this platform"

// lockFailure returns the refusal of lockErr, a lock error that is not busy,
// with cause. Windows has no shared lock. That is not a busy owner, so the
// refusal states that the shared lock is not supported, as the Python release
// does (issue #1818). Each other failure is unavailable.
func lockFailure(mode filelock.Mode, lockErr, cause error) error {
	if mode == filelock.Shared && errors.Is(lockErr, errors.ErrUnsupported) {
		return &refusal{text: textSharedUnsupported, kind: ErrUnavailable, cause: cause}
	}
	return unavailable(cause)
}
