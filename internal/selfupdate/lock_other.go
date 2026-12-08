//go:build !unix && !windows

package selfupdate

import "os"

func tryLock(*os.File) error { return nil }

func releaseLock(f *os.File, path string) {
	f.Close()
	_ = os.Remove(path)
}

func matchOwner(string, os.FileInfo) error { return nil }

func giveOwner(*os.File, os.FileInfo) {}

const noFollow = 0
