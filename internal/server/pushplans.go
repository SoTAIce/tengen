package server

import (
	"cmp"
	"math"
	"slices"
	"strings"
	"time"

	"tengen/internal/agent"
	"tengen/internal/result"
	"tengen/internal/status"
	"tengen/internal/store"
)

// ---- what is left of the plans ----

// The dashboard takes numbers for current the moment they arrive, and refuses
// what was read more than ten minutes ago.
const freshPlan = 9*time.Minute + 30*time.Second

// toldPlan is what the dashboard knows about the plan of an agent.
type toldPlan struct {
	account string
	at      time.Time // when the numbers that arrived last were read
	stamp   int64
	failure string // the one it was told of
}

type planItem struct {
	Kind   string       `json:"kind"`
	Source string       `json:"source"`
	TS     int64        `json:"ts"`
	SentAt int64        `json:"sentAt"`
	Limits *planLimits  `json:"limits,omitempty"`
	Items  []planWindow `json:"items,omitempty"`
	Plan   string       `json:"plan,omitempty"`
	Error  *planProblem `json:"error,omitempty"`
}

type planLimits struct {
	Rates map[string]planRate `json:"rate_limits"`
}

type planRate struct {
	Used   float64 `json:"used_percentage"`
	Resets *int64  `json:"resets_at"` // in seconds
	Label  string  `json:"label,omitempty"`
}

// planWindow is one limit of Antigravity, which has some for each group of models.
type planWindow struct {
	ID     string  `json:"id"`
	Label  string  `json:"label"`
	Window string  `json:"window"`
	Used   float64 `json:"usedPct"`
	Resets *int64  `json:"resetsAt"` // in milliseconds
}

type planProblem struct {
	Code   string `json:"code"`
	Hint   string `json:"hint"`
	LastOK int64  `json:"lastOkAt,omitempty"`
}

// plan is what is known about the account in use. It only looks into memory.
func (p *push) plan(id string) (account string, u *agent.Usage) {
	for _, a := range p.h.agents.Accounts(id) {
		if a.Active {
			return a.ID, a.Usage
		}
	}
	return "", nil
}

func percent(x float64) float64 { return math.Round(x*10) / 10 }

// rates picks the two limits that the dashboard shows.
func rates(id string, windows []agent.Window) (map[string]planRate, []planWindow) {
	out, all := map[string]planRate{}, []planWindow{}
	best := map[string]agent.Window{}
	isGemini := func(w agent.Window) bool { return strings.Contains(strings.ToLower(w.Name), "gemini") }
	for _, w := range windows {
		slot, short := map[int]string{300: "five_hour", 10080: "seven_day"}[w.Minutes], "weekly"
		if slot == "five_hour" {
			short = "5h"
		}
		if slot == "" || id != "antigravity" && w.Name != "" {
			continue
		}
		if id == "antigravity" {
			x := planWindow{ID: short + ":" + w.Name, Label: cmp.Or(w.Name, "Antigravity"), Window: short, Used: percent(w.Used)}
			if !w.Resets.IsZero() {
				at := millis(w.Resets)
				x.Resets = &at
			}
			all = append(all, x)
		}
		old, ok := best[slot]
		if !ok || isGemini(w) && !isGemini(old) || isGemini(w) == isGemini(old) && w.Used > old.Used {
			best[slot] = w
		}
	}
	for slot, w := range best {
		x := planRate{Used: percent(w.Used), Label: w.Name}
		if !w.Resets.IsZero() {
			at := w.Resets.Unix()
			x.Resets = &at
		}
		out[slot] = x
	}
	return out, all
}

// planItems tells numbers once after each time they were read, and each failure
// once. Told again, old numbers would look new.
func (p *push) planItems(c pushConf, now time.Time) (out []item) {
	for _, id := range signsIn {
		account, u := p.plan(id)
		if u == nil || !c.tells(id) {
			continue
		}
		p.mu.Lock()
		was := toldPlan{}
		if t := p.plans[id]; t != nil {
			was = *t
		}
		p.mu.Unlock()
		next := was
		base := planItem{Kind: "limits", Source: sources[id]}
		if limits, items := rates(id, u.Windows); len(limits) > 0 && u.SignedIn && (account != was.account || !u.At.Equal(was.at)) {
			if age := now.Sub(u.At); age < freshPlan {
				x := base
				x.TS, x.Limits, x.Items, x.Plan = millis(u.At), &planLimits{limits}, items, u.Plan
				if account != was.account { // the numbers of the one before may be younger
					x.TS = max(x.TS, was.stamp)
				}
				next.account, next.at, next.stamp, next.failure = account, u.At, x.TS, ""
				out = append(out, item{x, p.tellPlan(id, next)})
			}
		}
		problem := problemOf(p.h.agents.Get(id).Name, u, !was.at.IsZero())
		if problem == nil {
			continue
		}
		if key := account + " " + problem.Code + " " + u.Retry.String(); key != next.failure {
			x := base
			x.TS, x.Error = millis(now), problem
			next.failure = key
			out = append(out, item{x, p.tellPlan(id, next)})
		}
	}
	return
}

