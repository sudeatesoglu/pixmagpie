//go:build windows

package atomicfile

import (
	"errors"
	"os"
	"syscall"
	"time"
)

// Windows refuses to replace a file while another handle to it is open
// without share-delete (Go opens files that way, and so do editors,
// antivirus and the search indexer). Those handles are short-lived, so a
// brief wait is enough. They are variables so a test can shorten them.
var (
	renameTries = 20
	renameDelay = 20 * time.Millisecond
)

const errSharingViolation = syscall.Errno(32) // ERROR_SHARING_VIOLATION

// renameReplace moves oldpath over newpath, trying again while Windows
// reports the target as in use. When the tries run out it returns the
// first error.
func renameReplace(oldpath, newpath string) error {
	err := os.Rename(oldpath, newpath)
	first := err
	for i := 1; i < renameTries && busy(err); i++ {
		time.Sleep(renameDelay)
		err = os.Rename(oldpath, newpath)
	}
	if err != nil && busy(err) {
		return first
	}
	return err
}

func busy(err error) bool {
	return errors.Is(err, syscall.ERROR_ACCESS_DENIED) || errors.Is(err, errSharingViolation)
}
