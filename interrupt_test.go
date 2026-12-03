package main

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"

	"github.com/flowercomputers/flop/api"
)

// interruptFlop runs the binary in the directory the test is in, sends it a
// ctrl-c (SIGINT) once ready has been closed, and returns what it printed on
// stderr and how it ended
func interruptFlop(t *testing.T, spade string, ready <-chan struct{}, args ...string) (string, syscall.WaitStatus) {
	t.Helper()
	cmd := exec.Command(flopBinary(t), args...)
	cmd.Env = append(os.Environ(), "XDG_CONFIG_HOME="+t.TempDir(), "FLOP_API_BASE_URL="+spade,
		"FLOP_TOKEN=fp_test", "FLOP_ORGANIZATION_ID=flower", "FLOP_OUTPUT=", "FLOP_NO_UPDATE_CHECK=1")
	var errs bytes.Buffer
	cmd.Stderr = &errs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ready:
	case <-time.After(20 * time.Second):
		cmd.Process.Kill()
		t.Fatalf("flop %s never got as far as waiting:\n%s", strings.Join(args, " "), errs.String())
	}
	time.Sleep(100 * time.Millisecond) // past the request that made it ready, into the wait
	if err := cmd.Process.Signal(os.Interrupt); err != nil {
		t.Fatal(err)
	}
	cmd.Wait()
	return errs.String(), cmd.ProcessState.Sys().(syscall.WaitStatus)
}

// A ctrl-c while flop waits says what carries on at Flower and how to follow
// it, and flop still ends as a program ctrl-c ended: of the signal, which a
// shell reports as status 130.
func TestACtrlCWhileWaitingSaysWhatCarriesOn(t *testing.T) {
	asked := make(chan struct{})
	n := 0
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// a deployment that never gets healthy; the second time it is asked
		// for, flop is waiting on it
		if n++; n == 2 {
			close(asked)
		}
		json.NewEncoder(w).Encode(api.ListDeploymentsResponse{Deployments: []api.Deployment{
			{ID: "d1", Bog: "search", Generation: 2, DesiredState: api.DesiredRunning}}})
	}))
	defer srv.Close()

	said, ended := interruptFlop(t, srv.URL, asked, "bog", "wait", "--bog", "search")
	if !ended.Signaled() || ended.Signal() != syscall.SIGINT {
		t.Fatalf("ended %v, not of the interrupt:\n%s", ended, said)
	}
	for _, want := range []string{"stopped waiting: search carries on at Flower, towards generation 2\n",
		"follow it with `flop bog wait --bog search`, or see it with `flop bog status --bog search`\n"} {
		if !strings.Contains(said, want) {
			t.Fatalf("lacks %q:\n%s", want, said)
		}
	}
	if strings.Contains(said, "error:") || strings.Contains(said, "ctrl-c stops") {
		t.Fatalf("an interrupt is not an error, and a pipe is not told about ctrl-c:\n%s", said)
	}

	// with --json it is the error any failure is, on stderr's last line
	asked, n = make(chan struct{}), 0
	said, ended = interruptFlop(t, srv.URL, asked, "bog", "wait", "--bog", "search", "--json")
	lines := strings.Split(strings.TrimSpace(said), "\n")
	var e struct{ Error cliError }
	if err := json.Unmarshal([]byte(lines[len(lines)-1]), &e); err != nil || e.Error.Code != "interrupted" ||
		!strings.Contains(e.Error.Message, "search carries on at Flower") || !strings.Contains(e.Error.Hint, "flop bog wait --bog search") ||
		!ended.Signaled() || e.Error.exit() != 130 {
		t.Fatalf("with --json (%v, ended %v): %+v\n%s", err, ended, e.Error, said)
	}
}

