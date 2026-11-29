// Package tty implements Node.js node:tty.
package tty

import "os"

func Isatty(fd float64) bool {
	var f *os.File
	switch int(fd) {
	case 0:
		f = os.Stdin
	case 1:
		f = os.Stdout
	case 2:
		f = os.Stderr
	default:
		return false
	}
	fi, err := f.Stat()
	if err != nil {
		return false
	}
	return fi.Mode()&os.ModeCharDevice != 0
}
