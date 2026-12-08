//go:build windows

package selfupdate

import (
	"errors"
	"os"

	"golang.org/x/sys/windows"
)

// tryLock takes an exclusive, non-blocking lock on f's first byte; the OS
// drops it when the process exits, however it exits.
func tryLock(f *os.File) error {
	err := windows.LockFileEx(windows.Handle(f.Fd()),
		windows.LOCKFILE_EXCLUSIVE_LOCK|windows.LOCKFILE_FAIL_IMMEDIATELY, 0, 1, 0, new(windows.Overlapped))
	if errors.Is(err, windows.ERROR_LOCK_VIOLATION) {
		return errLockBusy
	}
	return err
}

// releaseLock closes (dropping the lock) and then removes the file: an
// open file cannot be removed on windows, and once a waiter has it open
// the removal simply fails and the file stays, so no second lock file can
// appear while the waiter holds the first.
func releaseLock(f *os.File, path string) {
	f.Close()
	_ = os.Remove(path)
}

// giveOwner: access on windows follows the directory's ACL.
func giveOwner(*os.File, os.FileInfo) {}

// noFollow: no open flag needed; openLock still refuses a non-regular file.
const noFollow = 0

// matchOwner: a windows install's access is its directory's ACL, which
// the staged file inherits; there is no owner to carry over.
func matchOwner(string, os.FileInfo) error { return nil }
