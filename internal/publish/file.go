package publish

import (
	"errors"
	"os"
)

var errExclusiveRenameUnsupported = errors.New("exclusive rename unavailable")

// File publishes a closed, complete file beside its staging path. The caller
// owns cleanup of the staging name, which a hard-link publication leaves behind.
func File(staged, destination string) error {
	err := renameExclusive(staged, destination)
	if errors.Is(err, errExclusiveRenameUnsupported) {
		return os.Link(staged, destination)
	}
	return err
}
