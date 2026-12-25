package server

import (
	"bytes"
	"cmp"
	"context"
	"crypto/tls"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"tengen/internal/store"
)

// The dashboard (https://github.com/SoTAIce/ai-dashboard) is a page for the
// phone that the user runs somewhere. Tengen tells it what is used of the plans,
// what goes on in the conversations and how many tokens that takes. It only
// passes on what Tengen knows anyway: nothing here ever makes a CLI ask for
// usage. And whatever goes wrong here must not be felt anywhere else: one
// goroutine watches, another one talks to the network, and neither holds a lock
// of the Hub while it does.

const (
	pushTimeout = 10 * time.Second
	beatEvery   = time.Minute     // the dashboard calls a computer silent after five
	firstWait   = 5 * time.Second // after a failure, and twice as long each time
	longestWait = 5 * time.Minute
	leaveTime   = 2 * time.Second
	maxBatch    = 300_000 // bytes; the dashboard refuses 512 KiB
)

// What is told about conversations. Each level tells all of the one before.
const (
	levelState   = "state"   // what they do, and the name of the project
	levelSummary = "summary" // what they need, and the beginnings of request and answer
	levelFull    = "full"    // what they do now, and the latest messages
)

type pushConf struct {
	On     bool   `json:"on"`
	Server string `json:"server"`
	Token  string `json:"token"`
	Device string `json:"device"`
	Level  string `json:"level"`
	// Collector is set while the program that comes with the dashboard runs on
	// this computer as well. It tells about Claude and Antigravity then.
	Collector bool `json:"collector"`
}

// tells reports whether usage of an agent is told by Tengen.
func (c pushConf) tells(id string) bool { return !c.Collector || id == "codex" }

// collectorConf is there if that program was ever set up here.
var collectorConf = func() string {
	home, _ := os.UserHomeDir()
	return filepath.Join(home, ".ai-dashboard.json")
}()

type push struct {
	h      *Hub
	file   string
	client *http.Client
	now    func() time.Time
	state  func() State
	look   chan struct{} // there may be something new to see
	wake   chan struct{} // there may be something new to tell

	sending sync.Mutex // one request after the other; always taken before mu

	mu       sync.Mutex
	conf     pushConf
	epoch    int // goes up when conf changes
	cards    map[string]*card
	resting  bool // a card is about to count as done
	told     map[string]*told
	stamps   map[string]int64     // of the last event of each card
	plans    map[string]*toldPlan // by agent
	used     map[string]toldUsed  // by agent
	usedAt   time.Time            // when that was counted
	left     bool
	okAt     time.Time // the last time that something arrived
	failed   int       // times in a row
	failedAt time.Time
	retryAt  time.Time
	problem  *PushError
}

// PushError says why the dashboard could not be reached. The code is for the
// page, which has the words for it.
type PushError struct {
	Code   string `json:"code"` // dns, refused, timeout, tls, network, redirect, token, path, size, status or other
	Detail string `json:"detail,omitempty"`
}

func (e *PushError) Error() string { return strings.TrimSpace(e.Code + " " + e.Detail) }

func newPush(home string, h *Hub) *push {
	p := &push{h: h, file: filepath.Join(home, "push.json"), now: time.Now, state: h.Snapshot, look: make(chan struct{}, 1), wake: make(chan struct{}, 1)}
	p.client = directly(pushTimeout)
	_, err := os.Stat(collectorConf)
	p.conf.Collector = err == nil // until the user says otherwise
	raw, err := os.ReadFile(p.file)
	if err == nil {
		err = json.Unmarshal(raw, &p.conf)
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) { // it stays off then
		fmt.Fprintln(os.Stderr, "tengen: the settings of the dashboard cannot be read:", filepath.Base(p.file))
		p.conf = pushConf{}
	}
	p.conf.Level = cmp.Or(p.conf.Level, levelSummary)
	p.forgetAll()
	p.mark(p.conf)
	return p
}

