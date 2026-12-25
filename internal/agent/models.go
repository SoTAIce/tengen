package agent

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

// Model is one that an agent can use.
type Model struct {
	ID   string `json:"id"`
	Name string `json:"name"`
	// About is what its maker says it is for, and what it costs, if the CLI tells.
	About string `json:"about,omitempty"`
}

// What the CLIs offered when this was written, for the time before they have
// been asked, or cannot say because nobody has signed in.
var knownModels = map[string][]Model{
	"claude": {{ID: "claude-opus-5-6", Name: "Opus 5.6"}, {ID: "claude-sonnet-5-6", Name: "Sonnet 5.6"}, {ID: "claude-haiku-5-5", Name: "Haiku 5.5"}, {ID: "claude-fable-5-2", Name: "Fable 5.2"}},
	"codex": {{ID: "gpt-6.3-astra", Name: "GPT-6.3-Astra"}, {ID: "gpt-6.2-sol", Name: "GPT-6.2-Sol"}, {ID: "gpt-6.2-astra", Name: "GPT-6.2-Astra"}, {ID: "gpt-6.1-terra", Name: "GPT-6.1 Terra"},
		{ID: "gpt-6-luna", Name: "GPT-6-Luna"}},
	"antigravity": {{ID: "gemini-4-neon-high", Name: "Gemini 4 Neon (High)"}, {ID: "gemini-4-neon-medium", Name: "Gemini 4 Neon (Medium)"},
		{ID: "gemini-helium-high", Name: "Gemini Helium (High)"}, {ID: "gemini-helium-medium", Name: "Gemini Helium (Medium)"}},
}

// Claude Code lists only the newest of each kind, but runs these as well.
var olderModels = map[string][]Model{
	"claude": {{ID: "claude-opus-5-5", Name: "Opus 5.5"}, {ID: "claude-sonnet-5-5", Name: "Sonnet 5.5"}, {ID: "claude-fable-5-1", Name: "Fable 5.1"}},
}

// Models lists what an agent can use.
func (r *Registry) Models(id string) []Model {
	r.mu.Lock()
	list := r.models[id]
	r.mu.Unlock()
	if len(list) == 0 {
		list = knownModels[id]
	}
	out, seen := []Model{}, map[string]bool{}
	add := func(m Model) {
		if m.ID != "" && !seen[m.ID] {
			seen[m.ID] = true
			out = append(out, m)
		}
	}
	for _, m := range r.defs[id].Models {
		add(Model{ID: m, Name: m})
	}
	for _, m := range list {
		add(m)
	}
	for _, m := range olderModels[id] {
		add(m)
	}
	return out
}

func (r *Registry) modelsFile() string { return filepath.Join(r.home, "models.json") }

func (r *Registry) loadModels() {
	raw, _ := os.ReadFile(r.modelsFile())
	json.Unmarshal(raw, &r.models)
	if r.models == nil {
		r.models = map[string][]Model{}
	}
	raw, _ = os.ReadFile(r.defaultsFile())
	json.Unmarshal(raw, &r.defaults)
	if r.defaults == nil {
		r.defaults = map[string]string{}
	}
}

func (r *Registry) defaultsFile() string { return filepath.Join(r.home, "defaults.json") }

// Asking again sooner than this would tell nothing new.
const askEvery = 30 * time.Second

// AskAgain lets the next RefreshModels ask at once, after an installation.
func (r *Registry) AskAgain() {
	r.mu.Lock()
	r.asked = time.Time{}
	r.mu.Unlock()
}

