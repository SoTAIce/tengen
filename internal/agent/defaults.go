package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Default is the model that an agent uses when nobody chooses one, as far as
// that is known: the user can have set it in the CLI, and else it depends on
// the plan. It is only shown. Narwhal still starts the CLI without a model.
func (r *Registry) Default(id string) string {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.defaults[id]
}

// askDefault finds out about the default of a CLI that runs with env (or that
// of this program). listed is what it has said about its models.
func (r *Registry) askDefault(ctx context.Context, id string, argv, env []string, listed []byte, models []Model) string {
	if env == nil {
		env = os.Environ()
	}
	switch id {
	case "claude":
		return claudeDefault(listed, env)
	case "codex":
		how := usageReader{lines: []string{
			`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"narwhal","title":"Narwhal","version":"1"}}}`,
			`{"method":"initialized"}`,
			`{"id":2,"method":"model/list","params":{}}`,
			`{"id":3,"method":"config/read","params":{}}`,
		}, done: hasID("2", "3")}
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		defer cancel()
		cmd := exec.CommandContext(ctx, argv[0], append(argv[1:len(argv):len(argv)], "app-server")...)
		cmd.Dir, cmd.Env, cmd.WaitDelay = r.home, env, time.Second
		out, _ := converse(cmd, how)
		return codexDefault(out)
	case "antigravity":
		// It keeps the name of what was chosen with /model, and says nothing
		// about its own default.
		var own struct{ Model string }
		home, _ := os.UserHomeDir()
		raw, _ := os.ReadFile(filepath.Join(home, ".gemini", "antigravity-cli", "settings.json"))
		json.Unmarshal(raw, &own)
		return findModel(models, own.Model)
	}
	return ""
}

// variable returns the last value of a variable in env.
func variable(env []string, name string) (value string) {
	for _, kv := range env {
		if k, v, _ := strings.Cut(kv, "="); k == name {
			value = v
		}
	}
	return
}

func claudeDefault(out []byte, env []string) string {
	dir := variable(env, "CLAUDE_CONFIG_DIR")
	if dir == "" {
		home, _ := os.UserHomeDir()
		dir = filepath.Join(home, ".claude")
	}
	var own struct {
		Model string
		Env   map[string]string
	}
	raw, _ := os.ReadFile(filepath.Join(dir, "settings.json"))
	json.Unmarshal(raw, &own)
	const name = "ANTHROPIC_MODEL"
	chosen := cmp.Or(own.Env[name], variable(env, name), own.Model, "default")
	found := ""
	eachLine(out, func(line []byte) {
		var l struct {
			Response struct {
				Response struct {
					Models []struct{ Value, ResolvedModel string }
				}
			}
		}
		json.Unmarshal(line, &l)
		for _, m := range l.Response.Response.Models {
			if m.Value == chosen {
				found = m.ResolvedModel
			}
		}
	})
	if found == "" && chosen != "default" {
		return chosen
	}
	return found
}

func codexDefault(out []byte) (id string) {
	chosen := ""
	eachLine(out, func(line []byte) {
		var l struct {
			ID     int
			Result struct {
				Data []struct {
					Model     string
					IsDefault bool
				}
				Config struct{ Model string }
			}
		}
		if json.Unmarshal(line, &l) != nil {
			return
		}
		for _, m := range l.Result.Data {
			if m.IsDefault {
				id = m.Model
			}
		}
		chosen = cmp.Or(l.Result.Config.Model, chosen)
	})
	return cmp.Or(chosen, id)
}

// findModel returns the id of the model that is meant by its id or its name,
// however that is written: "GPT-6.2-Sol", "gpt 6.2 sol".
func findModel(models []Model, name string) string {
	same := func(s string) string {
		return strings.Join(strings.Fields(strings.ReplaceAll(strings.ToLower(s), "-", " ")), " ")
	}
	for _, m := range models {
		if m.ID == name {
			return m.ID
		}
	}
	for _, m := range models {
		if name != "" && (same(m.ID) == same(name) || same(m.Name) == same(name)) {
			return m.ID
		}
	}
	return ""
}

// Named returns the agent and the model that another agent means. It may give
// the name of a model instead of its id, and even instead of the agent.
func (r *Registry) Named(name, model string) (id, modelID string) {
	id = r.ByName(name)
	if _, ok := r.defs[id]; !ok && model == "" {
		for _, other := range sortedKeys(r.defs) {
			if m := findModel(r.Models(other), strings.TrimPrefix(name, "@")); m != "" {
				return other, m
			}
		}
	}
	if m := findModel(r.Models(id), strings.TrimPrefix(model, "@")); m != "" {
		return id, m
	}
	return id, model
}
