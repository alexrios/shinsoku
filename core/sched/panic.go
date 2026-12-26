package sched

import (
	"fmt"
	"runtime/debug"
)

// PanicError is what Execute panics with, once its running steps were cancelled and ended, when a step, the observer or the
// clock panicked: the first value raised and the stack that raised it.
type PanicError struct {
	Value any
	Stack []byte
}

// Error prints the value and its stack, so a crash shows where it began.
func (p *PanicError) Error() string { return fmt.Sprintf("%v\n\n%s", p.Value, p.Stack) }

// Caught wraps a recovered value with the current stack, or returns it when it is a *PanicError already.
// Call it in the deferred function that recovered.
func Caught(v any) *PanicError {
	if p, ok := v.(*PanicError); ok {
		return p
	}
	return &PanicError{Value: v, Stack: debug.Stack()}
}
