package agent

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

// StateCommand is the hidden command that Antigravity runs whenever its state
// changes, officially to draw the window title. That is how Tengen learns
// which conversation belongs to a terminal.
const StateCommand = "agy-state"

// antigravitySettings returns settings for one session, which are not saved.
// Keys that hold lists replace the user's own, so those are carried over.
func (r *Registry) antigravitySettings(repo, folder string, tools, planning bool) string {
	var own struct {
		Permissions       map[string]json.RawMessage `json:"permissions"`
		TrustedWorkspaces []string                   `json:"trustedWorkspaces"`
	}
	user, _ := os.UserHomeDir()
	raw, _ := os.ReadFile(filepath.Join(user, ".gemini", "antigravity-cli", "settings.json"))
	json.Unmarshal(raw, &own)

	self := strings.TrimSuffix(filepath.Base(r.self), ".exe")
	set := map[string]any{"agentViewOnStart": false, "altScreenMode": "never", "title": map[string]any{"command": self + " " + StateCommand}}
	rules := own.Permissions
	if rules == nil {
		rules = map[string]json.RawMessage{}
	}
	add := func(list string, more ...string) {
		var l []string
		json.Unmarshal(rules[list], &l)
		rules[list], _ = json.Marshal(append(l, more...))
		set["permissions"] = rules
	}
	if planning {
		// Its own plan mode is only a request to the model. A rule that denies
		// comes before all others.
		set["agentMode"] = ""
		add("deny", "write_file("+filepath.ToSlash(folder)+")")
	}
	if tools {
		// It takes MCP servers only from files of the user or of the project. It
		// gets the same thing as a command, which needs no approval.
		add("allow", "command("+self+" "+DelegateCommand+")", "command("+self+" "+TeamCommand+")", "read_file("+filepath.ToSlash(filepath.Join(r.home, "looks"))+")")
	}
	// It asks to trust every new folder. Each conversation has a new copy, so it
	// is asked once for each of the user's folders, like the others do.
	copies := filepath.Dir(folder)
	for _, t := range own.TrustedWorkspaces {
		if samePath(t, repo) || samePath(filepath.Dir(t), copies) {
			set["trustedWorkspaces"] = append(own.TrustedWorkspaces, folder)
			break
		}
	}
	out, _ := json.Marshal(set)
	return string(out)
}

func samePath(a, b string) bool {
	a, b = filepath.Clean(filepath.FromSlash(a)), filepath.Clean(filepath.FromSlash(b))
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
