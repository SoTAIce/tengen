package server

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sync"
	"time"

	"tengen/internal/result"
)

// tokens keeps what Antigravity uses. Its transcripts do not say it, but it
// reports it with its state: what the latest request took, and how much was
// written in all. A new sum means that there was another request.
type tokens struct {
	mu      sync.Mutex
	dir     string
	list    map[string][]result.Used
	total   map[string]int    // written so far, as it was reported last
	fresh   map[string]bool   // started again, so that its sum may begin anew
	unknown map[string]bool   // what it has written before
	held    map[string][2]int // the context: used, and how much there is
}

// AgyUsage is what Antigravity reports.
type AgyUsage struct {
	Total int     `json:"total_output_tokens"`
	Room  int     `json:"context_window_size"` // up to where it makes a summary by itself
	Full  float64 `json:"used_percentage"`
	Now   *struct {
		In      int `json:"input_tokens"`
		Written int `json:"cache_creation_input_tokens"`
		Cached  int `json:"cache_read_input_tokens"`
		Out     int `json:"output_tokens"`
	} `json:"current_usage"`
}

// used is one line of a file, for one request.
type used struct {
	result.Used
	Total int    `json:"total"`
	Held  [2]int `json:"held,omitzero"`
}

func newTokens(home string) *tokens {
	return &tokens{dir: filepath.Join(home, "tokens"), list: map[string][]result.Used{}, total: map[string]int{}, fresh: map[string]bool{}, unknown: map[string]bool{}, held: map[string][2]int{}}
}

func (k *tokens) path(id string) string { return filepath.Join(k.dir, id+".jsonl") }

// load reads the file of a terminal once. The caller holds the lock.
func (k *tokens) load(id string) {
	if _, ok := k.list[id]; ok {
		return
	}
	k.list[id] = []result.Used{}
	f, err := os.Open(k.path(id))
	if err != nil {
		return
	}
	defer f.Close()
	for in := bufio.NewScanner(f); in.Scan(); {
		var u used
		if json.Unmarshal(in.Bytes(), &u) == nil {
			if k.total[id] = u.Total; u.Tokens != (result.Tokens{}) {
				k.list[id] = append(k.list[id], u.Used)
			}
			if u.Held != [2]int{} {
				k.held[id] = u.Held
			}
		}
	}
}

// context tells how much an agent has before it, and how much it can have.
func (k *tokens) context(id string) (used, room int) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.load(id)
	return k.held[id][0], k.held[id][1]
}

func (k *tokens) of(id string) []result.Used {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.load(id)
	return k.list[id]
}

// restart is called before an agent is started. If one goes on of which nothing
// is known, what it has written before is left out.
func (k *tokens) restart(id string, resume bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.load(id)
	k.fresh[id], k.unknown[id] = true, resume && len(k.list[id]) == 0
}

// rewound notes that an agent has less before it now, but not how much.
func (k *tokens) rewound(id string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.load(id)
	if k.held[id][0] == 0 {
		return
	}
	k.held[id] = [2]int{0, k.held[id][1]}
	k.write(id, used{result.Used{At: time.Now()}, k.total[id], k.held[id]})
}

func (k *tokens) forget(id string) {
	k.mu.Lock()
	defer k.mu.Unlock()
	delete(k.list, id)
	delete(k.total, id)
	delete(k.fresh, id)
	delete(k.unknown, id)
	delete(k.held, id)
	os.Remove(k.path(id))
}

// report tells whether there was something new.
func (k *tokens) report(id string, u AgyUsage, at time.Time) (news bool) {
	k.mu.Lock()
	defer k.mu.Unlock()
	k.load(id)
	if used := int(float64(u.Room) * u.Full / 100); used > 0 && k.held[id] != [2]int{used, u.Room} {
		k.held[id], news = [2]int{used, u.Room}, true
	}
	if k.unknown[id] {
		k.unknown[id], k.total[id] = false, u.Total
	}
	if u.Total < k.total[id] {
		if !k.fresh[id] {
			return news // reports can overtake each other
		}
		k.total[id] = 0
	}
	delete(k.fresh, id)
	if u.Now == nil || u.Total <= k.total[id] {
		return news
	}
	// If a report was missed, at least what was written then is known.
	n := result.Tokens{In: u.Now.In + u.Now.Written, Cached: u.Now.Cached, Out: u.Total - k.total[id]}
	line := used{result.Used{At: at, Tokens: n}, u.Total, k.held[id]}
	k.list[id], k.total[id] = append(k.list[id], line.Used), u.Total
	k.write(id, line)
	return true
}

func (k *tokens) write(id string, line used) {
	raw, _ := json.Marshal(line)
	if os.MkdirAll(k.dir, 0o700) == nil {
		if f, err := os.OpenFile(k.path(id), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600); err == nil {
			f.Write(append(raw, '\n'))
			f.Close()
		}
	}
}
