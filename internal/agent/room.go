package agent

import (
	"cmp"
	"fmt"
	"slices"
	"strings"
	"time"

	"narwhal/internal/store"
)

// Room is how much of its plan an agent has used, at the limit that it will
// reach first.
type Room struct {
	Used   float64 // percent
	Resets time.Time
}

// Full tells whether nothing is left.
func (r Room) Full() bool { return r.Used >= 99.5 }

func (r Room) String() string {
	s := fmt.Sprintf("%.0f%% used", r.Used)
	if left := time.Until(r.Resets); r.Used >= 50 && left > 0 {
		if left > 48*time.Hour {
			return s + fmt.Sprintf(", resets in %d days", int(left.Hours()/24+0.5))
		} else if left > 90*time.Minute {
			return s + fmt.Sprintf(", resets in %d hours", int(left.Hours()+0.5))
		}
		return s + fmt.Sprintf(", resets in %d minutes", int(left.Minutes()+1))
	}
	return s
}

// Room returns what the active account of an agent has left for a model. It is
// false if that is not known.
func (r *Registry) Room(id, model string) (Room, bool) {
	for _, a := range r.Accounts(id) {
		if a.Active && a.Usage != nil && a.Usage.SignedIn {
			return roomIn(a.Usage.Windows, model, time.Now())
		}
	}
	return Room{}, false
}

// roomIn looks at the limits that hold for all models, and at those for this
// one. If there are only limits for some models and none is asked for, the
// agent can still use the one with the most left.
func roomIn(windows []Window, model string, now time.Time) (out Room, ok bool) {
	var most, least *Room
	for _, w := range windows {
		x := Room{w.Used, w.Resets}
		if !w.Resets.IsZero() && w.Resets.Before(now) {
			x = Room{}
		}
		if w.Name != "" && (model == "" || !forModel(w.Name, model)) {
			if least == nil || x.Used < least.Used {
				least = &x
			}
		} else if most == nil || x.Used > most.Used {
			most = &x
		}
	}
	if most == nil && model == "" {
		most = least
	}
	if most == nil {
		return Room{}, false
	}
	return *most, true
}

// forModel compares the name of a limit, such as "Opus", with that of a model.
func forModel(name, model string) bool {
	word := strings.FieldsFunc(strings.ToLower(name), func(r rune) bool { return r < 'a' || r > 'z' })
	model = strings.ToLower(model)
	return slices.ContainsFunc(word, func(w string) bool { return len(w) > 3 && w != "gemini" && w != "claude" && strings.Contains(model, w) })
}

// TeamUsage lists what is known about the plans of the members, each once.
func (r *Registry) TeamUsage(team []store.Member) string {
	var out []string
	for _, m := range team {
		if room, ok := r.Room(m.Agent, m.Model); ok {
			if s := cmp.Or(strings.TrimSpace(m.Agent+" "+m.Model), m.Agent) + " " + room.String(); !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return strings.Join(out, "; ")
}