// directly is a way of its own to the network: neither a proxy that is meant for
// the agents, nor another address than the one the user has typed.
func directly(limit time.Duration) *http.Client {
	return &http.Client{
		Timeout: limit,
		Transport: &http.Transport{
			Proxy:               nil,
			DialContext:         (&net.Dialer{Timeout: 5 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout: 5 * time.Second,
			MaxIdleConns:        2,
			IdleConnTimeout:     30 * time.Second,
			ForceAttemptHTTP2:   true,
		},
		CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse },
	}
}

// mark tells the hooks of the dashboard, which run inside of the agents too,
// that the conversations here are told about already. They would show each a
// second time. It has no token in it. The caller holds the lock, if anybody else
// can know p.
func (p *push) mark(c pushConf) {
	file := filepath.Join(filepath.Dir(p.file), "dashboard.json")
	if !c.On {
		os.Remove(file)
		return
	}
	raw, err := json.Marshal(map[string]any{"version": 1, "server": c.Server})
	if err == nil {
		err = store.WriteFile(file, raw)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tengen: conversations may show twice on the dashboard:", err)
	}
}

// forgetAll lets everything be told again. The caller holds the lock, if
// anybody else can know p.
func (p *push) forgetAll() {
	p.told, p.stamps = map[string]*told{}, map[string]int64{}
	p.plans, p.used = map[string]*toldPlan{}, map[string]toldUsed{}
}

func (p *push) on() bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.conf.On
}

// wants lists the agents whose plans the dashboard gets from here.
func (p *push) wants() (out []string) {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, id := range signsIn {
		if p.conf.On && p.conf.tells(id) {
			out = append(out, id)
		}
	}
	return
}

