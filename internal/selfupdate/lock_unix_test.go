//go:build unix

package selfupdate

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// owner must read the stat FileInfo.Sys() really returns on unix.
func TestOwnerReadsSyscallStat(t *testing.T) {
	p := filepath.Join(t.TempDir(), "f")
	if err := os.WriteFile(p, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil {
		t.Fatal(err)
	}
	uid, _, ok := owner(fi)
	if !ok {
		t.Fatal("owner() could not read FileInfo.Sys()")
	}
	if int(uid) != os.Getuid() {
		t.Errorf("uid = %d, want %d", uid, os.Getuid())
	}
}

// The hand-off: a waiter that opened the lock file before the holder
// releases it must not get the lock while the path still names that file.
// The probe runs AS the removal: the lock must still be held then, so
// the waiter's later lock lands on an unlinked file that Lock's SameFile
// check refuses. (Closing before removing fails this test.)
func TestLockHandOffNeverYieldsTwoHolders(t *testing.T) {
	target := filepath.Join(t.TempDir(), "kyacode")
	release, err := Lock(target)
	if err != nil {
		t.Fatal(err)
	}
	waiter, err := os.OpenFile(target+lockSuffix, os.O_RDWR, 0)
	if err != nil {
		t.Fatal(err)
	}
	defer waiter.Close()
	probed := false
	removeLockPath = func(path string) error {
		probed = true
		if err := tryLock(waiter); err != errLockBusy {
			t.Errorf("at removal the lock must still be held; the waiter got %v", err)
		}
		return os.Remove(path)
	}
	t.Cleanup(func() { removeLockPath = os.Remove })
	release()
	removeLockPath = os.Remove
	if !probed {
		t.Fatal("release did not remove the lock path")
	}
	if _, err := os.Stat(target + lockSuffix); !os.IsNotExist(err) {
		t.Fatalf("release left the path in place: %v", err)
	}
	release2, err := Lock(target)
	if err != nil {
		t.Fatalf("a fresh Lock after the hand-off: %v", err)
	}
	if _, err := Lock(target); err == nil {
		t.Fatal("a second Lock must be refused while the fresh one is held")
	}
	release2()
}

// A symlink at the lock path is never followed: no file elsewhere can be
// locked (or, as root, re-owned) through it.
func TestLockRefusesASymlinkedLockPath(t *testing.T) {
	dir := t.TempDir()
	target := filepath.Join(dir, "kyacode")
	other := filepath.Join(dir, "unrelated")
	if err := os.WriteFile(other, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(other, target+lockSuffix); err != nil {
		t.Fatal(err)
	}
	if _, err := Lock(target); err == nil {
		t.Fatal("Lock followed a symlinked lock path")
	}
}

// Without write access to a directory that holds no lock, the refusal is
// the directory hint, not a claim that someone left a lock behind.
func TestLockPermissionHintWithoutALeftover(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root writes anywhere")
	}
	dir := t.TempDir()
	if err := os.Chmod(dir, 0o500); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.Chmod(dir, 0o700) })
	_, err := Lock(filepath.Join(dir, "kyacode"))
	if err == nil || !strings.Contains(err.Error(), "cannot write into") || strings.Contains(err.Error(), "left by another user") {
		t.Fatalf("err = %v, want the directory-permission hint", err)
	}
}
