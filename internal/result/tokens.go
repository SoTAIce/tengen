package result

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"
)

// Tokens is what models have read and written. Agents send the whole
// conversation again with every request; what the service still has of it is
// Cached, which costs a fraction and would hide everything else in a sum.
type Tokens struct {
	In     int `json:"in"` // new to the service
	Cached int `json:"cached"`
	Out    int `json:"out"` // with what it has thought
}

func (t Tokens) plus(o Tokens) Tokens { return Tokens{t.In + o.In, t.Cached + o.Cached, t.Out + o.Out} }

// Add counts o as well. a can be nil.
func (t *Tokens) Add(o *Tokens) *Tokens {
	if o == nil || *o == (Tokens{}) {
		return t
	}
	sum := *o
	if t != nil {
		sum = sum.plus(*t)
	}
	return &sum
}

// Used is what one request to a model took.
type Used struct {
	At time.Time `json:"at"`
	Tokens
}

// Request is one of which it may be known who answered it.
type Request struct {
	Used
	Model string
}

// Spread counts requests for the turns in which they were made.
func Spread(turns []Turn, list []Used) {
	var all []Request
	for _, u := range list {
		all = append(all, Request{Used: u})
	}
	spread(turns, all)
}

func spread(turns []Turn, list []Request) {
	for _, u := range list {
		at := 0
		for i := range turns {
			if !turns[i].Start.After(u.At) {
				at = i
			}
		}
		if len(turns) > 0 {
			turns[at].Tokens = turns[at].Tokens.Add(&u.Tokens)
			if u.Model == "" {
				u.Model = turns[at].Model
			}
			turns[at].Requests = append(turns[at].Requests, u)
		}
	}
}

// claudeUsage is how Claude Code writes down what a message took. It does so on
// every line of the message, the last time with the final numbers.
type claudeUsage struct {
	In      int `json:"input_tokens"`
	Written int `json:"cache_creation_input_tokens"`
	Cached  int `json:"cache_read_input_tokens"`
	Out     int `json:"output_tokens"`
}

func (u claudeUsage) tokens() Tokens { return Tokens{u.In + u.Written, u.Cached, u.Out} }

// counter adds up what is written down more than once.
type counter map[string]Tokens

// more returns what now is beyond the numbers that were known for id.
func (c counter) more(id string, now Tokens) Tokens {
	if id == "" {
		return now
	}
	old := c[id]
	next := Tokens{max(now.In, old.In), max(now.Cached, old.Cached), max(now.Out, old.Out)}
	c[id] = next
	return Tokens{next.In - old.In, next.Cached - old.Cached, next.Out - old.Out}
}

// Subagents of Claude Code have transcripts of their own beside that of the
// conversation. Only what they took matters here. They are read again when they
// have changed.
var (
	subMu    sync.Mutex
	subFiles = map[string]subFile{}
)

type subFile struct {
	size int64
	at   time.Time
	used []Request
}

func claudeSubagents(transcript string) (all []Request) {
	filepath.WalkDir(filepath.Join(strings.TrimSuffix(transcript, ".jsonl"), "subagents"), func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".jsonl") {
			return nil
		}
		info, err := os.Stat(path)
		if err != nil {
			return nil
		}
		subMu.Lock()
		f, ok := subFiles[path]
		subMu.Unlock()
		if !ok || f.size != info.Size() || !f.at.Equal(info.ModTime()) {
			f = subFile{info.Size(), info.ModTime(), nil}
			seen, known := counter{}, map[string]int{}
			parseFile(path, func(next lines) ([]Turn, error) {
				return nil, each(next, func(l struct {
					Timestamp time.Time
					Message   struct {
						ID, Model string
						Usage     *claudeUsage
					}
				}) {
					if u := l.Message.Usage; u != nil {
						t := seen.more(l.Message.ID, u.tokens())
						if t == (Tokens{}) {
							return
						}
						if i, ok := known[l.Message.ID]; ok && l.Message.ID != "" {
							f.used[i].Tokens = f.used[i].plus(t)
							return
						}
						known[l.Message.ID] = len(f.used)
						f.used = append(f.used, Request{Used{l.Timestamp, t}, l.Message.Model})
					}
				})
			})
			subMu.Lock()
			subFiles[path] = f
			subMu.Unlock()
		}
		all = append(all, f.used...)
		return nil
	})
	return all
}

// codexUsage is the sum of a whole conversation, as Codex counts it.
type codexUsage struct {
	In     int `json:"input_tokens"` // with what was cached
	Cached int `json:"cached_input_tokens"`
	Out    int `json:"output_tokens"` // with what it has thought
}

func (u codexUsage) tokens() Tokens { return Tokens{max(u.In-u.Cached, 0), u.Cached, u.Out} }

// since returns what has come since an earlier sum, or all if it began anew.
func (t Tokens) since(old Tokens) Tokens {
	if t.In+t.Cached < old.In+old.Cached || t.Out < old.Out {
		return t
	}
	return Tokens{max(t.In-old.In, 0), max(t.Cached-old.Cached, 0), t.Out - old.Out}
}
