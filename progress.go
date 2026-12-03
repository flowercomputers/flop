package main

import (
	"fmt"
	"io"
	"os"
	"sync"
	"time"

	"golang.org/x/term"
)

// progress narrates a wait: each status once, after the time since the wait
// began. At a terminal a clock runs on the line below the last status, so a
// wait that has nothing new to say still shows that it is waiting, and for
// how long.
type progress struct {
	mu     sync.Mutex
	w      io.Writer
	paint  paint
	began  time.Time
	status string
	live   bool // w is a terminal: the clock runs
	drawn  bool // the clock's line is on the screen
	stop   chan struct{}
	ended  chan struct{}
}

func newProgress(w io.Writer) *progress {
	p := &progress{w: w, paint: paintOf(w), began: time.Now()}
	if c, ok := w.(colour); ok {
		w = c.Writer // the stream itself, to ask whether it is a terminal
	}
	if f, ok := w.(*os.File); ok && term.IsTerminal(int(f.Fd())) && os.Getenv("TERM") != "dumb" {
		p.live, p.stop, p.ended = true, make(chan struct{}), make(chan struct{})
		go p.run()
	}
	return p
}

func (p *progress) run() {
	defer close(p.ended)
	ticker := time.NewTicker(100 * time.Millisecond)
	defer ticker.Stop()
	for i := 0; ; i++ {
		select {
		case <-p.stop:
			return
		case <-ticker.C:
			p.mu.Lock()
			fmt.Fprintf(p.w, "\r\033[2K  %s  %s", p.paint.dim(clock(time.Since(p.began))), spinnerFrames[i%len(spinnerFrames)])
			p.drawn = true
			p.mu.Unlock()
		}
	}
}

// say is a new status: a line of its own, once
func (p *progress) say(status string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if status == p.status {
		return
	}
	p.status = status
	p.clear()
	fmt.Fprintf(p.w, "  %s  %s\n", p.paint.dim(clock(time.Since(p.began))), status)
}

// print writes a line that is not a status (the wait's outcome, a note)
func (p *progress) print(format string, args ...any) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.clear()
	fmt.Fprintf(p.w, format+"\n", args...)
}

// forget makes the next status new again, whatever it is
func (p *progress) forget() {
	p.mu.Lock()
	p.status = ""
	p.mu.Unlock()
}

// end stops the clock; what is written next starts on a clean line
func (p *progress) end() {
	if !p.live {
		return
	}
	close(p.stop)
	<-p.ended
	p.mu.Lock()
	p.clear()
	p.mu.Unlock()
}

// clear takes the clock's line off the screen (the lock is held)
func (p *progress) clear() {
	if p.drawn {
		fmt.Fprint(p.w, "\r\033[2K")
		p.drawn = false
	}
}

// clock is a duration as a wait shows it: 0:07, 3:52, 1:02:10
func clock(d time.Duration) string {
	s := int(d.Seconds())
	if s >= 3600 {
		return fmt.Sprintf("%d:%02d:%02d", s/3600, s/60%60, s%60)
	}
	return fmt.Sprintf("%d:%02d", s/60, s%60)
}
