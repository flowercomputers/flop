package main

import (
	"bytes"
	"encoding/json"
	"slices"
	"strings"
	"testing"
)

// the sections of a manual page, in the order man-pages(7) gives them
var manSections = []string{"NAME", "SYNOPSIS", "DESCRIPTION", "COMMANDS", "OPTIONS", "EXIT STATUS", "ENVIRONMENT", "EXAMPLES", "SEE ALSO"}

// sectionsOf are a help's sections, in the order they come
func sectionsOf(help string) []string {
	var sections []string
	for _, line := range strings.Split(help, "\n") {
		if slices.Contains(manSections, line) {
			sections = append(sections, line)
		}
	}
	return sections
}

// helpOf is `flop <command> --help`, as the binary prints it
func helpOf(t *testing.T, command string) string {
	t.Helper()
	r := runFlop(t, "http://127.0.0.1:1", "", nil, append(strings.Fields(command), "--help")...)
	if r.code != 0 || r.stderr != "" {
		t.Fatalf("flop %s --help: %+v", command, r)
	}
	return r.stdout
}

// Every command's help is laid out as a manual page: the same sections, in
// the same order, wrapped to the width it is shown at.
func TestHelpIsLaidOutAsAManualPage(t *testing.T) {
	// every command that runs, and every group of them ("" is flop itself)
	runs := map[string]bool{"": false}
	for _, c := range Commands(newApp()).Commands {
		runs[c.Name] = true
		words := strings.Fields(c.Name)
		for i := 1; i < len(words); i++ {
			runs[strings.Join(words[:i], " ")] = false
		}
	}
	if len(runs) < 40 || runs["bog"] || runs["bog env"] || !runs["bog env secret"] {
		t.Fatalf("the commands: %v", runs)
	}
	for command, itRuns := range runs {
		name := strings.TrimSpace("flop " + command)
		help := helpOf(t, command)
		sections := sectionsOf(help)
		// in a manual's order, each once
		at := -1
		for _, s := range sections {
			i := slices.Index(manSections, s)
			if i <= at {
				t.Errorf("%s: %s is out of order or repeated: %v", name, s, sections)
			}
			at = i
		}
		for _, want := range []string{"NAME", "SYNOPSIS", "OPTIONS"} {
			if !slices.Contains(sections, want) {
				t.Errorf("%s: no %s section", name, want)
			}
		}
		if !strings.HasPrefix(help, "NAME\n       "+name+" - ") || !strings.Contains(help, "\nSYNOPSIS\n       "+name+" ") {
			t.Errorf("%s: it does not begin with its name, what it does and how it is typed:\n%s", name, help)
		}
		// a command that runs shows how it is typed; one that groups others lists them
		if itRuns != slices.Contains(sections, "EXAMPLES") || itRuns == slices.Contains(sections, "COMMANDS") {
			t.Errorf("%s: sections %v", name, sections)
		}
		if strings.Contains(help, "Example:") || strings.Contains(help, "USAGE") || strings.Contains(help, "GLOBAL OPTIONS") || strings.Contains(help, "\x1b") {
			t.Errorf("%s: something of the old layout is left:\n%s", name, help)
		}
		// each option once, the ones every command takes among them
		for _, option := range []string{"-h, --help", "--json", "--no-input"} {
			if n := strings.Count(help, "\n       "+option+"\n"); n != 1 {
				t.Errorf("%s: %s is listed %d times", name, option, n)
			}
		}
		// wrapped: only a line typed as it is (an example) may be longer
		section := ""
		for _, line := range strings.Split(help, "\n") {
			if slices.Contains(manSections, line) {
				section = line
			}
			if len(line) > 80 && section != "EXAMPLES" {
				t.Errorf("%s: a line of %d columns in %s: %q", name, len(line), section, line)
			}
			if line != strings.TrimRight(line, " ") {
				t.Errorf("%s: a line ends in spaces: %q", name, line)
			}
		}
	}

	// flop's own page has what the others leave to it
	help := helpOf(t, "")
	if sections := sectionsOf(help); !slices.Equal(sections, append(slices.Clone(manSections[:7]), "SEE ALSO")) {
		t.Fatalf("flop --help has %v", sections)
	}
	for code, status := range exitCodes {
		if !slices.ContainsFunc(exitMeanings, func(e struct {
			status  int
			meaning string
		}) bool {
			return e.status == status
		}) || !strings.Contains(help, code) {
			t.Errorf("EXIT STATUS lacks %s (%d)", code, status)
		}
	}
	for _, e := range exitMeanings {
		if e.status != 0 && len(codesOf(e.status)) == 0 {
			t.Errorf("EXIT STATUS has %d, which nothing exits with", e.status)
		}
	}
	for _, name := range []string{"FLOP_TOKEN", "FLOP_ORGANIZATION_ID", "FLOP_API_BASE_URL", "FLOP_OUTPUT", "FLOP_NO_INPUT", "FLOP_NO_UPDATE_CHECK", "NO_COLOR", "XDG_CONFIG_HOME"} {
		if !strings.Contains(help, name) {
			t.Errorf("ENVIRONMENT lacks %s", name)
		}
	}

	// a narrow terminal gets narrower lines, not broken ones
	var narrow bytes.Buffer
	writeHelp(&narrow, newApp().Command("bog"), 60)
	for _, line := range strings.Split(narrow.String(), "\n") {
		if len(line) > 60 {
			t.Errorf("at 60 columns: %q", line)
		}
	}
}

// `flop bog --help` lists its commands under headings, every one under one.
func TestBogsCommandsAreUnderHeadings(t *testing.T) {
	app := newApp()
	bog := app.Command("bog")
	help := helpOf(t, "bog")
	at := 0
	for _, h := range bogHeadings {
		i := strings.Index(help, "\n   "+h.title+"\n")
		if i < at {
			t.Fatalf("heading %q is missing or out of order:\n%s", h.title, help)
		}
		at = i
		for _, name := range h.commands {
			c := bog.Command(name)
			if c == nil {
				t.Errorf("%s names %q, which is no command", h.title, name)
			} else if c.Category != h.title {
				t.Errorf("%s is under %q, not %q", name, c.Category, h.title)
			}
			// under its own heading: after it, and before the next
			if j := strings.Index(help, "\n       "+name+" "); j < i {
				t.Errorf("%s is not listed under %s", name, h.title)
			}
		}
	}
	for _, c := range bog.Commands {
		if c.Name != "help" && c.Category == "" {
			t.Errorf("flop bog %s is under no heading", c.Name)
		}
	}
	// and `flop commands --json` says which
	b, _ := json.Marshal(Commands(app))
	var l commandList
	if err := json.Unmarshal(b, &l); err != nil {
		t.Fatal(err)
	}
	for _, c := range l.Commands {
		switch {
		case c.Name == "bog resize" && c.Category != "Size and data", c.Name == "bog env secret" && c.Category != "", c.Name == "sizes" && c.Category != "":
			t.Errorf("%s: category %q", c.Name, c.Category)
		}
	}
}

func TestWrap(t *testing.T) {
	for _, c := range []struct {
		in    string
		width int
		want  []string
	}{
		{"", 10, nil},
		{"one two three", 7, []string{"one two", "three"}},
		{"one  two\nthree", 80, []string{"one two three"}},
		{"a https://docs.flowercomputer.com/long b", 10, []string{"a", "https://docs.flowercomputer.com/long", "b"}},
	} {
		if got := wrap(c.in, c.width); !slices.Equal(got, c.want) {
			t.Errorf("wrap(%q, %d) = %q, want %q", c.in, c.width, got, c.want)
		}
	}
}
