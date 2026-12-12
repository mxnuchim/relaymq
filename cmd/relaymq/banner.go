package main

import (
	"fmt"
	"io"
	"net"
	"os"
	"strings"
)

// The startup banner is for a person at a terminal. When stderr is a file or
// a pipe (systemd, Docker, `2> broker.log`), the broker keeps logging plain
// key=value lines instead, because those are what log tools read and grep.

// isTerminal reports whether w is a character device, which is how a TTY
// shows up to os.File.Stat. This is the standard library's way to ask "is a
// person watching?" without golang.org/x/term. It is wrong only in exotic
// cases (a serial port), and the cost of being wrong is cosmetic.
func isTerminal(w io.Writer) bool {
	f, ok := w.(*os.File)
	if !ok {
		return false
	}
	info, err := f.Stat()
	if err != nil {
		return false
	}
	return info.Mode()&os.ModeCharDevice != 0
}

// style holds the escape codes for one run: all empty when colour is off, so
// the banner code never branches on it.
type style struct {
	accent, bold, dim, warn, reset string
}

// newStyle turns colour on unless the user opted out. NO_COLOR is the
// cross-tool convention (no-color.org): any non-empty value disables colour.
// TERM=dumb is what editors' embedded shells and some CI runners set.
//
// The accent is xterm-256 colour 208 (#FF8700), the nearest palette colour to
// the UI's #FF6A00. 24-bit colour would be exact, but Terminal.app up to
// macOS 15 does not render it, and the banner must look right in the default
// terminal.
func newStyle(getenv func(string) string) style {
	if getenv("NO_COLOR") != "" || getenv("TERM") == "dumb" {
		return style{}
	}
	return style{
		accent: "\x1b[38;5;208m",
		bold:   "\x1b[1m",
		dim:    "\x1b[2m",
		warn:   "\x1b[33m",
		reset:  "\x1b[0m",
	}
}

// appURL is the address to print for people to open. A listener on every
// interface (":7070", "0.0.0.0:7070", "[::]:7070") is reachable at localhost,
// and "localhost" is what a person types. The port comes from the real
// listener, so ":0" prints the port the system actually chose.
func appURL(configured string, actual net.Addr) string {
	host, _, err := net.SplitHostPort(configured)
	if err != nil {
		host = ""
	}
	if ip := net.ParseIP(host); host == "" || (ip != nil && ip.IsUnspecified()) {
		host = "localhost"
	}
	port := ""
	if tcp, ok := actual.(*net.TCPAddr); ok {
		port = fmt.Sprint(tcp.Port)
	} else if _, p, err := net.SplitHostPort(actual.String()); err == nil {
		port = p
	}
	return "http://" + net.JoinHostPort(host, port)
}

// printBanner says, at a glance, that the broker is up, where to open it, and
// whether messages survive a restart. It is printed only after the listener
// is open, so "running" is never said about a port that is not.
func printBanner(w io.Writer, s style, url, dataDir string) {
	var b strings.Builder
	fmt.Fprintf(&b, "\n  %s●%s %sRelayMQ is running%s  %sv%s%s\n\n", s.accent, s.reset, s.bold, s.reset, s.dim, version, s.reset)
	fmt.Fprintf(&b, "    %sOpen%s   %s%s%s\n", s.dim, s.reset, s.bold, url, s.reset)
	fmt.Fprintf(&b, "    %sAPI%s    %s/v1\n", s.dim, s.reset, url)
	if dataDir == "" {
		fmt.Fprintf(&b, "    %sData%s   %sin memory: everything is lost when it stops%s\n", s.dim, s.reset, s.warn, s.reset)
	} else {
		fmt.Fprintf(&b, "    %sData%s   %s %s(kept across restarts)%s\n", s.dim, s.reset, dataDir, s.dim, s.reset)
	}
	fmt.Fprintf(&b, "\n  %sPress Ctrl-C to stop.%s\n\n", s.dim, s.reset)
	io.WriteString(w, b.String())
}
