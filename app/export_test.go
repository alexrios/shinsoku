package app

import (
	"context"
	"io"

	"github.com/versatile-sh/shinsoku/core/sched"
	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/tui/term"
)

// RunInTerminal runs g under the interactive view on env.Terminal.
func RunInTerminal(ctx context.Context, env Env, s sched.Scheduler, g port.Gate) sched.Result {
	return runInTerminal(ctx, env, s, g, sched.Options{Jobs: 2}, nil, &lockedWriter{w: io.Discard}, io.Discard, term.Config{})
}
