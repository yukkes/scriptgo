//go:build windows

package fs

import "os"

func fillSys(*Stats, os.FileInfo) {}

func accessMode(path string, info os.FileInfo, mode int) error {
	if mode&W_OK != 0 && info.Mode().Perm()&0o200 == 0 {
		return &os.PathError{Op: "access", Path: path, Err: os.ErrPermission}
	}
	return nil
}
