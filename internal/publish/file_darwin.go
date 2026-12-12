package publish

import "golang.org/x/sys/unix"

func renameExclusive(staged, destination string) error {
	err := unix.RenamexNp(staged, destination, unix.RENAME_EXCL)
	switch err {
	case unix.ENOTSUP, unix.EINVAL:
		return errExclusiveRenameUnsupported
	default:
		return err
	}
}
