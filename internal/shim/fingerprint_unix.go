//go:build darwin || linux

package shim

import (
	"fmt"
	"os"
	"syscall"
)

// engineFingerprint identifies the file at p: device, inode, size and
// both timestamps (any replacement or in-place rewrite changes one).
func engineFingerprint(p string) (string, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	st, ok := fi.Sys().(*syscall.Stat_t)
	if !ok {
		return "", fmt.Errorf("no stat for %s", p)
	}
	return fmt.Sprintf("%d:%d:%d:%d:%d", st.Dev, st.Ino, fi.Size(), fi.ModTime().UnixNano(), statCtime(st)), nil
}
