package main

import (
	"io"
	"os"

	"golang.org/x/term"
)

// Colour is decided per stream. A stream takes it when it is a terminal and
// nothing says otherwise: --json (a program reads it), NO_COLOR, TERM=dumb.
// So a pipe, a file and a script's log never see an escape code.
func takesColour(terminal, asJSON bool) bool {
	return terminal && !asJSON && os.Getenv("NO_COLOR") == "" && os.Getenv("TERM") != "dumb"
}

// colour marks a stream that takes colour, so that what writes to it (a
// result's human form, an error, help) can ask with paintOf and stay plain
// everywhere else
type colour struct{ io.Writer }

// coloured is f, marked if it takes colour
func coloured(f *os.File, asJSON bool) io.Writer {
	if takesColour(term.IsTerminal(int(f.Fd())), asJSON) {
		return colour{f}
	}
	return f
}

// paint colours text for one stream, or leaves it as it is
type paint bool

func paintOf(w io.Writer) paint {
	_, ok := w.(colour)
	return paint(ok)
}

func (p paint) sgr(code, s string) string {
	if !p || s == "" {
		return s
	}
	return "\x1b[" + code + "m" + s + "\x1b[0m"
}

func (p paint) bold(s string) string  { return p.sgr("1", s) }
func (p paint) dim(s string) string   { return p.sgr("2", s) }
func (p paint) red(s string) string   { return p.sgr("31", s) }
func (p paint) green(s string) string { return p.sgr("32", s) }

// health colours what a bog's health or status says: green where it serves,
// red where something has failed
func (p paint) health(s string) string {
	switch s {
	case "healthy":
		return p.green(s)
	case "unhealthy", "blocked":
		return p.red(s)
	}
	return s
}

// cell is health for a column of a table. The tables are aligned by counting
// characters, the ones a terminal does not show among them, so every cell of
// a coloured column, its heading too, carries codes of one length: its
// colour, or the terminal's own.
func (p paint) cell(s string) string {
	if !p {
		return s
	}
	code := "39" // the terminal's own colour
	switch s {
	case "healthy":
		code = "32"
	case "unhealthy", "blocked":
		code = "31"
	}
	return "\x1b[" + code + "m" + s + "\x1b[39m"
}
