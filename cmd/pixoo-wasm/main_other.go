//go:build !(js && wasm)

package main

import (
	"fmt"
	"os"
)

// main only exists so that the package builds everywhere (go build
// ./... and make cross); the converter runs in a browser.
func main() {
	fmt.Fprintln(os.Stderr, "pixoo-wasm runs in a browser: build it with 'make wasm'.")
	os.Exit(2)
}
