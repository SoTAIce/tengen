package server

import (
	"context"
	"errors"
	"strings"
	"testing"
)

// Everyone who asks shares one installation, and one who leaves does not end it.
func TestInstallIsShared(t *testing.T) {
	e := setup(t)
	j := &job{more: make(chan struct{})}
	e.hub.jobs["x"] = j
	if e.hub.Presence().Busy != 1 {
		t.Error("the app would quit during an installation")
	}
	type end struct {
		text string
		err  error
	}
	ask := func(ctx context.Context) chan end {
		out := make(chan end, 1)
		go func() {
			var b strings.Builder
			err := e.hub.Install(ctx, "x", &b)
			out <- end{b.String(), err}
		}()
		return out
	}
	ctx, leave := context.WithCancel(t.Context())
	first := ask(ctx)
	j.Write([]byte("one "))
	leave()
	if got := <-first; !errors.Is(got.err, context.Canceled) {
		t.Errorf("%+v", got)
	}
	second := ask(t.Context())
	j.Write([]byte("two"))
	j.add(nil, true, errors.New("no space"))
	if got := <-second; got.text != "one two" || got.err == nil || got.err.Error() != "no space" {
		t.Errorf("%+v", got)
	}
	delete(e.hub.jobs, "x")
	if err := e.hub.Install(t.Context(), "nope", &strings.Builder{}); err == nil || len(e.hub.jobs) != 0 {
		t.Error("an unknown agent was installed, or its job was kept")
	}
}
