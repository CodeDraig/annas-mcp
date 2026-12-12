package publish

import "golang.org/x/sys/unix"

func renameExclusive(staged, destination string) error {
	err := unix.Renameat2(unix.AT_FDCWD, staged, unix.AT_FDCWD, destination, unix.RENAME_NOREPLACE)
	switch err {
	case unix.ENOSYS, unix.EOPNOTSUPP, unix.EINVAL:
		return errExclusiveRenameUnsupported
	default:
		return err
	}
}
