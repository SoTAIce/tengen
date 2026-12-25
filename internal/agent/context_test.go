package agent

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindow(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CLAUDE_CONFIG_DIR", dir)
	t.Setenv("CLAUDE_CODE_DISABLE_1M_CONTEXT", "")
	r := &Registry{}
	check := func(model string, room, at int) {
		t.Helper()
		if a, b := r.Window("claude", model, ""); a != room || b != at {
			t.Errorf("%s: %d %d, want %d %d", model, a, b, room, at)
		}
	}
	const M = 1_000_000
	check("claude-opus-5-6", M, 400_000)
	check("claude-opus-4-7-20260416", M, 400_000)
	check("claude-opus-4-6", 200_000, 200_000)
	check("claude-opus-4-20250514", 200_000, 200_000)
	check("claude-opus-4-6[1m]", M, M)
	check("claude-sonnet-5", M, 400_000)
	check("claude-sonnet-4-6", 200_000, 200_000)
	check("claude-haiku-5-5", M, 400_000)
	check("claude-haiku-4-5-20251001", 200_000, 200_000)
	check("claude-fable-5-2", M, 400_000)
	check("opus", M, 400_000)
	check("something-else", 200_000, 200_000)
	os.WriteFile(filepath.Join(dir, "settings.json"), []byte(`{"autoCompactWindow":300000,"modelSettings":{"claude-opus-5-6":{"autoCompactWindow":2000000}}}`), 0o600)
	check("claude-opus-5-6", M, M)
	check("claude-sonnet-5-6", M, 300_000)
	t.Setenv("CLAUDE_CODE_DISABLE_1M_CONTEXT", "1")
	check("claude-sonnet-5-6", 200_000, 200_000)
	if a, b := r.Window("codex", "gpt-5", ""); a != 0 || b != 0 {
		t.Error(a, b)
	}
}
