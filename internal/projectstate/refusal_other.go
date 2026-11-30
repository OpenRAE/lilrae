//go:build !windows

package projectstate

import "github.com/OpenRAE/lilrae/internal/filelock"

// lockFailure returns the refusal of a lock error that is not busy, with
// cause. On Linux and macOS each such failure is unavailable, as in the Python
// release. An example is a file system that does not support flock.
func lockFailure(_ filelock.Mode, _, cause error) error {
	return unavailable(cause)
}