func nudge(ch chan struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

// ---- settings ----

// PushEdit is what the user sets. Without a token the present one stays.
type PushEdit struct {
	On                    bool
	Server, Device, Level string
	Token                 string
	Collector             *bool // nil leaves it as it is
}

// PushView is what clients see. It never has the token.
type PushView struct {
	On        bool       `json:"on"`
	Server    string     `json:"server"`
	Device    string     `json:"device"`
	Level     string     `json:"level"`
	HasToken  bool       `json:"hasToken"`
	Collector bool       `json:"collector"`
	OkAt      time.Time  `json:"okAt,omitzero"`
	FailedAt  time.Time  `json:"failedAt,omitzero"`
	RetryAt   time.Time  `json:"retryAt,omitzero"`
	Error     *PushError `json:"error,omitempty"`
	Plans     []PushPlan `json:"plans"`
}

// PushPlan tells whether the numbers of a plan have arrived. Old ones are not
// sent, so that can take until they are read again.
type PushPlan struct {
	Agent string    `json:"agent"`
	Name  string    `json:"name"`
	At    time.Time `json:"at,omitzero"` // when the numbers that arrived were read
}

func (p *push) view() PushView {
	plans := []PushPlan{}
	p.mu.Lock()
	conf := p.conf
	p.mu.Unlock()
	for _, id := range signsIn {
		if !conf.tells(id) {
			continue
		}
		if _, u := p.plan(id); u != nil && u.SignedIn {
			plans = append(plans, PushPlan{Agent: id, Name: p.h.agents.Get(id).Name})
		}
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	for i := range plans {
		if t := p.plans[plans[i].Agent]; t != nil {
			plans[i].At = t.at
		}
	}
	return PushView{On: p.conf.On, Server: p.conf.Server, Device: cmp.Or(p.conf.Device, thisDevice()), Level: p.conf.Level, HasToken: p.conf.Token != "", Collector: p.conf.Collector,
		OkAt: p.okAt, FailedAt: p.failedAt, RetryAt: p.retryAt, Error: p.problem, Plans: plans}
}

func thisDevice() string {
	name, _ := os.Hostname()
	return cmp.Or(name, "Tengen")
}

// with checks an edit and returns the settings as they would be.
func (c pushConf) with(in PushEdit) (pushConf, error) {
	c.On, c.Level = in.On, cmp.Or(in.Level, c.Level)
	if in.Collector != nil {
		c.Collector = *in.Collector
	}
	if token := strings.TrimSpace(in.Token); token != "" {
		if strings.ContainsFunc(token, func(r rune) bool { return r <= ' ' || r > '~' }) {
			return c, errors.New("the token of the dashboard has characters that cannot be in it")
		}
		c.Token = token
	}
	if c.Device = strings.Join(strings.Fields(in.Device), " "); len([]rune(c.Device)) > 60 {
		return c, errors.New("the name of this computer is too long")
	}
	if !slices.Contains([]string{levelState, levelSummary, levelFull}, c.Level) {
		return c, errors.New("unknown level")
	}
	c.Server = strings.TrimRight(strings.TrimSpace(in.Server), "/")
	if c.Server == "" && !c.On {
		return c, nil
	}
	u, err := url.Parse(c.Server)
	if err != nil || u.Scheme != "http" && u.Scheme != "https" || u.Hostname() == "" || u.User != nil || strings.ContainsAny(c.Server, "?#") {
		return c, errors.New("the address of the dashboard has to begin with http:// or https:// and must not have a token in it")
	}
	if c.On && c.Token == "" {
		return c, errors.New("the token of the dashboard is missing")
	}
	return c, nil
}

func (p *push) edit(in PushEdit) error {
	p.mu.Lock()
	defer p.mu.Unlock()
	was := p.conf
	now, err := was.with(in)
	if err != nil {
		return err
	}
	raw, err := json.MarshalIndent(now, "", "  ")
	if err != nil {
		return err
	}
	if err := store.WriteFile(p.file, raw); err != nil {
		return err
	}
	moved := now.Server != was.Server
	if was.On && (!now.On || moved) {
		if gone := p.live(); len(gone) > 0 && p.failed == 0 {
			go func() {
				ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
				defer cancel()
				p.farewell(ctx, was, gone, "SessionEnd")
			}()
		}
		for id, t := range p.told {
			if t.live() {
				delete(p.told, id)
			}
		}
	}
	p.conf = now
	p.mark(now)
	p.epoch++
	p.failed, p.retryAt, p.failedAt, p.problem = 0, time.Time{}, time.Time{}, nil
	if moved {
		p.forgetAll()
		p.okAt = time.Time{}
	}
	if !now.On {
		p.cards = nil
	}
	// The conversations are there already, but not all about them.
	for _, t := range p.told {
		t.again = true
	}
	p.plans, p.used, p.usedAt = map[string]*toldPlan{}, map[string]toldUsed{}, time.Time{}
	nudge(p.look)
	nudge(p.wake)
	return nil
}

// PushTest is how a try went.
type PushTest struct {
	OK    bool       `json:"ok"`
	Error *PushError `json:"error,omitempty"`
}

// try finds out whether settings work, without keeping them.
func (p *push) try(ctx context.Context, in PushEdit) (PushTest, error) {
	p.mu.Lock()
	kept := p.conf
	p.mu.Unlock()
	in.On = true
	c, err := kept.with(in)
	if err != nil {
		return PushTest{}, err
	}
	if bad := p.post(ctx, c, "/api/batch", batch{SentAt: p.now().UnixMilli(), Items: []any{}}); bad != nil {
		return PushTest{Error: bad}, nil
	}
	p.mu.Lock()
	if p.conf.Server == c.Server && p.conf.Token == c.Token { // no reason to wait any longer
		p.retryAt = time.Time{}
	}
	p.mu.Unlock()
	nudge(p.wake)
	return PushTest{OK: true}, nil
}

// ---- the network ----

type batch struct {
	Device string `json:"device"`
	SentAt int64  `json:"sentAt"`
	Items  []any  `json:"items"`
}

// encode leaves < and > as they are, which JSON would make six bytes of.
func encode(v any) ([]byte, error) {
	var b bytes.Buffer
	e := json.NewEncoder(&b)
	e.SetEscapeHTML(false)
	err := e.Encode(v)
	return bytes.TrimSpace(b.Bytes()), err
}

func (p *push) post(ctx context.Context, c pushConf, path string, body any) *PushError {
	if b, ok := body.(batch); ok {
		b.Device = cmp.Or(c.Device, thisDevice())
		body = b
	}
	var said struct{ OK bool }
	if bad := reach(ctx, p.client, c, "POST", path, body, 64<<10, &said); bad != nil {
		return bad
	}
	if !said.OK {
		return &PushError{Code: "other"}
	}
	return nil
}

// reach sends a request to the dashboard and reads what it answers, up to most
// bytes.
func reach(ctx context.Context, client *http.Client, c pushConf, method, path string, body any, most int64, out any) *PushError {
	var raw []byte
	if body != nil {
		var err error
		if raw, err = encode(body); err != nil {
			return &PushError{"other", err.Error()}
		}
	}
	req, err := http.NewRequestWithContext(ctx, method, c.Server+path, bytes.NewReader(raw))
	if err != nil {
		return &PushError{Code: "other"}
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+c.Token)
	// Node.js closes connections after a few seconds. To tell something twice does
	// no harm, so it is sent again then. This is not a header that is sent.
	req.Header["Idempotency-Key"] = []string{}
	resp, err := client.Do(req)
	if err != nil {
		return why(err, c.Token)
	}
	defer resp.Body.Close()
	answer, err := io.ReadAll(io.LimitReader(resp.Body, most))
	switch status := fmt.Sprint(resp.StatusCode); {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return &PushError{"token", status}
	case resp.StatusCode == http.StatusNotFound:
		return &PushError{"path", status}
	case resp.StatusCode == http.StatusRequestEntityTooLarge || resp.StatusCode == http.StatusBadRequest:
		return &PushError{"size", status}
	case resp.StatusCode/100 == 3:
		return &PushError{"redirect", status}
	case resp.StatusCode != http.StatusOK:
		return &PushError{"status", status}
	case err != nil:
		return why(err, c.Token)
	}
	if json.Unmarshal(answer, out) != nil { // some other page
		return &PushError{Code: "other"}
	}
	return nil
}

// why puts a failure in a word, and leaves out the address.
func why(err error, token string) *PushError {
	if u := (*url.Error)(nil); errors.As(err, &u) {
		err = u.Err
	}
	var slow net.Error
	var dns *net.DNSError
	var cert *tls.CertificateVerificationError
	var record tls.RecordHeaderError
	out := &PushError{Code: "network", Detail: shorten(err.Error(), 200)}
	switch {
	case errors.As(err, &cert), errors.As(err, &record):
		out.Code = "tls"
	case errors.As(err, &dns) && !dns.IsTimeout:
		out.Code = "dns"
	case errors.As(err, &slow) && slow.Timeout(), errors.Is(err, context.DeadlineExceeded):
		out.Code = "timeout"
	case strings.Contains(err.Error(), "refused"):
		out.Code = "refused"
	}
	if token != "" {
		out.Detail = strings.ReplaceAll(out.Detail, token, "…")
	}
	return out
}

// ---- watching and sending ----

// watch keeps the cards up to date, also while the dashboard is out of reach.
func (p *push) watch() {
	changes, unsubscribe := p.h.subscribe()
	defer unsubscribe()
	p.observe()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-p.h.checks.Done():
			return
		case <-p.look:
		case <-tick.C:
			p.mu.Lock()
			resting := p.resting
			p.mu.Unlock()
			if !resting {
				continue
			}
		case <-changes:
			if !p.on() {
				continue
			}
			select {
			case <-p.h.checks.Done():
				return
			case <-time.After(200 * time.Millisecond): // several come together
			}
		}
		p.observe()
		nudge(p.wake)
	}
}

