//go:build linux || darwin

package app_test

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"testing"
	"time"
	"unsafe"

	"github.com/versatile-sh/shinsoku/app"
	"github.com/versatile-sh/shinsoku/core/sched"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

const twoSteps = `version: 1
gates:
  check:
    steps:
      - id: alpha
        run: echo alpha-out
      - id: omega
        run: %s
        needs: [alpha]
`

type screen struct {
	mu      sync.Mutex
	text    strings.Builder
	changed chan struct{}
}

func (s *screen) String() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.text.String()
}

func (s *screen) waitFor(t *testing.T, want string) {
	t.Helper()
	deadline := time.After(15 * time.Second)
	for !strings.Contains(s.String(), want) {
		select {
		case <-s.changed:
		case <-deadline:
			t.Fatalf("the terminal never showed %q; got %q", want, s.String())
		}
	}
}

func openPTY(t *testing.T) (*os.File, *os.File, *screen) {
	t.Helper()
	master, slave := openPTYPair(t)
	size := [4]uint16{30, 100}
	if _, _, e := syscall.Syscall(syscall.SYS_IOCTL, master.Fd(), syscall.TIOCSWINSZ, uintptr(unsafe.Pointer(&size))); e != 0 {
		t.Fatal(e)
	}
	scr := &screen{changed: make(chan struct{}, 1)}
	go func() {
		buf := make([]byte, 4096)
		for {
			n, err := master.Read(buf)
			scr.mu.Lock()
			scr.text.Write(buf[:n])
			scr.mu.Unlock()
			select {
			case scr.changed <- struct{}{}:
			default:
			}
			if err != nil {
				return
			}
		}
	}()
	t.Cleanup(func() {
		_ = master.Close()
		_ = slave.Close()
	})
	return master, slave, scr
}

func termEnv(t *testing.T, dir string, extra ...string) app.Env {
	t.Helper()
	var environ []string
	for _, kv := range os.Environ() {
		if !strings.HasPrefix(kv, "CI=") && !strings.HasPrefix(kv, "TERM=") {
			environ = append(environ, kv)
		}
	}
	env := newEnv(t, dir)
	env.Environ = append(append(environ, extra...), "TERM=xterm")
	env.Registry = app.DefaultRegistry(env.Environ)
	return env
}

func gateDir(t *testing.T, second string) string {
	t.Helper()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "shinsoku.yml"), []byte(fmt.Sprintf(twoSteps, second)), 0o644); err != nil {
		t.Fatal(err)
	}
	return dir
}

func latestSteps(t *testing.T, dir string) map[string]schema.Status {
	t.Helper()
	runs, err := filepath.Glob(filepath.Join(dir, ".shinsoku", "runs", "*", "report.json"))
	if err != nil || len(runs) == 0 {
		t.Fatalf("no run record in %s: %v", dir, err)
	}
	r := cli(t, newEnv(t, dir), "report", "--json")
	got := map[string]schema.Status{}
	for _, s := range runReport(t, r).Steps {
		got[s.ID] = s.Status
	}
	return got
}

