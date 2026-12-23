package agent

import (
	"encoding/json"
	"strings"

	"narwhal/internal/result"
)

// An agent hands over a part of its task with the tool "delegate" of a small
// MCP server, which CLIs run outside of their sandboxes, or with a command that
// does the same.
const (
	MCPCommand      = "mcp"
	DelegateCommand = "delegate"
	TeamCommand     = "team"
)

// Waiting for the other agent can take hours.
const delegateLimit = 6 * 60 * 60 // seconds

// The server learns from these who is asking.
var mcpEnv = []string{"NARWHAL_HOME", "NARWHAL_TERMINAL_ID"}

// Delegates lists the agents that id may hand work to: other models that are
// installed and whose answers can be read.
func (r *Registry) Delegates(id string) []Info {
	out := []Info{}
	if d, ok := r.defs[id]; !ok || !d.canDelegate {
		return out
	}
	for _, a := range r.List() {
		if a.ID != id && a.Installed && result.Supported(a.ID) {
			out = append(out, a)
		}
	}
	return out
}

// Connect returns the arguments that connect a CLI with Narwhal. env holds the
// variables of the terminal it is going to run in, folder is where. With tools
// it also gets the means to delegate; planning keeps it from changing files, if
// that takes more than PlanArgs.
func (r *Registry) Connect(id string, env map[string]string, folder string, tools, planning bool) (args []string) {
	if id == "antigravity" {
		return []string{"--settings", r.antigravitySettings(env["NARWHAL_REPO_PATH"], folder, tools, planning)}
	}
	if !tools {
		return nil
	}
	type server struct {
		Command string            `json:"command"`
		Args    []string          `json:"args"`
		Env     map[string]string `json:"env"`
		Timeout int               `json:"timeout,omitempty"`
	}
	s := server{Command: r.self, Args: []string{MCPCommand}, Env: map[string]string{}}
	for _, k := range mcpEnv {
		s.Env[k] = env[k]
	}
	quote := func(v any) string { b, _ := json.Marshal(v); return string(b) }
	switch id {
	case "claude":
		s.Timeout = delegateLimit * 1000
		return []string{"--mcp-config", quote(map[string]any{"mcpServers": map[string]any{"narwhal": s}}),
			"--allowedTools", "mcp__narwhal"}
	case "codex":
		// JSON strings and lists of strings are valid TOML as well.
		var pairs []string
		for _, k := range mcpEnv {
			pairs = append(pairs, k+"="+quote(s.Env[k]))
		}
		for _, kv := range []string{"command=" + quote(s.Command), "args=" + quote(s.Args), "env={" + strings.Join(pairs, ",") + "}",
			"tool_timeout_sec=" + quote(delegateLimit), `default_tools_approval_mode="approve"`} {
			args = append(args, "-c", "mcp_servers.narwhal."+kv)
		}
		return args
	}
	return nil
}
