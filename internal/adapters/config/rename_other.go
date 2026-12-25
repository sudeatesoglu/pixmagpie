//go:build !windows

package config

import "os"

// renameReplace moves oldpath over newpath. Outside Windows a rename
// succeeds even while another program has the target open.
func renameReplace(oldpath, newpath string) error {
	return os.Rename(oldpath, newpath)
}
