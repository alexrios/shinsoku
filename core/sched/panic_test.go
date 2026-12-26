package sched_test

import (
	"context"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/versatile-sh/shinsoku/core/sched"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

type panicOn struct{ started, finished string }

func (p panicOn) Started(s port.Step) {
	if s.ID == p.started {
		panic("observer broke")
	}
}

func (p panicOn) Finished(r schema.StepRun) {
	if r.ID == p.finished {
		panic("observer broke")
	}
}

func brokenStep() port.Outcome { panic("step broke") }

func brokenClock() time.Time { panic("clock broke") }

func panicOf(run func()) (p any) {
	defer func() { p = recover() }()
	run()
	return nil
}

func TestAPanicCancelsTheRunningStepsAndComesFromExecuteWithItsStack(t *testing.T) {
	for _, c := range []struct {
		name     string
		observer sched.Observer
		steps    []port.Step
		value    string
		frame    string
	}{
		{"step", nil, []port.Step{step("slow"), step("broken")}, "step broke", "brokenStep"},
		{"observer hears a start", panicOn{started: "next"}, []port.Step{step("slow"), step("next")}, "observer broke", "panicOn.Started"},
		{"observer hears an end", panicOn{finished: "quick"}, []port.Step{step("slow"), step("quick")}, "observer broke", "panicOn.Finished"},
	} {
		t.Run(c.name, func(t *testing.T) {
			running := make(chan struct{})
			var ended atomic.Bool
			s := sched.Scheduler{Now: clock(), Observer: c.observer, Run: func(ctx context.Context, st port.Step) port.Outcome {
				switch st.ID {
				case "slow":
					close(running)
					<-ctx.Done()
					time.Sleep(20 * time.Millisecond)
					ended.Store(true)
				case "broken":
					<-running
					return brokenStep()
				}
				return port.Outcome{Status: schema.StatusPassed}
			}}
			got := panicOf(func() { s.Execute(t.Context(), port.Gate{Steps: c.steps}, sched.Options{Jobs: 2}) })
			p, ok := got.(*sched.PanicError)
			if !ok || p.Value != c.value {
				t.Fatalf("panic %v, want a *sched.PanicError of %q", got, c.value)
			}
			if !strings.Contains(string(p.Stack), c.frame) || !strings.Contains(p.Error(), c.value) || !strings.Contains(p.Error(), c.frame) {
				t.Fatalf("the panic lost the frame %s that raised it: %v", c.frame, p)
			}
			if !ended.Load() {
				t.Fatal("Execute panicked before the running step ended")
			}
		})
	}
}

func TestAPanickingClockComesFromExecuteWithItsStack(t *testing.T) {
	p, ok := panicOf(func() {
		sched.Scheduler{Now: brokenClock}.Execute(t.Context(), port.Gate{}, sched.Options{})
	}).(*sched.PanicError)
	if !ok || p.Value != "clock broke" || !strings.Contains(string(p.Stack), "brokenClock") {
		t.Fatalf("panic %v, want the clock's with its stack", p)
	}
}
