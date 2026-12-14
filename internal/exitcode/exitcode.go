// Package exitcode defines the process exit codes of magpie.
//
// Exit codes are part of the command-line contract: scripts, hotkey
// tools and the menu bar branch on them. Once released, a code never
// changes meaning; new situations get new codes.
package exitcode

// Code is a process exit status.
type Code int

const (
	// OK means the command did what was asked.
	OK Code = 0
	// Failed means the command ran but the action did not succeed,
	// for example the device did not answer.
	Failed Code = 1
	// Usage means the command line itself was wrong: an unknown
	// command or flag, or a missing argument.
	Usage Code = 2
)
