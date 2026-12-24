package server

import (
	"encoding/json"
	"os"
	"testing"
	"time"

	"tengen/internal/result"
)

func TestTokensOfAntigravity(t *testing.T) {
	home := t.TempDir()
	k := newTokens(home)
	at := time.Now()
	say := func(total, in, cached, out int) bool {
		var u AgyUsage
		json.Unmarshal([]byte(`{"current_usage":{}}`), &u)
		u.Total, u.Now.In, u.Now.Cached, u.Now.Out = total, in, cached, out
		at = at.Add(time.Second)
		return k.report("a", u, at)
	}
	sum := func() (n result.Tokens) {
		for _, u := range k.of("a") {
			n = *(&n).Add(&u.Tokens)
		}
		return
	}
	k.restart("a", false)
	if k.report("a", AgyUsage{}, at) || say(0, 10, 90, 5) {
		t.Error("nothing was finished yet")
	}
	if !say(5, 10, 90, 5) || say(5, 10, 90, 5) || !say(12, 20, 100, 7) || say(5, 10, 90, 5) {
		t.Error("each request counts once")
	}
	if got := sum(); got != (result.Tokens{In: 30, Cached: 190, Out: 12}) {
		t.Error(got)
	}
	k = newTokens(home) // Tengen starts again, and so does the agent
	k.restart("a", true)
	say(0, 0, 0, 0)
	if !say(4, 1, 2, 4) || sum() != (result.Tokens{In: 31, Cached: 192, Out: 16}) {
		t.Error("a sum that began anew", sum())
	}
	k = newTokens(home)
	k.restart("a", true)
	if say(4, 1, 2, 4) || !say(9, 1, 1, 5) || sum() != (result.Tokens{In: 32, Cached: 193, Out: 21}) {
		t.Error("a sum that goes on", sum())
	}
	k.forget("a")
	if _, err := os.Stat(k.path("a")); err == nil || len(k.of("a")) != 0 {
		t.Error("left behind")
	}
	// It has worked before anybody counted.
	k.restart("a", true)
	if say(5000, 9, 9, 9) || !say(5007, 3, 4, 7) || sum() != (result.Tokens{In: 3, Cached: 4, Out: 7}) {
		t.Error("from before", sum())
	}
}
