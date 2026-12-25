package result

import (
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"sort"
	"strconv"
	"strings"
	"time"
)

var uuid = regexp.MustCompile(`^[0-9a-fA-F-]{8,64}$`)

// readAntigravity reads a conversation of Antigravity CLI. Tengen is told its
// id, because the files do not say which folder they are about. first is the
// number of the first step in its own files, or -1 if there is none.
func readAntigravity(session string, forks []Fork) (turns []Turn, first int, err error) {
	turns, first, err = readSteps(session)
	i := slices.IndexFunc(forks, func(f Fork) bool { return f.Session == session })
	if err != nil || first == 0 || i < 0 {
		return turns, first, err
	}
	f := forks[i]
	before, start, err := readAntigravity(f.From, slices.Delete(slices.Clone(forks), i, i+1)) // each once, whatever they say
	if err != nil {
		return nil, first, err
	}
	end := f.Before
	if first > 0 && (end == 0 || first < end) {
		end = first
	}
	before = slices.DeleteFunc(before, func(t Turn) bool {
		n, err := strconv.Atoi(t.ID)
		return t.Gone || end > 0 && (err != nil || n >= end)
	})
	return append(before, turns...), start, nil
}

func readSteps(session string) (turns []Turn, first int, err error) {
	first = -1
	antigravity := func(next lines) ([]Turn, error) { return antigravity(next, &first) }
	if !uuid.MatchString(session) {
		return nil, first, nil
	}
	logs := filepath.Join(geminiDir(), "antigravity-cli", "brain", session, ".system_generated", "logs")
	// The full transcript has long texts uncut. Long conversations come in parts.
	for _, kind := range []string{"transcript_full", "transcript"} {
		if turns, err := parseFile(filepath.Join(logs, kind+".jsonl"), antigravity); err == nil {
			return turns, first, nil
		} else if !os.IsNotExist(err) {
			return nil, first, err
		}
		parts, _ := filepath.Glob(filepath.Join(logs, "chunks", kind, "*.jsonl"))
		if len(parts) > 0 {
			sort.Slice(parts, func(i, j int) bool { return partNo(parts[i]) < partNo(parts[j]) })
			turns, err := parseParts(parts, antigravity)
			return turns, first, err
		}
	}
	return nil, first, nil
}

var digits = regexp.MustCompile(`\d+`)

func partNo(path string) int {
	n, _ := strconv.Atoi(digits.FindString(filepath.Base(path)))
	return n
}

func parseParts(paths []string, parse parser) ([]Turn, error) {
	var in []io.Reader
	for _, p := range paths {
		f, err := os.Open(p)
		if err != nil {
			return nil, err
		}
		defer f.Close()
		in = append(in, f)
	}
	return parseReader(io.MultiReader(in...), parse)
}

func antigravity(next lines, first *int) ([]Turn, error) {
	var t talk
	var open []Call  // commands without a result yet
	between := false // two steps, so there has to be more
	err := each(next, func(l struct {
		Source, Type, Content, Model string
		Step                         *int      `json:"step_index"`
		CreatedAt                    time.Time `json:"created_at"`
		ToolCalls                    []struct {
			Name string
			Args map[string]any
		} `json:"tool_calls"`
	}) {
		t.now, open = l.CreatedAt, nil
		id := ""
		if l.Step != nil {
			if id = strconv.Itoa(*l.Step); *first < 0 {
				*first = *l.Step
			}
		}
		switch {
		case strings.HasPrefix(l.Source, "USER") && (l.Type == "USER_INPUT" || l.Type == "REQUEST"):
			said := strings.TrimSpace(userRequest(l.Content))
			if rest, ok := strings.CutPrefix(said, "/compact"); ok && (rest == "" || strings.TrimSpace(rest) != rest) {
				said = rest // which is what it goes on with
			}
			for i := range t.turns { // the user went back, so the steps are counted from there again
				if n, err := strconv.Atoi(t.turns[i].ID); err == nil && l.Step != nil && n >= *l.Step {
					t.turns[i].Gone = true
				}
			}
			if t.ask(id, said, l.CreatedAt); strings.TrimSpace(said) != "" {
				between = false
			}
		case l.Type == "CHECKPOINT":
			t.compacted(0)
		case l.Type == "ERROR_MESSAGE":
			t.fail(l.Content, false)
		case l.Source == "MODEL" && l.Type != "PLANNER_RESPONSE": // the result of a tool
			between = true
		case l.Source == "MODEL" && l.Type == "PLANNER_RESPONSE":
			t.answer(l.Content, false)
			t.seen(l.CreatedAt, l.Model[strings.LastIndex(l.Model, "/")+1:])
			between = len(l.ToolCalls) > 0
			for _, c := range l.ToolCalls {
				if c.Name == "update_steps" || c.Name == "manage_task" || c.Name == "ask_question" {
					continue
				}
				for k, v := range c.Args { // each argument is written as JSON in a string
					if s, ok := v.(string); ok {
						var plain string
						if json.Unmarshal([]byte(s), &plain) == nil {
							c.Args[k] = plain
						}
					}
				}
				args, _ := json.Marshal(c.Args)
				if s, ok := c.Args["CommandLine"].(string); ok {
					why, _ := c.Args["toolSummary"].(string)
					open = append(open, Call{s, why})
				}
				t.step(describe(c.Name, args))
			}
		}
	})
	if n := len(t.turns); n > 0 {
		t.turns[n-1].Open, t.turns[n-1].Unfinished = open, len(open) > 0 || between && t.turns[n-1].Answer != ""
	}
	return t.end(), err
}

// userRequest takes what the user wrote out of what the CLI added to it.
func userRequest(s string) string {
	_, after, ok := strings.Cut(s, "<USER_REQUEST>")
	if !ok {
		return s
	}
	if i := strings.LastIndex(after, "</USER_REQUEST>"); i >= 0 {
		after = after[:i]
	}
	return after
}
