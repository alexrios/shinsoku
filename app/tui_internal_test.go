package app

import (
	"context"
	"testing"

	"github.com/versatile-sh/shinsoku/port"
	"github.com/versatile-sh/shinsoku/schema"
)

type brokenStore struct {
	port.Cache
	port.Artifacts
}

func (brokenStore) Stage(string, string, []port.Blob) ([]string, error) { panic("store broke") }

func TestAPanicWhileStoringFreesItsCacheWorkerForTheOtherSteps(t *testing.T) {
	spec := &cacheSpec{save: true}
	rc := &resultCache{spec: spec, keyer: &keyer{spec: spec}, store: brokenStore{}, parts: map[string]*part{"build": {key: "k"}}, slots: slotsOf(1)}
	func() {
		defer func() {
			if r := recover(); r != "store broke" {
				t.Errorf("panic %v, want the store's", r)
			}
		}()
		(&stepRunner{cache: rc}).toCache(t.Context(), port.Step{ID: "build"}, port.Invocation{}, port.Outcome{Status: schema.StatusPassed})
	}()
	if len(rc.slots) != 0 {
		t.Fatal("the panic kept its cache worker, so another step would wait for it forever")
	}
}

func TestAPanickingInterfaceCancelsTheRunAndWaitsForItBeforePanicking(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := make(chan terminalRun, 1)
	finished := make(chan struct{})
	go func() {
		<-ctx.Done()
		close(finished)
		done <- terminalRun{}
	}()
	_, uiPanic, uiErr := awaitRun(func() error { panic("interface broke") }, cancel, done)
	if uiPanic == nil || uiPanic.Value != "interface broke" || uiErr != nil {
		t.Fatalf("panic %v error %v, want the interface's panic", uiPanic, uiErr)
	}
	select {
	case <-finished:
	default:
		t.Fatal("awaitRun returned before the cancelled run finished, so its child processes could outlive shinsoku")
	}
}
