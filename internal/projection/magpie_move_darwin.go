package projection

import "golang.org/x/sys/unix"

func moveMagpie(from, to string) error {
	return unix.RenamexNp(from, to, unix.RENAME_EXCL)
}
