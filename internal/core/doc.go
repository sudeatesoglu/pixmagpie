// Package core is the root of pixmagpie's core: the packages under
// internal/core hold the rules of the program (actions, the feed and
// its history, the image converter, the Divoom file format) and know
// nothing about the outside world.
//
// Core packages never open files, sockets or processes and never import
// adapters or the CLI. They receive what they need through small
// interfaces that adapters implement, which keeps them easy to test.
// internal/archtest checks both rules.
package core