func (p *push) tellPlan(id string, t toldPlan) func() {
	return func() { p.plans[id] = &t }
}

// problemOf says what is wrong with the numbers, and what helps. What the CLI
// itself says stays here, because an address may be in it.
func problemOf(name string, u *agent.Usage, had bool) *planProblem {
	if u.Error == "" {
		if !u.SignedIn && had {
			return &planProblem{Code: "signed_out", Hint: name + " 退出登录了，在电脑上打开 Tengen 的“额度与账号”登录"}
		}
		return nil
	}
	out := &planProblem{Code: "read_failed"}
	if len(u.Windows) > 0 {
		out.LastOK = millis(u.At)
	}
	again := "Tengen 稍后会自动再读"
	if !u.Retry.IsZero() {
		again = "Tengen 会在 " + u.Retry.Local().Format("15:04") + " 后自动再读"
	}
	said := strings.ToLower(u.Error)
	switch {
	case strings.Contains(said, "429") || strings.Contains(said, "rate limit") || strings.Contains(said, "too many"):
		out.Code, out.Hint = "rate_limited", name+" 查询额度太频繁被限制，"+again+"，不用处理"
	case strings.Contains(said, "had no numbers"):
		out.Code, out.Hint = "no_numbers", name+" 这次没有给出额度，"+again+"；一直这样就在 Tengen 里重新登录"
	default:
		out.Hint = name + " 的额度没有读到，" + again + "；一直这样就打开 Tengen 的“额度与账号”看原因"
	}
	return out
}

// ---- what was used ----

const (
	keptRequests = 8 * 24 * time.Hour
	usedEvery    = time.Minute
	usedAgain    = 10 * time.Minute // the hours move on, also if nothing is used
)

type toldUsed struct {
	count  int
	tokens result.Tokens
	at     time.Time
}

type usedItem struct {
	Source  string      `json:"source"`
	Device  string      `json:"device"`
	Summary usedSummary `json:"summary"`
}

type usedWindow struct {
	Tokens    int `json:"tokens"`
	Input     int `json:"input"`
	Output    int `json:"output"`
	CacheRead int `json:"cacheRead"`
	Msgs      int `json:"msgs"`
}

type usedBlock struct {
	Start  int64 `json:"start"`
	End    int64 `json:"end"`
	Tokens int   `json:"tokens"`
	Msgs   int   `json:"msgs"`
}

type usedAt struct {
	T      int64 `json:"t"`
	Tokens int   `json:"tokens"`
}

type usedModel struct {
	Model  string `json:"model"`
	Tokens int    `json:"tokens"`
	Msgs   int    `json:"msgs"`
}

type usedSummary struct {
	UpdatedAt    int64  `json:"updatedAt"`
	LastActivity *int64 `json:"lastActivity"`
	Windows      struct {
		H5    usedWindow `json:"h5"`
		Today usedWindow `json:"today"`
		D7    usedWindow `json:"d7"`
	} `json:"windows"`
	Block  *usedBlock  `json:"block"`
	Hourly []usedAt    `json:"hourly"`
	Daily  []usedAt    `json:"daily"`
	Models []usedModel `json:"models"`
}

