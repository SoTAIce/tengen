package agent

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"maps"
	"narwhal/internal/sys"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"time"
)

// Usage is what an account has used of its plan, as its CLI tells it.
type Usage struct {
	SignedIn bool      `json:"signedIn"`
	Email    string    `json:"email,omitempty"`
	Plan     string    `json:"plan,omitempty"`
	Windows  []Window  `json:"windows"`
	Error    string    `json:"error,omitempty"` // the numbers above are older then
	At       time.Time `json:"at"`
}

// Window is one limit. Minutes says how long it is, if that is known.
type Window struct {
	Name    string    `json:"name,omitempty"` // of the models it is for, if not for all
	Minutes int       `json:"minutes,omitempty"`
	Used    float64   `json:"used"` // percent
	Resets  time.Time `json:"resets,omitzero"`
}

const (
	fiveHours = 5 * 60
	oneWeek   = 7 * 24 * 60
)

type usageReader struct {
	args  []string
	lines []string // sent to it
	done  func([]byte) bool
	parse func([]byte) (Usage, error)
}

// has returns a function that looks for an answer with this id.
func hasID(ids ...string) func([]byte) bool {
	missing := map[string]bool{}
	for _, id := range ids {
		missing[id] = true
	}
	return func(line []byte) bool {
		var l struct {
			ID       json.RawMessage
			Response struct {
				ID string `json:"request_id"`
			}
		}
		json.Unmarshal(line, &l)
		delete(missing, strings.Trim(string(l.ID), `"`))
		delete(missing, l.Response.ID)
		return len(missing) == 0
	}
}

func usageReaders() map[string]usageReader {
	return map[string]usageReader{
		"claude": {[]string{"-p", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose"}, []string{
			`{"type":"control_request","request_id":"who","request":{"subtype":"initialize"}}`,
			`{"type":"control_request","request_id":"usage","request":{"subtype":"get_usage","skip_behaviors":true}}`,
		}, hasID("who", "usage"), claudeUsage},
		"codex": {[]string{"app-server"}, []string{
			`{"id":1,"method":"initialize","params":{"clientInfo":{"name":"narwhal","title":"Narwhal","version":"1"}}}`,
			`{"method":"initialized"}`,
			`{"id":2,"method":"account/read","params":{}}`,
			`{"id":3,"method":"account/rateLimits/read"}`,
		}, hasID("2", "3"), codexUsage},
		"antigravity": {[]string{"usage", "--json"}, nil, nil, antigravityUsage},
	}
}

// RefreshUsage asks the installed CLIs about every account. This sends nothing
// to a model. It reports whether anything changed.
func (r *Registry) RefreshUsage(ctx context.Context) bool {
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for id := range usageReaders() {
		if r.find(id) == nil || r.defs[id].Command != builtin[id].Command {
			continue
		}
		for _, a := range r.Accounts(id) {
			wg.Go(func() { r.readUsage(ctx, id, a.ID) })
		}
	}
	wg.Wait()
	return true
}

