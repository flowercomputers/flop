package main

import (
	"fmt"
	"io"
	"os"
	"slices"
	"sort"
	"strings"

	"github.com/urfave/cli/v3"
	"golang.org/x/term"
)

// flop's help is laid out as a manual page is (man-pages(7)): the same
// sections, in the same order, for every command. NAME, SYNOPSIS,
// DESCRIPTION, COMMANDS, OPTIONS, then for flop itself EXIT STATUS and
// ENVIRONMENT, then EXAMPLES and SEE ALSO. A section with nothing in it is
// left out.
func init() {
	cli.HelpPrinter = func(w io.Writer, _ string, data any) {
		if cmd, ok := data.(*cli.Command); ok {
			if f, ok := w.(*os.File); ok {
				w = coloured(f, jsonRequested(os.Args[1:]))
			}
			writeHelp(w, cmd, helpWidth())
		}
	}
}

// a manual page's indents: a section's text, and what hangs under a term
const (
	manIndent = 7
	manHang   = 14
)

// bogHeadings are the headings `flop bog --help` lists its commands under,
// and each one's commands, in the order they are shown
var bogHeadings = []struct {
	title    string
	commands []string
}{
	{"Deploy", []string{"deploy", "build", "rollout", "restart", "deploy-to", "wait", "undeploy"}},
	{"Look", []string{"list", "status", "logs", "stats", "curl", "deployments", "builds"}},
	{"Size and data", []string{"resize", "grow", "rebox", "volumes", "copies", "restore", "destroy"}},
	{"Access and environment", []string{"access", "keys", "env"}},
}

// underHeadings puts bog's commands in bogHeadings' order, each under its
// heading (its Category). One that no heading names stays last, under none:
// a test says there is none.
func underHeadings(bog *cli.Command) {
	place := map[string]int{}
	for _, h := range bogHeadings {
		for _, name := range h.commands {
			place[name] = len(place)
			if c := bog.Command(name); c != nil {
				c.Category = h.title
			}
		}
	}
	at := func(c *cli.Command) int {
		if i, ok := place[c.Name]; ok {
			return i
		}
		return len(place)
	}
	sort.SliceStable(bog.Commands, func(i, j int) bool { return at(bog.Commands[i]) < at(bog.Commands[j]) })
}

// helpWidth is how wide help is written: the terminal's width, to 100
// columns, or 80 where there is no terminal
func helpWidth() int {
	if w, _, err := term.GetSize(int(os.Stdout.Fd())); err == nil && w > 0 {
		return max(40, min(w, 100))
	}
	return 80
}

func writeHelp(w io.Writer, cmd *cli.Command, width int) {
	m := manual{w: w, width: width, paint: paintOf(w)}
	root := cmd.Root() == cmd
	var commands []*cli.Command
	for _, c := range cmd.Commands {
		if !c.Hidden && c.Name != "help" { // help is the library's own; --help is how flop says it
			commands = append(commands, c)
		}
	}

	m.section("NAME")
	m.text(manIndent, cmd.FullName()+" - "+cmd.Usage)

	m.section("SYNOPSIS")
	switch {
	case len(commands) > 0:
		m.text(manIndent, cmd.FullName()+" <command> [options]")
	default:
		m.text(manIndent, strings.TrimSpace(cmd.FullName()+" [options] "+cmd.ArgsUsage))
	}

	if cmd.Description != "" {
		m.section("DESCRIPTION")
		for i, para := range strings.Split(cmd.Description, "\n\n") {
			if i > 0 {
				m.line("")
			}
			m.text(manIndent, strings.Join(strings.Fields(para), " "))
		}
	}

	if len(commands) > 0 {
		m.section("COMMANDS")
		longest := 0
		for _, c := range commands {
			longest = max(longest, len(c.Name))
		}
		heading := ""
		for i, c := range commands {
			if c.Category != heading {
				heading = c.Category
				if i > 0 {
					m.line("")
				}
				if heading != "" {
					m.line("   " + m.paint.bold(heading))
				}
			}
			m.term(manIndent, fmt.Sprintf("%-*s", longest, c.Name), manIndent+longest+2, c.Usage)
		}
	}

	// its own options, then the ones every command takes
	var options, last []flagInfo
	seen := map[string]bool{}
	for _, c := range cmd.Lineage() {
		for _, f := range flags(c.Flags) {
			switch {
			case seen[f.Name]:
			case f.Name == "help":
				last = append(last, f) // every command's, so after them all
			default:
				options = append(options, f)
			}
			seen[f.Name] = true
		}
	}
	options = append(options, last...)
	if len(options) > 0 {
		m.section("OPTIONS")
		for _, f := range options {
			names := []string{}
			for _, a := range f.Aliases {
				names = append(names, dashed(a))
			}
			names = append(names, dashed(f.Name)) // short ones first, as a manual lists them
			sort.SliceStable(names, func(i, j int) bool { return len(names[i]) < len(names[j]) })
			head := strings.Join(names, ", ")
			if f.Type != "bool" {
				head += " " + f.Type
			}
			about := f.Usage
			switch {
			case f.Required:
				about += " (required)"
			case f.Type != "bool" && f.Default != "" && f.Default != "0":
				about += fmt.Sprintf(" (default: %s)", f.Default)
			}
			m.line(strings.Repeat(" ", manIndent) + head)
			m.text(manHang, about)
		}
	}

	if root {
		m.section("EXIT STATUS")
		for _, e := range exitMeanings {
			about := e.meaning
			if codes := codesOf(e.status); len(codes) > 0 {
				about += " (" + strings.Join(codes, ", ") + ")"
			}
			m.term(manIndent, fmt.Sprintf("%-3d", e.status), manHang, about)
		}
		m.section("ENVIRONMENT")
		for _, e := range environment {
			m.line(strings.Repeat(" ", manIndent) + e.name)
			m.text(manHang, e.about)
		}
	}

	if ex, ok := cmd.Metadata["example"].(string); ok && ex != "" {
		m.section("EXAMPLES")
		m.line(strings.Repeat(" ", manIndent) + ex) // as it is typed: never wrapped
	}

	if root {
		m.section("SEE ALSO")
		m.text(manIndent, "`flop <command> --help` for one command; `flop docs` for the guide for scripts and agents; "+
			"`flop commands --json` for every command, its options and whether it changes anything; https://docs.flowercomputer.com")
	}
}

