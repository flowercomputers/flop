package main

import (
	"bytes"
	"io"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/flowercomputers/flop/api"
)

var escapes = regexp.MustCompile("\x1b\\[[0-9;]*m")

// both renders what writes to w twice: to a stream that takes colour, and to
// one that does not
func both(write func(w *bytes.Buffer, colourful bool)) (coloured, plain string) {
	var c, p bytes.Buffer
	write(&c, true)
	write(&p, false)
	return c.String(), p.String()
}

// stream is what a test writes to: one that takes colour, or not
func stream(w *bytes.Buffer, colourful bool) io.Writer {
	if colourful {
		return colour{w}
	}
	return w
}

// A stream takes colour only when it is a terminal, and nothing says not to.
func TestWhichStreamsTakeColour(t *testing.T) {
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "xterm-256color")
	if !takesColour(true, false) {
		t.Fatal("a terminal")
	}
	if takesColour(false, false) || takesColour(true, true) {
		t.Fatal("a pipe, or --json")
	}
	t.Setenv("NO_COLOR", "1")
	if takesColour(true, false) {
		t.Fatal("NO_COLOR")
	}
	t.Setenv("NO_COLOR", "")
	t.Setenv("TERM", "dumb")
	if takesColour(true, false) {
		t.Fatal("TERM=dumb")
	}
	// and what writes asks the stream, so the same code is plain elsewhere
	if p := paintOf(&bytes.Buffer{}); p.red("x") != "x" || p.dim("x") != "x" || p.bold("x") != "x" || p.cell("healthy") != "healthy" {
		t.Fatal("a stream that takes none got some")
	}
	if p := paintOf(colour{&bytes.Buffer{}}); p.red("x") != "\x1b[31mx\x1b[0m" || p.green("") != "" {
		t.Fatalf("a stream that takes colour: %q", p.red("x"))
	}
}

// An error's "error:" is red and its "hint:" dim at a terminal; plain into a
// pipe; and with --json it is JSON, whatever the stream.
func TestErrorsAreColouredAtATerminalOnly(t *testing.T) {
	e := fail("not_found", "bog nope: no such bog (404)", "see what there is: `flop bog list`")
	c, p := both(func(w *bytes.Buffer, colourful bool) { printError(stream(w, colourful), false, e) })
	if c != "\x1b[31merror:\x1b[0m bog nope: no such bog (404)\n\x1b[2mhint:\x1b[0m see what there is: `flop bog list`\n" {
		t.Fatalf("at a terminal: %q", c)
	}
	if p != "error: bog nope: no such bog (404)\nhint: see what there is: `flop bog list`\n" {
		t.Fatalf("into a pipe: %q", p)
	}
	c, _ = both(func(w *bytes.Buffer, colourful bool) { printError(stream(w, colourful), true, e) })
	if escapes.MatchString(c) || !strings.HasPrefix(c, `{"error":{"code":"not_found"`) {
		t.Fatalf("with --json: %q", c)
	}
}

// Colour changes nothing but colour: with its codes taken out, what a
// terminal gets is what a pipe gets, column for column.
func TestColourOnlyColours(t *testing.T) {
	healthy := &api.Deployment{ID: "dep-1", Bog: "search", Size: "small", Generation: 3, DesiredState: api.DesiredRunning, PeaterID: "i-a",
		Observed: &api.Observation{State: api.BogStateRunning, Healthy: true, Generation: 3, At: time.Now()}}
	failing := &api.Deployment{ID: "dep-2", Bog: "a-much-longer-name", Size: "sleepy", Generation: 1, DesiredState: api.DesiredRunning,
		Observed: &api.Observation{State: api.BogStateRunning, Generation: 1, At: time.Now(), Error: "exit status 1"}}
	blocked := &api.Deployment{ID: "dep-3", Bog: "docs", Generation: 1, DesiredState: api.DesiredRunning, ControlError: "no box in that zone"}
	list := bogList{Bogs: []api.Bog{
		{Name: "search", Status: "running", Healthy: true, Deployment: healthy, Access: api.AccessPrivate, URL: "https://search-abcde.bog.run"},
		{Name: "a-much-longer-name", Status: "running", Deployment: failing, Access: api.AccessPublic},
		{Name: "docs", Status: "blocked", Deployment: blocked, Access: api.AccessPrivate},
		{Name: "old", Status: api.BogNotDeployed, Access: api.AccessPrivate},
	}}
	app := newApp()
	for name, c := range map[string]struct {
		write func(w *bytes.Buffer, colourful bool)
		has   []string // what a terminal gets that a pipe does not
	}{
		"list": {func(w *bytes.Buffer, c bool) { list.human(stream(w, c)) },
			[]string{"\x1b[32mhealthy\x1b[39m", "\x1b[31munhealthy\x1b[39m", "\x1b[31mblocked\x1b[39m"}},
		"status": {func(w *bytes.Buffer, c bool) { bogStatus{Bog: list.Bogs[0]}.human(stream(w, c)) },
			[]string{"search: running, \x1b[32mhealthy\x1b[0m\n", "\x1b[2mdep-1\x1b[0m, generation 3"}},
		"a failing bog's status": {func(w *bytes.Buffer, c bool) { bogStatus{Bog: list.Bogs[1]}.human(stream(w, c)) },
			[]string{"\x1b[31munhealthy\x1b[0m", "\x1b[31merror:\x1b[0m "}},
		"a blocked bog's status": {func(w *bytes.Buffer, c bool) { bogStatus{Bog: list.Bogs[2]}.human(stream(w, c)) },
			[]string{"docs: \x1b[31mblocked\x1b[0m"}},
		"logs": {func(w *bytes.Buffer, c bool) {
			logLines{Bog: "search", Events: []api.LogEvent{{Timestamp: time.Date(2026, 12, 2, 10, 4, 5, 0, time.Local), Message: "bog-serve on :7877"}}}.human(stream(w, c))
		}, []string{"\x1b[2m10:04:05\x1b[0m  bog-serve on :7877\n"}},
		"help": {func(w *bytes.Buffer, c bool) { writeHelp(stream(w, c), app, 80) },
			[]string{"\x1b[1mNAME\x1b[0m\n", "\n\x1b[1mEXIT STATUS\x1b[0m\n"}},
		"flop bog's help": {func(w *bytes.Buffer, c bool) { writeHelp(stream(w, c), app.Command("bog"), 80) },
			[]string{"\n   \x1b[1mSize and data\x1b[0m\n"}},
		"a wait": {func(w *bytes.Buffer, c bool) {
			p := newProgress(stream(w, c))
			p.say("launching its box")
			p.end()
		}, []string{"  \x1b[2m0:00\x1b[0m  launching its box\n"}},
	} {
		coloured, plain := both(c.write)
		if escapes.MatchString(plain) {
			t.Errorf("%s: an escape code where no colour is taken:\n%q", name, plain)
		}
		if got := escapes.ReplaceAllString(coloured, ""); got != plain {
			t.Errorf("%s: colour moved something:\n%s\nwithout:\n%s", name, got, plain)
		}
		for _, want := range c.has {
			if !strings.Contains(coloured, want) {
				t.Errorf("%s lacks %q:\n%q", name, want, coloured)
			}
		}
	}
}
