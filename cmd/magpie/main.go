// Command magpie is the entry point of pixmagpie.
//
// It only connects the real process (arguments, standard streams, exit
// status) to package cli, which holds everything else.
package main

import (
	"os"

	"github.com/sudeatesoglu/pixmagpie/internal/cli"
)

func main() {
	code := cli.Run(os.Args[1:], cli.Streams{Out: os.Stdout, Err: os.Stderr})
	os.Exit(int(code))
}
