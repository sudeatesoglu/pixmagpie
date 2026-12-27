//go:build !darwin || !cgo

package hotkey

// Main runs work; there is no event loop to keep on this system.
func Main(work func()) { work() }

// Register is not supported on this system or build.
func Register(Combo, func()) (func() error, error) { return nil, ErrUnsupported }

// Looping is false: there is no event loop on this system.
func Looping() bool { return false }

// NoSession is false: with no event loop to start, there is no session
// to miss.
func NoSession() bool { return false }
