//go:build unix

package selfupdate

import (
	"errors"
	"fmt"
	"os"
	"syscall"

	"golang.org/x/sys/unix"
)

// tryLock takes an exclusive, non-blocking advisory lock on f; the kernel
// drops it when the process exits, however it exits.
func tryLock(f *os.File) error {
	err := unix.Flock(int(f.Fd()), unix.LOCK_EX|unix.LOCK_NB)
	if errors.Is(err, unix.EWOULDBLOCK) {
		return errLockBusy
	}
	return err
}

// releaseLock removes the lock file WHILE still holding the lock, then
// closes it: a waiter that locks the old file after this point finds the
// path gone (or naming a new file) and retries, so two holders can never
// both pass Lock's SameFile check.
func releaseLock(f *os.File, path string) {
	_ = removeLockPath(path)
	f.Close()
}

// removeLockPath is os.Remove; the hand-off test replaces it to check the
// lock is still held at the moment of removal.
var removeLockPath = os.Remove

// noFollow opens an existing lock file without following a symlink.
const noFollow = unix.O_NOFOLLOW

// giveOwner hands a lock file this run created to the install's owner,
// through its descriptor (never a path that could have been swapped),
// best effort: only root can, and only root needs to.
func giveOwner(f *os.File, target os.FileInfo) {
	if uid, gid, ok := owner(target); ok && os.Getuid() != int(uid) {
		_ = f.Chown(int(uid), int(gid))
	}
}

// owner reads a file's uid/gid (os.FileInfo.Sys() is a *syscall.Stat_t
// on every unix).
func owner(fi os.FileInfo) (uid, gid uint32, ok bool) {
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return 0, 0, false
	}
	return st.Uid, st.Gid, true
}

// matchOwner gives the staged file the target's owner and group when they
// differ (an update run as another user, root included). When that is not
// possible, or the owners cannot be read, the update stops before the
// swap: the new binary would otherwise belong to someone the install's
// owner may not be.
func matchOwner(staged string, target os.FileInfo) error {
	wantUID, wantGID, ok := owner(target)
	if !ok {
		return fmt.Errorf("cannot read the owner of the installed binary - not updating")
	}
	fi, err := os.Stat(staged)
	if err != nil {
		return err
	}
	gotUID, gotGID, ok := owner(fi)
	if !ok {
		return fmt.Errorf("cannot read the owner of the staged binary - not updating")
	}
	if gotUID == wantUID && gotGID == wantGID {
		return nil
	}
	if err := os.Chown(staged, int(wantUID), int(wantGID)); err != nil {
		return errOwner(int(wantUID), err)
	}
	return nil
}
