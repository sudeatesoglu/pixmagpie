//go:build !windows

package atomicfile

import "os"

// renameReplace moves oldpath over newpath. Outside Windows a rename
// succeeds even while another program has the target open.
func renameReplace(oldpath, newpath string) error {
	return os.Rename(oldpath, newpath)
}
