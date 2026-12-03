package main

import (
	"fmt"
	"os"
	"os/signal"
	"sync/atomic"
	"time"
)

// What flop waits for is Flower's work, not flop's: a deploy, a move, a grow
// carry on when flop stops. While flop waits for one, interrupted holds what
// a ctrl-c leaves behind and the command to follow it with. With nothing
// waited for it is nil, and ctrl-c ends flop as it would any program.
var interrupted atomic.Pointer[cliError]

// waitingFor sets what a ctrl-c says from here on, and returns the func that
// ends it. To a person watching, it says first what a ctrl-c would do
// (upfront), since nothing else on the screen does.
func (o *ui) waitingFor(upfront, message, hint string) (done func()) {
	if o.errTTY && !o.json {
		o.say("  %s", paintOf(o.err).dim(upfront))
	}
	prev := interrupted.Swap(&cliError{Code: "interrupted", Message: message, Hint: hint})
	return func() { interrupted.Store(prev) }
}

// followWith is the hint after a wait a ctrl-c ended: how to pick it up
func followWith(bog string) string {
	return fmt.Sprintf("follow it with `flop bog wait --bog %s`, or see it with `flop bog status --bog %s`", bog, bog)
}

// watchInterrupts makes ctrl-c say what flop was waiting for (interrupted)
// before it ends flop: as lines for a person, or with --json as the error
// any failure is. flop then dies of the signal, as it did before it said
// anything, so a shell sees the status it always saw (130) and a script that
// was interrupted stops where it would have.
func watchInterrupts(asJSON bool) {
	ch := make(chan os.Signal, 1)
	signal.Notify(ch, os.Interrupt)
	go func() {
		<-ch
		if e := interrupted.Load(); e != nil {
			if asJSON {
				printError(os.Stderr, true, e)
			} else {
				// the terminal's ^C, or a wait's clock, is on this line
				fmt.Fprintf(os.Stderr, "\n%s\n%s\n", e.Message, e.Hint)
			}
		}
		signal.Reset(os.Interrupt)
		if p, err := os.FindProcess(os.Getpid()); err == nil && p.Signal(os.Interrupt) == nil {
			time.Sleep(time.Second) // the signal ends flop before this does
		}
		os.Exit(exitCodes["interrupted"])
	}()
}
