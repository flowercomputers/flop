package main

import (
	"strings"
	"testing"

	"github.com/flowercomputers/flop/api"
)

func TestDockerfilePort(t *testing.T) {
	for name, c := range map[string]struct {
		dockerfile string
		port       int
		exposed    bool
	}{
		"no EXPOSE":             {"FROM debian\nCMD [\"/app\"]\n", api.DefaultPort, false},
		"one":                   {"FROM debian\nEXPOSE 3000\n", 3000, true},
		"with /tcp":             {"FROM debian\nEXPOSE 3000/tcp\n", 3000, true},
		"with /TCP":             {"FROM debian\nEXPOSE 3000/TCP\n", 3000, true},
		"lowercase":             {"from debian\nexpose 8080\n", 8080, true},
		"the same port twice":   {"FROM debian\nEXPOSE 3000\nEXPOSE 3000/tcp\n", 3000, true},
		"only in a build stage": {"FROM rust AS build\nEXPOSE 9000\nFROM debian\nCOPY --from=build /x /x\n", api.DefaultPort, false},
		"the last stage's":      {"FROM rust AS build\nEXPOSE 9000\nFROM debian\nEXPOSE 3000\n", 3000, true},
		"a line continuation":   {"FROM debian\nEXPOSE \\\n  3000\n", 3000, true},
		"the escape directive":  {"# escape=`\nFROM debian\nEXPOSE `\n  3000\n", 3000, true},
		"the word in a heredoc": {"FROM debian\nRUN <<EOF\necho EXPOSE 9000\nEOF\nEXPOSE 3000\n", 3000, true},
		"the word in a comment": {"FROM debian\n# EXPOSE 9000\nCMD [\"/app\"]\n", api.DefaultPort, false},
		"the lowest":            {"FROM debian\nEXPOSE 1024\n", 1024, true},
		"the highest":           {"FROM debian\nEXPOSE 65535\n", 65535, true},
	} {
		port, exposed, err := dockerfilePort([]byte(c.dockerfile))
		if err != nil || port != c.port || exposed != c.exposed {
			t.Errorf("%s: port %d, exposed %v, %v; want %d, %v", name, port, exposed, err, c.port, c.exposed)
		}
	}
}

func TestDockerfilePortRefused(t *testing.T) {
	for name, c := range map[string]struct {
		dockerfile string
		says       string // in the message or its hint
	}{
		"two lines":              {"FROM debian\nEXPOSE 3000\nEXPOSE 8080\n", "exposes 2 ports (3000, 8080)"},
		"two on one line":        {"FROM debian\nEXPOSE 3000 8080 9000\n", "exposes 3 ports (3000, 8080, 9000)"},
		"udp":                    {"FROM debian\nEXPOSE 5353/udp\n", "over TCP"},
		"a range":                {"FROM debian\nEXPOSE 3000-3005\n", "a range"},
		"a variable":             {"FROM debian\nARG P=3000\nEXPOSE $P\n", "must be a number"},
		"a variable in braces":   {"FROM debian\nEXPOSE ${PORT}\n", "must be a number"},
		"below 1024":             {"FROM debian\nEXPOSE 80\n", "below 1024"},
		"above 65535":            {"FROM debian\nEXPOSE 70000\n", "1024 to 65535"},
		"not a port":             {"FROM debian\nEXPOSE http\n", "not a port"},
		"an EXPOSE of nothing":   {"FROM debian\nEXPOSE\n", "could not be read"},
		"no FROM":                {"EXPOSE 3000\n", "could not be read"},
		"an instruction unknown": {"FROM debian\nEXPOSED 3000\n", "could not be read"},
		"an empty file":          {"", "could not be read"},
	} {
		port, _, err := dockerfilePort([]byte(c.dockerfile))
		e := classify(err)
		if err == nil || e.Code != "usage" || !strings.Contains(e.Message+" "+e.Hint, c.says) {
			t.Errorf("%s: port %d, %+v; want a usage error that says %q", name, port, e, c.says)
		}
	}
	// what to do is said: the one-port message names the way out for a
	// port that is only the bog's own
	_, _, err := dockerfilePort([]byte("FROM debian\nEXPOSE 3000 8080\n"))
	if e := classify(err); !strings.Contains(e.Hint, "127.0.0.1") {
		t.Errorf("more than one port: the hint does not say what to do: %q", e.Hint)
	}
}
