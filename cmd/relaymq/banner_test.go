package main

import (
	"net"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestAppURLIsWhatAPersonWouldType(t *testing.T) {
	cases := []struct {
		configured string
		port       int
		want       string
	}{
		{":7070", 7070, "http://localhost:7070"},
		{"0.0.0.0:7070", 7070, "http://localhost:7070"},
		{"[::]:7070", 7070, "http://localhost:7070"},
		{"127.0.0.1:8080", 8080, "http://127.0.0.1:8080"},
		{"[::1]:8080", 8080, "http://[::1]:8080"},
		{"broker.local:9000", 9000, "http://broker.local:9000"},
		{":0", 53117, "http://localhost:53117"}, // the port the system chose, not 0
	}
	for _, tc := range cases {
		got := appURL(tc.configured, &net.TCPAddr{IP: net.IPv6unspecified, Port: tc.port})
		if got != tc.want {
			t.Errorf("appURL(%q) = %q, want %q", tc.configured, got, tc.want)
		}
	}
}

func TestBannerSaysItIsRunningWhereToOpenItAndWhetherDataIsKept(t *testing.T) {
	var b strings.Builder
	printBanner(&b, style{}, "http://localhost:7070", "relaymq-data")
	out := b.String()

	for _, want := range []string{"RelayMQ is running", "v" + version, "http://localhost:7070", "http://localhost:7070/v1", "relaymq-data", "kept across restarts", "Ctrl-C"} {
		if !strings.Contains(out, want) {
			t.Errorf("banner is missing %q:\n%s", want, out)
		}
	}
	if strings.Contains(out, "\x1b") {
		t.Errorf("banner without colour contains escape codes: %q", out)
	}
}

func TestBannerWarnsWhenNothingIsKept(t *testing.T) {
	var b strings.Builder
	printBanner(&b, style{}, "http://localhost:7070", "")
	if !strings.Contains(b.String(), "in memory: everything is lost when it stops") {
		t.Errorf("an in-memory banner must say messages are lost:\n%s", b.String())
	}
}

func TestColourIsOnByDefaultAndOffWhenAskedOrUnsupported(t *testing.T) {
	if newStyle(noEnv).accent == "" {
		t.Error("colour is off with an empty environment, want it on")
	}
	for name, env := range map[string]map[string]string{
		"NO_COLOR set": {"NO_COLOR": "1"},
		"TERM=dumb":    {"TERM": "dumb"},
	} {
		if s := newStyle(envWith(env)); s != (style{}) {
			t.Errorf("%s: colour is on, want every code empty", name)
		}
	}
}

func TestOnlyATerminalCountsAsATerminal(t *testing.T) {
	if isTerminal(&strings.Builder{}) {
		t.Error("a strings.Builder counted as a terminal")
	}
	f, err := os.Create(filepath.Join(t.TempDir(), "log"))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	if isTerminal(f) {
		t.Error("a regular file counted as a terminal: `relaymq 2> broker.log` would get a banner instead of log lines")
	}
}
