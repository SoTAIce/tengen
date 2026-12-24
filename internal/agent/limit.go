package agent

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"tengen/internal/store"
)

// The services behind the numbers of a plan answer only so often, and refuse
// for a long time when they are asked too much. So every reading goes through
// RefreshUsage, whoever wants it, and what was read is kept on the disk: to
// start Tengen again is no reason to ask again.

// Reason is why usage is read. It decides how old the last answer has to be.
type Reason int

const (
	Watched  Reason = iota // the page is open, somebody reads the feed, or a task begins
	Pushed                 // only the dashboard wants to know
	Wanted                 // the user has asked for it
	SignedIn               // or out: what was known is about somebody else
)

// least is the time between two readings of an agent.
func least(id string, why Reason) time.Duration {
	switch {
	case why == SignedIn:
		return 0
	case why == Wanted && id == "claude":
		return time.Minute
	case why == Wanted:
		return 15 * time.Second
	case why == Pushed || id == "claude": // the one that refuses the soonest
		return 10 * time.Minute
	}
	return 5 * time.Minute
}

const longestRest = time.Hour

// rest is how long an account is left alone after so many failures in a row.
func rest(failed int) time.Duration {
	return min(10*time.Minute<<min(max(failed-1, 0), 3), longestRest)
}

// asked is when an account was read, and how that went.
type asked struct {
	At     time.Time `json:"at"`
	Failed int       `json:"failed,omitempty"` // times in a row
	Until  time.Time `json:"until,omitzero"`   // not before this again
}

// Source is where usage comes from.
type Source struct {
	Has  func(id string) bool // it can be asked
	Read func(ctx context.Context, id, account string) (Usage, error)
	Now  func() time.Time
}

// UseSource replaces the CLIs and the clock, for tests. Nobody may use r yet.
func (r *Registry) UseSource(s Source) { r.source = s }

func (r *Registry) hasUsage(id string) bool {
	return r.find(id) != nil && r.defs[id].Command == builtin[id].Command
}

// RefreshUsage reads the usage of all agents whose last answer is old enough.
// Naming some leaves the others alone. It reports whether anything was read.
func (r *Registry) RefreshUsage(ctx context.Context, why Reason, ids ...string) bool {
	var wg sync.WaitGroup
	read := make(chan bool, len(r.reading))
	for id := range r.reading {
		if len(ids) > 0 && !slices.Contains(ids, id) {
			continue
		}
		wg.Go(func() { read <- r.refresh(ctx, id, why, nil) })
	}
	wg.Wait()
	close(read)
	some := false
	for x := range read {
		some = some || x
	}
	return some
}

// RereadUsage is for when an account of an agent has just signed in or out.
func (r *Registry) RereadUsage(ctx context.Context, id, account string) bool {
	return r.reading[id] != nil && r.refresh(ctx, id, SignedIn, &account)
}

// refresh reads the accounts of one agent. Who comes while it is read waits,
// and then finds that the answer is new. The account in anew does not have to
// rest any more.
func (r *Registry) refresh(ctx context.Context, id string, why Reason, anew *string) bool {
	r.reading[id].Lock()
	defer r.reading[id].Unlock()
	if !r.source.Has(id) {
		return false
	}
	var due []string
	r.mu.Lock()
	now := r.source.Now()
	for _, a := range append([]Account{{}}, r.accounts.List[id]...) {
		x := r.asks[id+"/"+a.ID]
		if x == nil || anew != nil && *anew == a.ID {
			x = &asked{}
			r.asks[id+"/"+a.ID] = x
		}
		// A time that lies ahead is from before the clock was changed.
		if left := x.Until.Sub(now); left > 0 && left <= longestRest {
			continue
		}
		if age := now.Sub(x.At); age >= 0 && age < least(id, why) {
			continue
		}
		x.At = now // also if this program ends before there is an answer
		due = append(due, a.ID)
	}
	r.mu.Unlock()
	if len(due) == 0 {
		return false
	}
	r.saveUsage()
	ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	var wg sync.WaitGroup
	for _, account := range due {
		wg.Go(func() {
			u, err := r.source.Read(ctx, id, account)
			r.keepUsage(id, account, u, err)
		})
	}
	wg.Wait()
	r.saveUsage()
	return true
}

// keepUsage takes over an answer, or notes that there was none.
func (r *Registry) keepUsage(id, account string, u Usage, err error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if !r.has(id, account) {
		return // removed meanwhile
	}
	now, key := r.source.Now(), id+"/"+account
	old, x := r.usage[key], r.asks[key]
	if x == nil {
		x = &asked{}
		r.asks[key] = x
	}
	same := old != nil && old.SignedIn && (u.Email == old.Email || err != nil && u.Email == "")
	if err == nil && id == "claude" && u.SignedIn && len(u.Windows) == 0 && same && len(old.Windows) > 0 {
		err = errors.New("the answer had no numbers")
	}
	u.At, u.Error, u.Retry = now, "", time.Time{}
	if u.Windows == nil {
		u.Windows = []Window{}
	}
	x.At, x.Until = now, time.Time{}
	if err == nil {
		x.Failed = 0
	} else {
		x.Failed++
		x.Until = now.Add(rest(x.Failed))
		if same { // keep the last numbers
			u = *old
		}
		u.Error, u.Retry = cmp.Or(strings.TrimSpace(err.Error()), "no answer"), x.Until
	}
	r.usage[key] = &u
}

type keptUsage struct {
	Usage *Usage `json:"usage,omitempty"`
	Asked *asked `json:"asked,omitempty"`
}

func (r *Registry) usageFile() string { return filepath.Join(r.home, "usage.json") }

func (r *Registry) loadUsage() {
	raw, _ := os.ReadFile(r.usageFile())
	var all map[string]keptUsage
	json.Unmarshal(raw, &all)
	for key, x := range all {
		id, account, _ := strings.Cut(key, "/")
		if !r.has(id, account) {
			continue
		}
		if x.Usage != nil {
			r.usage[key] = x.Usage
		}
		if x.Asked != nil {
			r.asks[key] = x.Asked
		}
	}
}

// saveUsage writes down what is known. Without it Tengen works as well, only
// that it would ask again after a restart.
func (r *Registry) saveUsage() {
	r.usageMu.Lock()
	defer r.usageMu.Unlock()
	all := map[string]keptUsage{}
	r.mu.Lock()
	for key, x := range r.asks {
		all[key] = keptUsage{r.usage[key], x}
	}
	raw, err := json.MarshalIndent(all, "", "  ")
	r.mu.Unlock()
	if err == nil {
		err = store.WriteFile(r.usageFile(), raw)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tengen: the usage was not kept:", err)
	}
}