// summarize counts as the collector of the dashboard does. In has what was
// written to the cache already.
func summarize(list []result.Request, now time.Time) (out usedSummary) {
	list = slices.Clone(list)
	slices.SortStableFunc(list, func(a, b result.Request) int { return a.At.Compare(b.At) })
	out.UpdatedAt = millis(now)
	if n := len(list); n > 0 {
		at := millis(list[n-1].At)
		out.LastActivity = &at
	}
	y, m, d := now.Date()
	today := time.Date(y, m, d, 0, 0, 0, 0, now.Location())
	window := func(since time.Time) (w usedWindow) {
		for _, r := range list {
			if !r.At.Before(since) {
				w.Tokens += r.In + r.Out
				w.Input += r.In
				w.Output += r.Out
				w.CacheRead += r.Cached
				w.Msgs++
			}
		}
		return
	}
	out.Windows.H5, out.Windows.Today, out.Windows.D7 = window(now.Add(-5*time.Hour)), window(today), window(now.Add(-7*24*time.Hour))
	hour := func(t time.Time) time.Time {
		t = t.In(now.Location())
		return t.Add(-time.Duration(t.Minute())*time.Minute - time.Duration(t.Second())*time.Second - time.Duration(t.Nanosecond()))
	}
	// A window of five hours begins with the hour of the first request in it.
	for _, r := range list {
		if at := millis(r.At); out.Block == nil || at >= out.Block.End {
			start := millis(hour(r.At))
			out.Block = &usedBlock{Start: start, End: start + (5 * time.Hour).Milliseconds()}
		}
		out.Block.Tokens += r.In + r.Out
		out.Block.Msgs++
	}
	if out.Block != nil && out.Block.End <= millis(now) {
		out.Block = nil
	}
	first := hour(now).Add(-23 * time.Hour)
	for i := range 24 {
		out.Hourly = append(out.Hourly, usedAt{T: millis(first.Add(time.Duration(i) * time.Hour))})
	}
	for i := range 7 {
		out.Daily = append(out.Daily, usedAt{T: millis(today.AddDate(0, 0, i-6))})
	}
	models := map[string]*usedModel{}
	for _, r := range list {
		at, n := millis(r.At), r.In+r.Out
		if i := (at - out.Hourly[0].T) / time.Hour.Milliseconds(); at >= out.Hourly[0].T && i < 24 {
			out.Hourly[i].Tokens += n
		}
		for i := 6; i >= 0; i-- {
			if at >= out.Daily[i].T {
				out.Daily[i].Tokens += n
				break
			}
		}
		if !r.At.Before(today) {
			name := cmp.Or(r.Model, "?")
			if models[name] == nil {
				models[name] = &usedModel{Model: name}
			}
			models[name].Tokens += n
			models[name].Msgs++
		}
	}
	out.Models = []usedModel{}
	for _, m := range models {
		out.Models = append(out.Models, *m)
	}
	slices.SortFunc(out.Models, func(a, b usedModel) int {
		return cmp.Or(cmp.Compare(b.Tokens, a.Tokens), cmp.Compare(a.Model, b.Model))
	})
	out.Models = out.Models[:min(len(out.Models), 6)]
	return
}

// usedItems tells what was used in the conversations of Tengen, those of helpers
// too. It comes from the records that the CLIs keep.
func (p *push) usedItems(c pushConf, now time.Time) (out []item) {
	p.mu.Lock()
	due := now.Sub(p.usedAt) >= usedEvery || now.Before(p.usedAt)
	if due {
		p.usedAt = now
	}
	device := cmp.Or(c.Device, thisDevice())
	p.mu.Unlock()
	if !due {
		return nil
	}
	h := p.h
	for _, t := range p.state().Terminals {
		if sources[t.Agent] != "" && c.tells(t.Agent) && t.Running && t.Status.State == status.Working {
			h.Result(t.ID) // who rests was read when it came to rest
		}
	}
	kinds := map[string]string{}
	h.store.View(func(d *store.Data) {
		for _, t := range d.Terminals {
			kinds[t.ID] = t.Agent
		}
	})
	lists := map[string][]result.Request{}
	h.feed.mu.Lock()
	for id, list := range h.feed.asks {
		id, other, _ := strings.Cut(id, "/")
		kind := kinds[id]
		if kind != "" && other != "" {
			kind = other
		}
		for _, r := range list {
			if age := now.Sub(r.At); sources[kind] != "" && age < keptRequests {
				lists[kind] = append(lists[kind], r)
			}
		}
	}
	h.feed.mu.Unlock()
	for _, id := range signsIn {
		if !c.tells(id) {
			continue
		}
		is := toldUsed{count: len(lists[id]), at: now}
		for _, r := range lists[id] {
			is.tokens = result.Tokens{In: is.tokens.In + r.In, Cached: is.tokens.Cached + r.Cached, Out: is.tokens.Out + r.Out}
		}
		p.mu.Lock()
		was, known := p.used[id]
		p.mu.Unlock()
		if !known && is.count == 0 || known && was.count == is.count && was.tokens == is.tokens && now.Sub(was.at) < usedAgain {
			continue
		}
		out = append(out, item{usedItem{sources[id], device, summarize(lists[id], now)}, func() { p.used[id] = is }})
	}
	return
}
