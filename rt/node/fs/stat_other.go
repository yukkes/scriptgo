//go:build !unix

package fs

import "os"

const (
	oNoFollow  = 0
	oDirectory = 0
)

func fillSys(s *Stats, info os.FileInfo) bool {
	return false
}

func sysAccess(path string, mode int) error {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}
	if mode&W_OK != 0 && !info.IsDir() && info.Mode()&0o200 == 0 {
		return os.ErrPermission
	}
	return nil
}