func TestTUIRunsATwoStepGateOnAPseudoTerminalAndExitsZero(t *testing.T) {
	dir := gateDir(t, "echo omega-out")
	_, slave, scr := openPTY(t)
	env := termEnv(t, dir)
	env.Terminal = slave
	r := cli(t, env, "run", "--ui=tui")
	if r.code != app.ExitOK {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	scr.waitFor(t, "omega")
	if !strings.Contains(scr.String(), "\x1b[?1049h") {
		t.Fatalf("the alternate screen was never entered: %q", scr.String())
	}
	if strings.Contains(r.stdout, "start    ") || !strings.Contains(r.stdout, "PASSED in ") || r.stderr != "" {
		t.Fatalf("stdout after the view:\n%s\nstderr:\n%s", r.stdout, r.stderr)
	}
	if got := latestSteps(t, dir); got["alpha"] != schema.StatusPassed || got["omega"] != schema.StatusPassed {
		t.Fatalf("record: %v", got)
	}
}

func TestTUIKeepsTheRunsExitCodeAndRecordWhenAStepFails(t *testing.T) {
	dir := gateDir(t, "exit 3")
	master, slave, scr := openPTY(t)
	env := termEnv(t, dir)
	env.Terminal = slave
	done := make(chan result, 1)
	go func() { done <- cli(t, env, "run", "--ui=tui") }()
	scr.waitFor(t, "q quits and prints the summary")
	if _, err := master.Write([]byte("q")); err != nil {
		t.Fatal(err)
	}
	var r result
	select {
	case r = <-done:
	case <-time.After(15 * time.Second):
		t.Fatal("q did not close the view")
	}
	if r.code != 3 || !strings.Contains(r.stdout, "FAILED in ") {
		t.Fatalf("exit %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	if got := latestSteps(t, dir); got["alpha"] != schema.StatusPassed || got["omega"] != schema.StatusFailed {
		t.Fatalf("record: %v", got)
	}
}

func TestTUIOnAPipeFallsBackToStreamWithOneWarning(t *testing.T) {
	dir := gateDir(t, "echo omega-out")
	stream := cli(t, termEnv(t, dir), "run", "--ui=stream")
	piped := cli(t, termEnv(t, dir), "run", "--ui=tui")
	if piped.code != stream.code || piped.code != app.ExitOK {
		t.Fatalf("exit codes: %d vs %d", piped.code, stream.code)
	}
	want := "shinsoku: --ui=tui unavailable (stdin and stdout must both be terminals), using --ui=stream\n"
	if piped.stderr != want {
		t.Fatalf("stderr %q, want %q", piped.stderr, want)
	}
	if stream.stderr != "" || strings.Contains(piped.stdout, "\x1b") || !strings.Contains(piped.stdout, "start    alpha") || !strings.Contains(piped.stdout, "ok       omega") {
		t.Fatalf("stream:\n%s\n%s\npiped:\n%s", stream.stdout, stream.stderr, piped.stdout)
	}
}

func TestTUIIsNotOpenedWhenCIIsSetOrTheUIIsStream(t *testing.T) {
	dir := gateDir(t, "echo omega-out")
	_, slave, scr := openPTY(t)
	ci := termEnv(t, dir, "CI=true")
	ci.Terminal = slave
	r := cli(t, ci, "run")
	if r.code != app.ExitOK || r.stderr != "" || !strings.Contains(r.stdout, "start    alpha") {
		t.Fatalf("CI: %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
	plain := termEnv(t, dir)
	plain.Terminal = slave
	r = cli(t, plain, "run", "--ui=stream")
	if r.code != app.ExitOK || r.stderr != "" || !strings.Contains(r.stdout, "ok       omega") || strings.Contains(scr.String(), "\x1b[?1049h") {
		t.Fatalf("stream: %d\n%s\n%s", r.code, r.stdout, r.stderr)
	}
}

func TestUIKeyOfTheConfigurationAndTheFlagThatOverridesIt(t *testing.T) {
	dir := gateDir(t, "echo omega-out")
	cfg := filepath.Join(dir, "shinsoku.yml")
	data, err := os.ReadFile(cfg)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(cfg, append([]byte("ui: tui\n"), data...), 0o644); err != nil {
		t.Fatal(err)
	}
	quiet := cli(t, termEnv(t, dir), "run")
	if quiet.code != app.ExitOK || quiet.stderr != "" || !strings.Contains(quiet.stdout, "start    alpha") {
		t.Fatalf("a configured ui on a pipe falls back silently: %d\n%s\n%s", quiet.code, quiet.stdout, quiet.stderr)
	}
	loud := cli(t, termEnv(t, dir), "run", "--ui", "tui")
	if !strings.Contains(loud.stderr, "--ui=tui unavailable") {
		t.Fatalf("an explicit flag warns: %q", loud.stderr)
	}
	bad := cli(t, termEnv(t, dir), "run", "--ui", "web")
	if bad.code != app.ExitUsage || !strings.Contains(bad.stderr, `--ui "web"`) {
		t.Fatalf("bad value: %d %q", bad.code, bad.stderr)
	}
}

func panicOf(run func()) (p *sched.PanicError) {
	defer func() {
		if r := recover(); r != nil {
			p = sched.Caught(r)
		}
	}()
	run()
	return nil
}

func brokenView() time.Time { panic("view broke") }

func brokenStep() port.Outcome { panic("step broke") }

func TestAPanickingStepRestoresTheTerminalAndWaitsForTheOthers(t *testing.T) {
	_, slave, scr := openPTY(t)
	env := termEnv(t, t.TempDir())
	env.Terminal = slave
	running := make(chan struct{})
	var ended atomic.Bool
	s := sched.Scheduler{Now: time.Now, Run: func(ctx context.Context, st port.Step) port.Outcome {
		if st.ID == "broken" {
			<-running
			return brokenStep()
		}
		close(running)
		<-ctx.Done()
		ended.Store(true)
		return port.Outcome{Status: schema.StatusCancelled}
	}}
	p := panicOf(func() {
		app.RunInTerminal(t.Context(), env, s, port.Gate{Steps: []port.Step{{ID: "slow"}, {ID: "broken"}}})
	})
	if p == nil || p.Value != "step broke" || !strings.Contains(string(p.Stack), "brokenStep") {
		t.Fatalf("panic %v, want the step's with its stack", p)
	}
	if !ended.Load() {
		t.Fatal("the step's panic left before the other step ended")
	}
	scr.waitFor(t, "\x1b[?1049l")
}

func TestAPanickingRunRestoresTheTerminalBeforePanicking(t *testing.T) {
	_, slave, scr := openPTY(t)
	env := termEnv(t, t.TempDir())
	env.Terminal = slave
	s := sched.Scheduler{Now: func() time.Time { panic("run broke") }}
	p := panicOf(func() { app.RunInTerminal(t.Context(), env, s, port.Gate{Steps: []port.Step{{ID: "alpha"}}}) })
	if p == nil || p.Value != "run broke" {
		t.Fatalf("panic %v, want the run's panic", p)
	}
	scr.waitFor(t, "\x1b[?1049l")
}

func TestAPanickingViewCancelsTheStepsAndWaitsForThem(t *testing.T) {
	_, slave, scr := openPTY(t)
	env := termEnv(t, t.TempDir())
	env.Terminal = slave
	var running, finished atomic.Bool
	env.Now = func() time.Time {
		if running.Load() {
			return brokenView()
		}
		return time.Now()
	}
	s := sched.Scheduler{Now: time.Now, Run: func(ctx context.Context, _ port.Step) port.Outcome {
		running.Store(true)
		<-ctx.Done()
		finished.Store(true)
		return port.Outcome{Status: schema.StatusCancelled}
	}}
	p := panicOf(func() { app.RunInTerminal(t.Context(), env, s, port.Gate{Steps: []port.Step{{ID: "alpha"}}}) })
	if p == nil || p.Value != "view broke" || !strings.Contains(string(p.Stack), "brokenView") {
		t.Fatalf("panic %v, want the view's with its stack", p)
	}
	if !finished.Load() {
		t.Fatal("the view's panic left before the cancelled step ended, so its processes could outlive shinsoku")
	}
	scr.waitFor(t, "\x1b[?1049l")
}
