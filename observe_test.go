package main

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/flowercomputers/flop/api"
)

func TestSparklineScalesToThePeak(t *testing.T) {
	if got := sparkline([]float64{0, 1, 2, 4}, 40); got != "▁▃▅█" {
		t.Fatalf("%q", got)
	}
	if got := sparkline([]float64{0, 0, 0}, 40); got != "▁▁▁" {
		t.Fatalf("all zero: %q", got)
	}
	if got := []rune(sparkline(make([]float64, 100), 40)); len(got) != 40 {
		t.Fatalf("width %d", len(got))
	}
}

func TestUnitsReadLikeAPerson(t *testing.T) {
	for _, c := range []struct {
		v    float64
		unit string
		want string
	}{
		{0.4234, "per_second", "0.42/s"}, {0.012, "seconds", "12 ms"}, {1.5, "seconds", "1.50 s"},
		{2 << 20, "bytes", "2.0 MB"}, {512, "bytes", "512 B"}, {0.0213, "cores", "0.021 cores"},
	} {
		if got := format(c.v, c.unit); got != c.want {
			t.Errorf("%v %s: %q, want %q", c.v, c.unit, got, c.want)
		}
	}
}

func TestFriendlyDurations(t *testing.T) {
	for in, want := range map[string]string{"30m0s": "30m", "1h0m0s": "1h", "6m0s": "6m", "15s": "15s", "1h30m0s": "1h30m", "10m0s": "10m", "20h0m0s": "20h"} {
		if got := friendlyDuration(in); got != want {
			t.Errorf("%s: %q, want %q", in, got, want)
		}
	}
}

// `flop bog logs` keeps showing new lines for a person at a terminal, and
// ends for everything else, unless a flag says otherwise.
func TestLogsFollowAtATerminalOnly(t *testing.T) {
	for _, c := range []struct {
		terminal, json, follow, noFollow, want bool
	}{
		{terminal: true, want: true},                  // a person watching
		{terminal: true, noFollow: true, want: false}, // who wants only the recent lines
		{terminal: true, json: true, want: false},     // --json is a program's, even at a terminal
		{terminal: true, json: true, follow: true, want: true},
		{terminal: false, want: false}, // a script, a pipe, a file: as it always was
		{terminal: false, follow: true, want: true},
		{terminal: false, noFollow: true, want: false},
		{terminal: false, json: true, want: false},
	} {
		got, err := followsLogs(&ui{outTTY: c.terminal, json: c.json}, c.follow, c.noFollow, false)
		if err != nil || got != c.want {
			t.Errorf("%+v: follows %v (%v)", c, got, err)
		}
	}
	if _, err := followsLogs(&ui{outTTY: true}, true, true, false); classify(err).Code != "usage" {
		t.Fatalf("both flags: %v", err)
	}
	// lines up to a time have an end, at a terminal too
	if got, err := followsLogs(&ui{outTTY: true}, false, false, true); err != nil || got {
		t.Fatalf("--until at a terminal: follows %v (%v)", got, err)
	}
	if _, err := followsLogs(&ui{outTTY: true}, true, false, true); classify(err).Code != "usage" {
		t.Fatalf("--follow with --until: %v", err)
	}
}

// Run by a script (its output a pipe), the binary prints the recent lines
// and ends, with or without --json, and never asks Flower to follow.
func TestLogsInAScriptEnd(t *testing.T) {
	followed := false
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("follow") != "" {
			followed = true
			<-r.Context().Done() // a follow never ends by itself
			return
		}
		json.NewEncoder(w).Encode(api.BogLogs{Events: []api.LogEvent{{Timestamp: time.Now(), Message: "bog-serve on :7877"}}})
	}))
	defer srv.Close()
	for _, args := range [][]string{{"bog", "logs", "--bog", "search"}, {"bog", "logs", "--bog", "search", "--json"}, {"bog", "logs", "--bog", "search", "--no-follow"}} {
		done := make(chan ran, 1)
		go func() { done <- runFlop(t, srv.URL, "", nil, args...) }()
		select {
		case r := <-done:
			if r.code != 0 || !strings.Contains(r.stdout, "bog-serve on :7877") || strings.Contains(r.stderr, "following") || followed {
				t.Fatalf("flop %s: %+v (followed: %v)", strings.Join(args, " "), r, followed)
			}
		case <-time.After(20 * time.Second):
			t.Fatalf("flop %s did not end", strings.Join(args, " "))
		}
	}
	// both flags at once is a mistake, said before anything is asked
	if r := runFlop(t, srv.URL, "", nil, "bog", "logs", "--bog", "search", "--follow", "--no-follow", "--json"); r.code != 2 {
		t.Fatalf("both flags: %+v", r)
	}
}
