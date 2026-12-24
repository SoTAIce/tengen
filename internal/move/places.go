package move

import (
	"os"
	"path/filepath"
)

// Place is a folder that takes much room and can be moved.
type Place struct {
	Name string `json:"name"` // of its folder in the new location
	Path string `json:"path"`
	Real string `json:"real"` // where it is now
	Size int64  `json:"size"`
	Own  bool   `json:"own"` // it belongs to Narwhal and not to one of the CLIs
}

// Places lists the folder of Narwhal, and those in which the CLIs keep what was
// said. Those that do not exist are left out.
func Places(home string) (out []Place) {
	user, _ := os.UserHomeDir()
	dir := func(env, name string) string {
		if d := os.Getenv(env); d != "" {
			return d
		}
		return filepath.Join(user, name)
	}
	agy := filepath.Join(user, ".gemini")
	if d := os.Getenv("GEMINI_CLI_HOME"); d != "" {
		agy = filepath.Join(d, ".gemini")
	}
	agy = filepath.Join(agy, "antigravity-cli")
	for _, p := range []Place{
		{Name: "narwhal", Path: home, Own: true},
		{Name: "claude-projects", Path: filepath.Join(dir("CLAUDE_CONFIG_DIR", ".claude"), "projects")},
		{Name: "codex-sessions", Path: filepath.Join(dir("CODEX_HOME", ".codex"), "sessions")},
		{Name: "antigravity-brain", Path: filepath.Join(agy, "brain")},
		{Name: "antigravity-conversations", Path: filepath.Join(agy, "conversations")},
	} {
		real, err := filepath.EvalSymlinks(p.Path)
		if err != nil {
			continue
		}
		p.Real = real
		out = append(out, p)
	}
	return
}