func (r *Registry) readUsage(ctx context.Context, id, account string) {
	how := usageReaders()[id]
	env, err := r.WithAccount(os.Environ(), id, account)
	if err != nil {
		return
	}
	argv := r.find(id)
	cmd := exec.CommandContext(ctx, argv[0], append(argv[1:len(argv):len(argv)], how.args...)...)
	cmd.Dir, cmd.Env, cmd.WaitDelay = r.home, env, time.Second
	out, err := converse(cmd, how)
	now, err2 := how.parse(out)
	if err2 != nil {
		now.Error = cmp.Or(strings.TrimSpace(err2.Error()), fmt.Sprint(err))
	}
	now.At = time.Now()
	if now.Windows == nil {
		now.Windows = []Window{}
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.has(id, account) {
		return // removed meanwhile
	}
	key := id + "/" + account
	if old := r.usage[key]; now.Error != "" && old != nil && old.SignedIn { // keep the last numbers
		kept := *old
		kept.Error = now.Error
		now = kept
	}
	r.usage[key] = &now
}

// output is cmd.Output for a program that must not outlive this one.
func output(cmd *exec.Cmd) ([]byte, error) {
	var out bytes.Buffer
	cmd.Stdout = &out
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	sys.Bind(cmd.Process)
	err := cmd.Wait()
	return out.Bytes(), err
}

// converse sends lines to a program and collects what it answers.
func converse(cmd *exec.Cmd, how usageReader) ([]byte, error) {
	if how.done == nil {
		var failed strings.Builder
		cmd.Stderr = &failed
		out, err := output(cmd)
		if err != nil {
			err = errors.New(strings.TrimSpace(failed.String()))
			return append(out, "\n"+failed.String()...), err
		}
		return out, nil
	}
	in, err := cmd.StdinPipe()
	if err != nil {
		return nil, err
	}
	pipe, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	sys.Bind(cmd.Process)
	io.WriteString(in, strings.Join(how.lines, "\n")+"\n")
	var out []byte
	lines := bufio.NewReader(pipe)
	for {
		line, err := lines.ReadBytes('\n')
		out = append(out, line...)
		if err != nil || how.done(line) {
			break
		}
	}
	in.Close()
	end := time.AfterFunc(2*time.Second, func() { cmd.Process.Kill() })
	go io.Copy(io.Discard, lines)
	cmd.Wait()
	end.Stop()
	return out, nil
}

func sortedKeys[T any](m map[string]T) []string { return slices.Sorted(maps.Keys(m)) }

func eachLine(out []byte, f func([]byte)) {
	for _, l := range strings.Split(string(out), "\n") {
		if l = strings.TrimSpace(l); strings.HasPrefix(l, "{") {
			f([]byte(l))
		}
	}
}

func claudeUsage(out []byte) (u Usage, err error) {
	type window struct {
		Name        string   `json:"display_name"`
		Utilization *float64 `json:"utilization"`
		Resets      string   `json:"resets_at"`
	}
	err = errors.New("no answer")
	eachLine(out, func(line []byte) {
		var l struct {
			Response struct {
				ID       string `json:"request_id"`
				Error    string
				Response struct {
					Account struct {
						Email, SubscriptionType, TokenSource, APIKeySource string
					}
					Plan   string `json:"subscription_type"`
					Limits *struct {
						FiveHour *window  `json:"five_hour"`
						SevenDay *window  `json:"seven_day"`
						Opus     *window  `json:"seven_day_opus"`
						Sonnet   *window  `json:"seven_day_sonnet"`
						Models   []window `json:"model_scoped"`
					} `json:"rate_limits"`
				}
			}
		}
		if json.Unmarshal(line, &l) != nil {
			return
		}
		x := l.Response.Response
		switch l.Response.ID {
		case "who":
			a := x.Account
			u.Email, u.Plan = a.Email, a.SubscriptionType
			u.SignedIn = a.Email != "" || a.SubscriptionType != "" || a.TokenSource != "" && a.TokenSource != "none" || a.APIKeySource != "" && a.APIKeySource != "none"
		case "usage":
			if l.Response.Error != "" {
				err = errors.New("this version of Claude Code does not tell")
				return
			}
			err = nil
			u.Plan = cmp.Or(u.Plan, x.Plan)
			if x.Limits == nil {
				return
			}
			add := func(w *window, name string, minutes int) {
				if w == nil || w.Utilization == nil {
					return
				}
				at, _ := time.Parse(time.RFC3339, w.Resets)
				u.Windows = append(u.Windows, Window{name, minutes, *w.Utilization, at})
			}
			add(x.Limits.FiveHour, "", fiveHours)
			add(x.Limits.SevenDay, "", oneWeek)
			for _, w := range x.Limits.Models {
				add(&w, w.Name, oneWeek)
			}
			if len(x.Limits.Models) == 0 {
				add(x.Limits.Opus, "Opus", oneWeek)
				add(x.Limits.Sonnet, "Sonnet", oneWeek)
			}
		}
	})
	return
}

func codexUsage(out []byte) (u Usage, err error) {
	type window struct {
		Used    float64 `json:"usedPercent"`
		Minutes int     `json:"windowDurationMins"`
		Resets  int64   `json:"resetsAt"`
	}
	type snapshot struct {
		ID        string `json:"limitId"`
		Name      string `json:"limitName"`
		Primary   *window
		Secondary *window
	}
	err = errors.New("no answer")
	eachLine(out, func(line []byte) {
		var l struct {
			ID     int
			Error  *struct{ Message string }
			Result struct {
				Account *struct{ Type, Email, PlanType string }
				Limits  *snapshot           `json:"rateLimits"`
				All     map[string]snapshot `json:"rateLimitsByLimitId"`
			}
		}
		if json.Unmarshal(line, &l) != nil {
			return
		}
		switch l.ID {
		case 2:
			if a := l.Result.Account; a != nil {
				u.SignedIn, u.Email, u.Plan = true, a.Email, a.PlanType
				if a.Type == "apiKey" {
					u.Plan = "API key"
				}
			}
		case 3:
			err = nil
			if l.Error != nil {
				if u.SignedIn && u.Plan != "API key" {
					err = errors.New(l.Error.Message)
				}
				return
			}
			add := func(s snapshot, name string) {
				for _, w := range []*window{s.Primary, s.Secondary} {
					if w != nil {
						x := Window{Name: name, Minutes: w.Minutes, Used: w.Used}
						if w.Resets > 0 {
							x.Resets = time.Unix(w.Resets, 0)
						}
						u.Windows = append(u.Windows, x)
					}
				}
			}
			main := ""
			if s := l.Result.Limits; s != nil {
				main = s.ID
				add(*s, "")
			}
			for _, id := range sortedKeys(l.Result.All) {
				if s := l.Result.All[id]; id != main && s.ID != main {
					add(s, cmp.Or(s.Name, id))
				}
			}
		}
	})
	return
}

// lastWords is what a program said in the end, if it gave no proper answer.
func lastWords(text string) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	return cmp.Or(strings.TrimPrefix(strings.TrimSpace(lines[len(lines)-1]), "Error: "), "no answer")
}