func (p *push) send() {
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-p.h.checks.Done():
			return
		case <-p.wake:
		case <-tick.C:
		}
		p.step(p.h.checks)
	}
}

// step tells the dashboard whatever it does not know yet.
func (p *push) step(ctx context.Context) {
	p.sending.Lock()
	defer p.sending.Unlock()
	now := p.now()
	p.mu.Lock()
	c, epoch := p.conf, p.epoch
	wait := p.retryAt.Sub(now)
	quiet := !c.On || p.left || wait > 0 && wait <= longestWait // more only if the clock was changed
	p.mu.Unlock()
	if quiet {
		return
	}
	items := append(p.planItems(c, now), p.cardItems(c, now)...)
	for _, list := range pack(items) {
		if !p.deliver(ctx, c, epoch, "/api/batch", list) {
			return
		}
	}
	for _, x := range p.usedItems(c, now) {
		if !p.deliver(ctx, c, epoch, "/api/usage", []item{x}) {
			return
		}
	}
	p.mu.Lock()
	silent := now.Sub(p.okAt)
	p.mu.Unlock()
	if silent >= beatEvery || silent < 0 {
		p.deliver(ctx, c, epoch, "/api/batch", nil)
	}
}

// item is something to tell, and what to remember once it has arrived.
type item struct {
	body any
	then func() // with the lock held
}

