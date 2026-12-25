package server

import (
	"fmt"
	"strings"
	"time"

	"tengen/internal/result"
	"tengen/internal/status"
	"tengen/internal/store"
)

// Stuck tells that an agent says it works, but does not get on. It can be right
// to wait, so only the user decides.
type Stuck struct {
	Since time.Time `json:"since"`           // the last time anything happened
	On    string    `json:"on,omitempty"`    // the command it has begun, or repeats
	Times int       `json:"times,omitempty"` // how often it has done the same in a row
}

var (
	quietTick = time.Minute
	quietFor  = 10 // ticks. They do not count while the computer sleeps
)

const sameSteps = 8

// watchQuiet looks at everyone at work whether their conversations grow. What
// the terminal shows says nothing, because something always moves there.
func (h *Hub) watchQuiet() {
	type seen struct {
		mark  string
		ticks int
		told  string // about which step it was told already
	}
	all := map[string]*seen{}
	tick := time.NewTicker(quietTick)
	defer tick.Stop()
	for {
		select {
		case <-h.checks.Done():
			return
		case <-tick.C:
		}
		s := h.Snapshot()
		waits := map[string]bool{} // for others
		for _, t := range s.Terminals {
			if h.isActive(t.ID) || t.Parent != "" && t.Running && (t.Status.State == status.Working || t.Status.State == status.Blocked) {
				waits[t.Parent] = true
			}
		}
		here := map[string]bool{}
		for _, t := range s.Terminals {
			if !t.Running || t.Status.State != status.Working || waits[t.ID] || t.Question != "" || t.Status.Children > 0 || t.Compacting || !result.Supported(t.Agent) {
				continue
			}
			here[t.ID] = true
			turns, err := h.Result(t.ID)
			if err != nil {
				continue
			}
			var last result.Turn
			if len(turns) > 0 {
				last = turns[len(turns)-1]
			}
			x, mark := all[t.ID], fmt.Sprint(len(turns), len(last.Steps), last.End.UnixNano(), len(last.Answer), len(last.Requests), last.Open)
			if x == nil {
				x = &seen{mark: mark}
				all[t.ID] = x
			} else if x.mark != mark {
				x.mark, x.ticks = mark, 0
			} else {
				x.ticks++
			}
			on, times := repeated(last.Steps)
			switch {
			case x.ticks >= quietFor:
				on, times = "", 0
				if n := len(last.Open); n > 0 {
					on = shorten(strings.Join(strings.Fields(last.Open[n-1].What), " "), 200)
				}
			case times < sameSteps:
				h.setStuck(t.ID, nil, false)
				x.told = ""
				continue
			}
			since := last.End
			if times == 0 {
				since = time.Now().Add(-time.Duration(x.ticks) * quietTick)
			}
			about := fmt.Sprint(on, times > 0)
			if times == 0 {
				about += x.mark
			}
			fresh := x.told != about
			h.setStuck(t.ID, &Stuck{since, on, times}, fresh)
			if fresh && h.isActive(t.ID) {
				h.tellStuck(t.Terminal, on, times, x.ticks)
			}
			x.told = about
		}
		for id := range all {
			if !here[id] {
				delete(all, id)
				h.setStuck(id, nil, false)
			}
		}
	}
}

// tellStuck lets the lead decide as well, which knows what its helper is about.
func (h *Hub) tellStuck(t store.Terminal, on string, times, ticks int) {
	what := fmt.Sprintf("has shown nothing new for %d minutes", int(time.Duration(ticks)*quietTick/time.Minute))
	if times > 0 {
		what = fmt.Sprintf("has done the same thing %d times in a row", times)
	}
	if on != "" {
		what += ": " + on
	}
	h.tell(t.Parent, fmt.Sprintf("Helper %s is still at work, but %s. That can be right, for example while something large is built. If it is not, tell it what to do instead (message) or stop it (stop). Otherwise call wait again.", label(t), what))
}

// repeated counts how often the last step was done in a row.
func repeated(steps []result.Step) (string, int) {
	n := len(steps)
	if n == 0 {
		return "", 0
	}
	last, times := steps[n-1], 0
	for i := n - 1; i >= 0 && steps[i].Kind == last.Kind && steps[i].Text == last.Text; i-- {
		times++
	}
	if last.Kind != "run" && last.Kind != "read" && last.Kind != "search" && last.Kind != "web" {
		return "", 0 // edits of one file are work, and waiting for helpers is right
	}
	return last.Text, times
}

func (h *Hub) setStuck(id string, s *Stuck, tell bool) {
	h.mu.Lock()
	was := h.stuck[id]
	if s == nil {
		delete(h.stuck, id)
	} else {
		if was != nil && was.On == s.On && s.Times == 0 && was.Times == 0 {
			s.Since = was.Since
		}
		h.stuck[id] = s
	}
	if tell {
		h.unread[id] = true
	}
	changed := (was == nil) != (s == nil) || was != nil && *was != *s
	h.mu.Unlock()
	if changed || tell {
		h.changed()
	}
}