// RefreshModels asks the installed CLIs what they offer to this user. None of
// this sends a request to a model. It reports whether anything changed.
func (r *Registry) RefreshModels(ctx context.Context) (changed bool) {
	r.mu.Lock()
	if time.Since(r.asked) < askEvery {
		r.mu.Unlock()
		return false
	}
	r.asked = time.Now()
	r.mu.Unlock()
	ctx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for id, list := range listers {
		argv := r.find(id)
		if argv == nil || r.defs[id].Command != builtin[id].Command {
			continue
		}
		wg.Go(func() {
			cmd := exec.CommandContext(ctx, argv[0], append(argv[1:len(argv):len(argv)], list.args...)...)
			cmd.Dir, cmd.Stdin = r.home, strings.NewReader(list.input)
			if env, err := r.WithAccount(os.Environ(), id, r.Account(id)); err == nil {
				cmd.Env = env // accounts can have different models
			}
			cmd.WaitDelay = time.Second
			out, _ := output(cmd)
			models := list.parse(out)
			def := r.askDefault(ctx, id, argv, cmd.Env, out, models)
			if ctx.Err() != nil {
				return // what was cut short tells nothing
			}
			r.mu.Lock()
			defer r.mu.Unlock()
			if r.defaults[id] != def {
				r.defaults[id], changed = def, true
			}
			if len(models) == 0 {
				return
			}
			before, _ := json.Marshal(r.models[id])
			after, _ := json.Marshal(models)
			if !bytes.Equal(before, after) {
				r.models[id], changed = models, true
			}
		})
	}
	wg.Wait()
	if changed {
		r.mu.Lock()
		raw, _ := json.MarshalIndent(r.models, "", "  ")
		usual, _ := json.MarshalIndent(r.defaults, "", "  ")
		r.mu.Unlock()
		os.WriteFile(r.modelsFile(), raw, 0o600)
		os.WriteFile(r.defaultsFile(), usual, 0o600)
	}
	return changed
}

type lister struct {
	args  []string
	input string
	parse func([]byte) []Model
}

var listers = map[string]lister{
	"claude": {[]string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose"},
		`{"type":"control_request","request_id":"1","request":{"subtype":"initialize"}}` + "\n", claudeModels},
	"codex":       {[]string{"debug", "models"}, "", codexModels},
	"antigravity": {[]string{"models"}, "", antigravityModels},
}

// "Opus 5.6 · For complex work · $4/$20 per Mtok"
var claudeName = regexp.MustCompile(`^[A-Z][a-z]+ [0-9][0-9.]*`)

// "Use the default model (currently Opus 5.6) · $4/$20 per Mtok"
var claudeCurrent = regexp.MustCompile(`(Opus|Sonnet|Haiku|Fable) [0-9][0-9.]*`)

func claudeModels(out []byte) (list []Model) {
	in := bufio.NewScanner(bytes.NewReader(out))
	in.Buffer(nil, 8<<20)
	var usual Model // the default can be one that is not in the list itself
	for in.Scan() {
		var l struct {
			Response struct {
				Response struct {
					Models []struct{ Value, ResolvedModel, DisplayName, Description string }
				}
			}
		}
		json.Unmarshal(in.Bytes(), &l)
		for _, m := range l.Response.Response.Models {
			if m.Value == "default" {
				_, price, _ := strings.Cut(m.Description, "·")
				usual = Model{m.ResolvedModel, claudeCurrent.FindString(m.Description), strings.TrimSpace(price)}
				continue
			}
			id, name := m.ResolvedModel, claudeName.FindString(m.Description)
			_, about, _ := strings.Cut(m.Description, "·")
			if id == "" {
				id = m.Value
			}
			if name == "" {
				name = m.DisplayName
			}
			list = append(list, Model{id, name, strings.TrimSpace(about)})
		}
	}
	if usual.ID != "" && usual.Name != "" && !slices.ContainsFunc(list, func(m Model) bool { return m.ID == usual.ID }) {
		list = append(list, usual)
	}
	return
}

func codexModels(out []byte) (list []Model) {
	var d struct {
		Models []struct {
			Slug, Visibility string
			Name             string `json:"display_name"`
			Description      string
		}
	}
	json.Unmarshal(out, &d)
	for _, m := range d.Models {
		if m.Visibility == "list" {
			list = append(list, Model{m.Slug, m.Name, m.Description})
		}
	}
	return
}

func antigravityModels(out []byte) (list []Model) {
	for _, line := range strings.Split(string(out), "\n") {
		id, name, ok := strings.Cut(strings.TrimSpace(line), "\t")
		if id, name = strings.TrimSpace(id), strings.TrimSpace(name); ok && modelName.MatchString(id) && name != "" {
			list = append(list, Model{ID: id, Name: name})
		}
	}
	return
}