func antigravityUsage(out []byte) (u Usage, err error) {
	text := string(out)
	if strings.Contains(strings.ToLower(text), "sign in") {
		return u, nil
	}
	if strings.Contains(text, "no quota summary") {
		u.SignedIn = true
		return u, nil
	}
	err = errors.New(lastWords(text))
	eachLine(out, func(line []byte) {
		var l struct {
			Status, Error string
			Command       struct {
				Data struct {
					Email  string
					Plan   string `json:"plan_tier"`
					Groups []struct {
						Name    string
						Buckets []struct {
							Name, Window string
							Left         *float64 `json:"remaining_fraction"`
							Resets       string   `json:"reset_time"`
							Disabled     bool
						}
					}
				}
			}
		}
		if json.Unmarshal(line, &l) != nil {
			return
		}
		if l.Status != "SUCCESS" {
			if l.Error != "" {
				err = errors.New(l.Error)
			}
			return
		}
		err = nil
		d := l.Command.Data
		u.SignedIn, u.Email, u.Plan = true, d.Email, d.Plan
		for _, g := range d.Groups {
			for _, b := range g.Buckets {
				if b.Disabled || b.Left == nil {
					continue
				}
				w := Window{Name: g.Name, Used: min(100, max(0, (1-*b.Left)*100))}
				switch b.Window {
				case "5h":
					w.Minutes = fiveHours
				case "weekly":
					w.Minutes = oneWeek
				default:
					w.Name = strings.TrimSpace(g.Name + " " + b.Name)
				}
				if at, err := time.Parse(time.RFC3339, b.Resets); err == nil && at.Unix() > 0 {
					w.Resets = at
				}
				u.Windows = append(u.Windows, w)
			}
		}
	})
	return
}
