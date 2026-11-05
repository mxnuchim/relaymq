// Command relaymq is the RelayMQ command-line entry point.
//
// Go concept — packages and commands: every Go file starts by declaring the
// package it belongs to. The name "main" is special: it marks a package that
// compiles into an executable rather than a library, and that executable starts
// at func main(). A library package (like internal/queue) can be imported but
// never run. The directory name (cmd/relaymq) decides the binary's name; the
// package name inside it does not have to match.
package main

import (
	"fmt"
	"os"
)

// version is the build's version string.
//
// Go concept — const: a compile-time constant, not a variable. It cannot be
// reassigned anywhere, which is what we want for a version. Lowercase first
// letter means unexported: visible inside this package only. Capitalisation IS
// the visibility rule in Go — there is no `public`/`private` keyword.
const version = "0.0.1-dev"

const usage = `relaymq — a local-first message broker for background jobs.

Usage:
  relaymq           start the broker (not implemented yet)
  relaymq version   print the version and exit
`

func main() {
	// os.Args is a []string of the command line, where os.Args[0] is the path
	// of the program itself. So the first real argument is os.Args[1].
	//
	// The brief says standard library only, so there is no CLI framework here.
	// We also skip the stdlib `flag` package: `relaymq version` is a
	// subcommand, not a flag like `-version`, and `flag` has no opinion about
	// subcommands. A switch on os.Args is both shorter and clearer, and it
	// leaves the door open for `relaymq serve --port 7070` later, where flag
	// does earn its place.
	args := os.Args[1:]

	switch {
	case len(args) == 0:
		fmt.Println("broker not implemented yet")

	case args[0] == "version":
		fmt.Printf("relaymq %s\n", version)

	default:
		// Errors and usage go to stderr, not stdout, so that piping the real
		// output of a command somewhere never swallows the error message.
		fmt.Fprintf(os.Stderr, "relaymq: unknown command %q\n\n%s", args[0], usage)
		// Exit code 2 is the long-standing Unix convention for "you used this
		// command wrong", as opposed to 1 for "the command ran and failed".
		os.Exit(2)
	}
}
