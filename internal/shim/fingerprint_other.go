//go:build !darwin && !linux

package shim

import (
	"fmt"
	"os"
)

// engineFingerprint elsewhere (the macOS route's record is never read
// there; this keeps the package building and testable): size and
// modification time.
func engineFingerprint(p string) (string, error) {
	fi, err := os.Lstat(p)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("%d:%d", fi.Size(), fi.ModTime().UnixNano()), nil
}