func dashed(name string) string {
	if len(name) == 1 {
		return "-" + name
	}
	return "--" + name
}

// codesOf are the error codes that exit with status, in order
func codesOf(status int) []string {
	var codes []string
	for code, s := range exitCodes {
		if s == status {
			codes = append(codes, code)
		}
	}
	slices.Sort(codes)
	return codes
}

// environment is what flop reads from its environment
var environment = []struct{ name, about string }{
	{"FLOP_TOKEN, FLOP_ORGANIZATION_ID", "an organization token and its organization's id: how a script signs in, in place of `flop auth login`"},
	{"FLOP_API_BASE_URL", "the API flop talks to, where it is not production's"},
	{"FLOP_OUTPUT", "json: every command answers in JSON, as with --json"},
	{"FLOP_NO_INPUT", "1: never ask anything, as with --no-input"},
	{"FLOP_NO_UPDATE_CHECK", "1: do not look for a newer flop"},
	{"NO_COLOR", "set to anything: no colour, spinners or decoration at a terminal (as with TERM=dumb)"},
	{"XDG_CONFIG_HOME", "where the login is kept, in flop/ under it (default: ~/.flop)"},
}

// manual writes a manual page's parts, wrapped to its width
type manual struct {
	w       io.Writer
	width   int
	paint   paint
	started bool
}

func (m *manual) line(s string) { fmt.Fprintln(m.w, strings.TrimRight(s, " ")) }

// section starts a section: its name at the margin, a blank line before it
func (m *manual) section(name string) {
	if m.started {
		m.line("")
	}
	m.started = true
	m.line(m.paint.bold(name))
}

// text is a paragraph, every line indented
func (m *manual) text(indent int, s string) {
	for _, l := range wrap(s, m.width-indent) {
		m.line(strings.Repeat(" ", indent) + l)
	}
}

// term is a term at indent and what is said of it from column hang on, on
// the term's own line where the term leaves room
func (m *manual) term(indent int, term string, hang int, about string) {
	lines := wrap(about, m.width-hang)
	head := strings.Repeat(" ", indent) + term
	if len(head)+2 > hang {
		m.line(head)
		head = ""
	}
	for i, l := range lines {
		if i == 0 && head != "" {
			m.line(head + strings.Repeat(" ", hang-len(head)) + l)
			continue
		}
		m.line(strings.Repeat(" ", hang) + l)
	}
	if len(lines) == 0 && head != "" {
		m.line(head)
	}
}

// wrap breaks s into lines of at most width, at spaces; a word longer than
// that keeps a line to itself
func wrap(s string, width int) []string {
	var lines []string
	line := ""
	for _, word := range strings.Fields(s) {
		switch {
		case line == "":
			line = word
		case len(line)+1+len(word) <= width:
			line += " " + word
		default:
			lines = append(lines, line)
			line = word
		}
	}
	if line != "" {
		lines = append(lines, line)
	}
	return lines
}
