//go:build !linux && !darwin && !windows

package publish

func renameExclusive(_, _ string) error {
	return errExclusiveRenameUnsupported
}