// A build is the exception: Flower builds while flop is connected, and a
// ctrl-c cancels it. The message says so, and that nothing was deployed.
func TestACtrlCDuringABuildSaysItIsCancelled(t *testing.T) {
	root := project(t)
	writeFile(t, filepath.Join(root, "Dockerfile"), "FROM scratch\nCMD [\"/notes\"]\n")
	building := make(chan struct{})
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/v1/builds" {
			http.NotFound(w, r)
			return
		}
		w.Header().Set(api.HeaderBuildID, "build-1")
		w.WriteHeader(http.StatusOK)
		w.(http.Flusher).Flush()
		close(building)
		<-r.Context().Done() // the build runs until flop goes
	}))
	defer srv.Close()

	said, ended := interruptFlop(t, srv.URL, building, "bog", "deploy")
	if !ended.Signaled() || !strings.Contains(said, "stopped: the build is cancelled, and nothing was deployed\n") ||
		!strings.Contains(said, "a bog that was running still runs what it ran") {
		t.Fatalf("ended %v:\n%s", ended, said)
	}
}

// Each wait sets what a ctrl-c would say while it waits, and takes it away
// when it is done.
func TestEachWaitSaysWhatACtrlCLeaves(t *testing.T) {
	during := func(wait func()) *cliError {
		t.Helper()
		done := make(chan struct{})
		go func() { wait(); close(done) }()
		var seen *cliError
		for seen == nil {
			select {
			case <-done:
				t.Fatal("the wait ended without ever saying what a ctrl-c leaves")
			case <-time.After(time.Millisecond):
				seen = interrupted.Load()
			}
		}
		<-done
		if left := interrupted.Load(); left != nil {
			t.Fatalf("left behind after the wait: %+v", left)
		}
		return seen
	}

	s, client := newSizingSpade(t)
	o, _, _ := testUI("", false, false)
	e := during(func() { resize(context.Background(), o, client, s.d, "large", false, 5*time.Second) })
	if e.Code != "interrupted" || e.Message != "stopped waiting: search is still moving to large at Flower" || e.Hint != followWith("search") {
		t.Fatalf("resize: %+v", e)
	}

	s, client = newSizingSpade(t)
	b, err := client.GetBog(context.Background(), "search")
	if err != nil {
		t.Fatal(err)
	}
	e = during(func() { grow(context.Background(), o, client, b, 30, false, 5*time.Second) })
	if e.Message != "stopped waiting: the data of search is still growing to 30 GB at Flower" || !strings.Contains(e.Hint, "`flop bog status --bog search`") {
		t.Fatalf("grow: %+v", e)
	}
	_ = s
}

// A person watching is told what a ctrl-c would do before they try it; a
// script's log is not.
func TestAWaitSaysWhatCtrlCDoesToAPerson(t *testing.T) {
	o, _, errs := testUI("", false, false)
	o.errTTY = true
	done := o.waitingFor("ctrl-c stops flop waiting, not the move", "m", "h")
	done()
	if errs.String() != "  ctrl-c stops flop waiting, not the move\n" {
		t.Fatalf("at a terminal: %q", errs)
	}
	for _, o := range []*ui{{err: &bytes.Buffer{}}, {err: &bytes.Buffer{}, errTTY: true, json: true}} {
		o.waitingFor("ctrl-c stops flop waiting, not the move", "m", "h")()
		if said := o.err.(*bytes.Buffer).String(); said != "" {
			t.Fatalf("to a pipe, or with --json: %q", said)
		}
	}
}

// A wait's statuses come once each, after the time since the wait began.
func TestProgressSaysEachStatusOnceWithItsTime(t *testing.T) {
	var out bytes.Buffer
	p := newProgress(&out)
	p.say("launching its box")
	p.say("launching its box")
	p.began = p.began.Add(-41 * time.Second)
	p.say("box i-1 is booting")
	p.print("Running and healthy at generation %d", 2)
	p.end()
	if want := "  0:00  launching its box\n  0:41  box i-1 is booting\nRunning and healthy at generation 2\n"; out.String() != want {
		t.Fatalf("got %q, want %q", out.String(), want)
	}
	for d, want := range map[time.Duration]string{7 * time.Second: "0:07", 232 * time.Second: "3:52", 3730 * time.Second: "1:02:10"} {
		if got := clock(d); got != want {
			t.Errorf("clock(%s) = %s, want %s", d, got, want)
		}
	}
}
