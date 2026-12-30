package registry

import "golang.org/x/sys/unix"

func moveDirectory(from, to string) error {
	return unix.RenamexNp(from, to, unix.RENAME_EXCL)
}