// deliver sends one request and notes how it went. It is false if there is no
// use in sending more now.
func (p *push) deliver(ctx context.Context, c pushConf, epoch int, path string, list []item) bool {
	send := func(slim bool) *PushError {
		if path != "/api/batch" {
			return p.post(ctx, c, path, list[0].body)
		}
		b := batch{SentAt: p.now().UnixMilli(), Items: []any{}}
		for _, x := range list {
			switch v := x.body.(type) {
			case planItem:
				v.SentAt = b.SentAt
				b.Items = append(b.Items, v)
			case cardEvent:
				if slim {
					v.Messages = nil
				}
				b.Items = append(b.Items, v)
			}
		}
		return p.post(ctx, c, path, b)
	}
	bad := send(false)
	if bad != nil && bad.Code == "size" && len(list) > 0 { // rather less than nothing
		bad = send(true)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.epoch != epoch || ctx.Err() != nil {
		return false
	}
	now := p.now()
	if bad != nil {
		p.failed++
		p.problem, p.failedAt = bad, now
		p.retryAt = now.Add(min(firstWait<<min(p.failed-1, 10), longestWait))
		return false
	}
	p.failed, p.problem, p.okAt, p.retryAt, p.failedAt = 0, nil, now, time.Time{}, time.Time{}
	for _, x := range list {
		if x.then != nil {
			x.then()
		}
	}
	return true
}

// pack splits what is to be sent into requests that are not too long.
func pack(items []item) (out [][]item) {
	size := 0
	for _, x := range items {
		raw, _ := encode(x.body)
		if v, ok := x.body.(cardEvent); ok && len(raw) > maxBatch {
			v.Messages = nil
			x.body = v
			raw, _ = encode(v)
		}
		if len(out) == 0 || size+len(raw) > maxBatch {
			out, size = append(out, nil), 200 // what stands around them
		}
		out[len(out)-1] = append(out[len(out)-1], x)
		size += len(raw) + 1
	}
	return
}

// farewell tells of conversations that they are not told about any more.
func (p *push) farewell(ctx context.Context, c pushConf, gone []card, event string) {
	p.sending.Lock()
	defer p.sending.Unlock()
	b := batch{SentAt: p.now().UnixMilli(), Items: []any{}}
	p.mu.Lock()
	if !p.left && p.conf.On && p.conf.Server == c.Server { // turned on again already
		p.mu.Unlock()
		return
	}
	for _, x := range gone {
		at := max(b.SentAt, p.stamps[x.id]+1)
		if p.conf.Server == c.Server {
			p.stamps[x.id] = at
		}
		b.Items = append(b.Items, cardEvent{Kind: "event", TS: at, Source: x.source, Event: event, Session: x.id})
	}
	p.mu.Unlock()
	p.post(ctx, c, "/api/batch", b)
}

// live lists what the dashboard believes to be going on. The caller holds the
// lock.
func (p *push) live() (out []card) {
	for id, t := range p.told {
		if t.live() {
			out = append(out, card{id: id, seen: seen{source: t.source}})
		}
	}
	return
}

// leave is called when Tengen ends, which must not take longer because of this.
func (p *push) leave() {
	p.mu.Lock()
	c, gone, reached := p.conf, p.live(), p.failed == 0
	p.left = true
	p.mark(pushConf{})
	p.mu.Unlock()
	if !c.On || !reached || len(gone) == 0 {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), leaveTime)
	defer cancel()
	done := make(chan struct{})
	go func() { p.farewell(ctx, c, gone, "Interrupt"); close(done) }()
	select {
	case <-done:
	case <-ctx.Done():
	}
}
