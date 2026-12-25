package server

import (
	"cmp"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"tengen/internal/store"
)

// The app of the dashboard shows on the phone what waits for the user, in full.
// It comes from here, encrypted, see remotecrypt.go; the server of the dashboard
// only passes it on. This computer has no address that a phone could reach, so
// it asks the server for messages and lets it take its time to answer. Nothing
// of all this happens unless the user has paired a phone, and what there is to
// see only leaves the computer while somebody looks at it.

const (
	pairTime   = 2 * time.Minute  // to scan the code, and to compare the digits
	pollFor    = 25               // seconds that the server may wait
	watchFor   = 75 * time.Second // the phone says every 30 seconds that it is looking
	markEvery  = 2 * time.Minute  // for how long a message of the phone is a new one
	seqAhead   = 1000             // numbers that are taken at once, so that the file is not written every time
	remoteWait = time.Minute      // the longest pause after a failure
	leastPoll  = time.Second      // from one empty answer to the next question
)

// paired is a phone that may see what goes on here.
type paired struct {
	ID     string    `json:"id"`
	Name   string    `json:"name"`
	Server string    `json:"server"` // through which it was paired
	Keys   keys      `json:"keys"`
	Sign   string    `json:"sign,omitempty"` // see note.Sign
	Off    bool      `json:"off,omitempty"`  // it may only look
	Seq    uint64    `json:"seq"`            // no message had this number yet
	At     time.Time `json:"at"`
}

type remote struct {
	h      *Hub
	file   string
	client *http.Client
	now    func() time.Time
	wake   chan struct{} // there may be something to send

	mu    sync.Mutex
	phone *paired
	// While a phone is being paired. The one before stays until that is done.
	shake    *handshake
	until    time.Time
	answer   *note // the latest message for it
	cancel   context.CancelFunc
	sent     string // what the phone has got last, but for the marks
	sentMark string
	posting  sync.Mutex

	seq, seqTop   uint64
	heard         uint64 // the number of the last message of the phone
	mark, markWas string
	markAt        time.Time
	watched, okAt time.Time
	seenAt        time.Time // the phone was heard of
	problem       *PushError
	failed        int
	retryAt       time.Time
	acting        sync.Mutex // one after the other
	did           []remoteDid
	talk          openTalk // that the phone looks at
	log           []remoteLog
	over          string // what became of the last try to pair: "expired" or "cancelled"
}

func newRemote(home string, h *Hub) *remote {
	r := &remote{h: h, file: filepath.Join(home, "remote.json"), client: directly((pollFor + 15) * time.Second), now: func() time.Time { return time.Now().Round(0) }, wake: make(chan struct{}, 1)}
	raw, err := os.ReadFile(r.file)
	if err == nil {
		p := &paired{}
		if err = json.Unmarshal(raw, p); err == nil && len(p.Keys.Out) == 32 && len(p.Keys.In) == 32 {
			r.phone, r.seq, r.seqTop = p, p.Seq, p.Seq
		}
	}
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		fmt.Fprintln(os.Stderr, "tengen: the paired phone cannot be read:", filepath.Base(r.file))
	}
	r.renew()
	r.log = r.readLog()
	return r
}

// renew makes what a message of the phone has to carry to be a new one, if it is
// time. The one before still counts, for it may be on its way, but not after the
// computer was asleep. The caller holds the lock.
func (r *remote) renew() {
	age := r.now().Sub(r.markAt)
	if r.mark != "" && age >= 0 && age < markEvery {
		return
	}
	if r.markWas = r.mark; age < 0 || age >= 2*markEvery {
		r.markWas = ""
	}
	r.mark, r.markAt = b64.EncodeToString(random(9)), r.now()
}

// conf is how to reach the dashboard. It is not ok while nothing is sent there.
func (r *remote) conf() (pushConf, bool) {
	p := r.h.push.Load()
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.conf, p.conf.On && p.conf.Server != "" && p.conf.Token != ""
}

// ---- what the page sees and does ----

// RemoteView is for the settings.
type RemoteView struct {
	Ready  bool         `json:"ready"` // the dashboard is set up
	Phone  *RemotePhone `json:"phone,omitempty"`
	Pair   *RemotePair  `json:"pair,omitempty"`
	Over   string       `json:"over,omitempty"` // why the last try to pair has ended
	Error  *PushError   `json:"error,omitempty"`
	Device string       `json:"device"`
}

type RemotePhone struct {
	Off      bool        `json:"off"`
	Lock     bool        `json:"lock"`
	Log      []remoteLog `json:"log,omitempty"`
	Name     string      `json:"name"`
	At       time.Time   `json:"at"`
	SeenAt   time.Time   `json:"seenAt,omitzero"`
	Watching bool        `json:"watching"`
	Moved    bool        `json:"moved,omitempty"` // it was paired through another dashboard
}

// RemotePair has the address that the phone scans, or the digits once it did.
type RemotePair struct {
	Link  string    `json:"link,omitempty"`
	Code  string    `json:"code,omitempty"`
	Name  string    `json:"name,omitempty"`
	Until time.Time `json:"until"`
}

func (r *remote) view() RemoteView {
	c, ready := r.conf()
	r.mu.Lock()
	defer r.mu.Unlock()
	v := RemoteView{Ready: ready, Over: r.over, Error: r.problem, Device: cmp.Or(c.Device, thisDevice())}
	if p := r.phone; p != nil {
		v.Phone = &RemotePhone{Off: p.Off, Lock: p.Sign != "", Log: r.log, Name: p.Name, At: p.At, SeenAt: r.seenAt, Watching: r.now().Before(r.watched), Moved: ready && p.Server != c.Server}
	}
	if x := r.shake; x != nil {
		v.Pair = &RemotePair{Until: r.until, Code: x.code, Name: x.name}
		if x.commit == "" { // only one phone can use it
			v.Pair.Link = "aidashboard://pair?" + url.Values{"server": {c.Server}, "pair": {x.id}, "key": {b64.EncodeToString(x.secret)}, "name": {v.Device}}.Encode()
		}
	}
	return v
}

func (r *remote) begin() error {
	if _, ready := r.conf(); !ready {
		return errors.New("set up the dashboard first")
	}
	x, err := newHandshake()
	if err != nil {
		return err
	}
	offer := x.offer()
	r.mu.Lock()
	r.shake, r.answer, r.until, r.over, r.problem, r.failed = x, &offer, r.now().Add(pairTime), "", nil, 0
	r.retryAt = time.Time{}
	r.restart()
	r.mu.Unlock()
	r.h.changed()
	return nil
}

// restart ends the request that waits for messages, since it asks for others
// now. The caller holds the lock.
func (r *remote) restart() {
	if r.cancel != nil {
		r.cancel()
	}
	nudge(r.wake)
}

// confirm is what the user says about the digits.
func (r *remote) confirm(code string) error {
	c, _ := r.conf()
	r.mu.Lock()
	defer r.mu.Unlock()
	x := r.shake
	if x == nil || x.code == "" || !r.now().Before(r.until) {
		return errors.New("there is no phone to pair with any more, begin again")
	}
	if code != x.code {
		return errors.New("these are not the digits that were shown")
	}
	was := r.phone
	r.phone = &paired{ID: x.id, Name: cmp.Or(x.name, "手机"), Server: c.Server, Keys: x.keys, Sign: x.sign, Seq: 1, At: r.now()}
	r.seq, r.seqTop = 1, 1
	if err := r.keep(); err != nil {
		r.phone = was
		return err
	}
	r.shake, r.answer, r.sent, r.sentMark, r.heard, r.watched, r.seenAt = nil, nil, "", "", 0, time.Time{}, time.Time{}
	r.mark = ""
	r.renew()
	r.restart()
	if was != nil {
		go r.dismiss(c, *was)
	}
	return nil
}

func (r *remote) stop(why string) {
	r.mu.Lock()
	x := r.shake
	r.shake, r.answer, r.over = nil, nil, why
	r.restart()
	r.mu.Unlock()
	if x != nil {
		if c, ok := r.conf(); ok {
			go r.put(context.Background(), c, x.id, nil)
		}
	}
	r.h.changed()
}

// remove takes the phone away. Its keys are gone from here at once.
func (r *remote) remove() error {
	c, ok := r.conf()
	r.mu.Lock()
	r.over = ""
	was := r.phone
	if was == nil {
		r.mu.Unlock()
		return nil
	}
	if err := os.Remove(r.file); err != nil && !errors.Is(err, os.ErrNotExist) {
		r.mu.Unlock()
		return err
	}
	gone := *was
	gone.Seq = r.seqTop
	r.phone, r.sent, r.sentMark, r.watched, r.problem = nil, "", "", time.Time{}, nil
	r.restart()
	r.mu.Unlock()
	if ok {
		go r.dismiss(c, gone)
	}
	r.h.changed()
	return nil
}

// dismiss tells a phone that it was removed. That also takes away the last
// thing the server has for it.
func (r *remote) dismiss(c pushConf, p paired) {
	if p.Server != c.Server {
		return
	}
	n, err := seal(p.Keys.Out, p.ID, toPhone, max(p.Seq, 1)+seqAhead, remoteState{Type: "removed"})
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), pushTimeout)
	defer cancel()
	r.posting.Lock() // nothing that was on its way comes after this
	defer r.posting.Unlock()
	r.put(ctx, c, p.ID, &n)
}

// keep writes the phone down. The caller holds the lock.
func (r *remote) keep() error {
	raw, err := json.MarshalIndent(r.phone, "", "  ")
	if err != nil {
		return err
	}
	return store.WriteFile(r.file, raw)
}

// ---- the network ----

type remoteState struct {
	Type    string      `json:"t"` // state or removed
	Mark    string      `json:"mark,omitempty"`
	At      int64       `json:"at,omitempty"`
	Device  string      `json:"device,omitempty"`
	Watched bool        `json:"watched"` // Items says something
	Items   []string    `json:"items"`   // each is a remoteItem; the phone sends back a hash of what it was shown
	Acts    bool        `json:"acts"`    // the phone may answer
	Lock    bool        `json:"lock"`    // and allow things: it had a screen lock when it was paired
	Did     []remoteDid `json:"did,omitempty"`
	Talk    *remoteTalk `json:"talk,omitempty"` // that it has asked for
}

type remoteSays struct {
	Type string `json:"t"` // watch or act
	Mark string `json:"mark,omitempty"`
	Card string `json:"card,omitempty"` // the conversation that it shows, and whose part
	Who  string `json:"who,omitempty"`
	Body string `json:"body,omitempty"` // of an act: a remoteAct, as it was signed
	Sig  string `json:"sig,omitempty"`
}

func relayPath(pair string, more url.Values) string {
	q := url.Values{"pair": {pair}}
	for k, v := range more {
		q[k] = v
	}
	return "/api/relay/pc?" + q.Encode()
}

func (r *remote) put(ctx context.Context, c pushConf, pair string, n *note) *PushError {
	var said struct{ OK bool }
	bad := reach(ctx, r.client, c, "POST", relayPath(pair, nil), map[string]any{"msg": n}, 64<<10, &said)
	if bad == nil && !said.OK {
		bad = &PushError{Code: "other"}
	}
	if bad != nil && bad.Code == "path" { // it is there, but does not know this yet
		bad.Code = "old"
	}
	return bad
}

// went notes how a request went.
func (r *remote) went(bad *PushError) {
	r.mu.Lock()
	was := r.problem
	if r.problem = bad; bad == nil {
		r.okAt, r.failed, r.retryAt = r.now(), 0, time.Time{}
	} else {
		r.retryAt = r.now().Add(min(time.Second<<min(r.failed, 10), remoteWait))
		r.failed++
	}
	r.mu.Unlock()
	if (was == nil) != (bad == nil) || bad != nil && *was != *bad {
		r.h.changed()
	}
}

// pause is how long nothing is to be tried after a failure.
func (r *remote) pause() time.Duration {
	r.mu.Lock()
	defer r.mu.Unlock()
	return min(r.retryAt.Sub(r.now()), remoteWait) // more only if the clock was changed
}

// line is the pair that messages are for now.
func (r *remote) line() (pair string, ok bool) {
	c, ready := r.conf()
	r.mu.Lock()
	defer r.mu.Unlock()
	switch {
	case !ready:
		return "", false
	case r.shake != nil:
		return r.shake.id, true
	case r.phone != nil && r.phone.Server == c.Server:
		return r.phone.ID, true
	}
	return "", false
}

// speak sends what the phone does not know yet.
func (r *remote) speak() {
	changes, unsubscribe := r.h.subscribe()
	defer unsubscribe()
	tick := time.NewTicker(time.Second)
	defer tick.Stop()
	for {
		select {
		case <-r.h.checks.Done():
			return
		case <-r.wake:
		case <-tick.C:
		case <-changes:
			select {
			case <-r.h.checks.Done():
				return
			case <-time.After(200 * time.Millisecond): // several come together
			}
		}
		if r.expired() {
			r.stop("expired")
		}
		if r.pause() <= 0 {
			r.tell(r.h.checks)
		}
	}
}

func (r *remote) expired() bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.shake != nil && !r.now().Before(r.until)
}

func (r *remote) tell(ctx context.Context) {
	c, ready := r.conf()
	pair, ok := r.line()
	if !ready || !ok {
		return
	}
	r.posting.Lock()
	defer r.posting.Unlock()
	r.mu.Lock()
	if x := r.shake; x != nil {
		n := r.answer
		r.mu.Unlock()
		if n == nil {
			return
		}
		bad := r.put(ctx, c, pair, n)
		r.mu.Lock()
		if bad == nil && r.answer == n {
			r.answer = nil
		}
		r.mu.Unlock()
		r.went(bad)
		return
	}
	r.renew()
	watched := r.now().Before(r.watched)
	r.mu.Unlock()

	s := remoteState{Type: "state", Device: cmp.Or(c.Device, thisDevice()), Watched: watched, Items: []string{}}
	if watched {
		s.Items, _ = r.shownItems()
		s.Talk = r.talkFor()
	}
	r.mu.Lock()
	if p := r.phone; p != nil {
		s.Acts, s.Lock = !p.Off, p.Sign != ""
	}
	s.Did = r.results()
	r.mu.Unlock()
	raw, err := encode(s)
	if err != nil {
		return
	}
	r.mu.Lock()
	p := r.phone
	if p == nil || p.ID != pair || r.sent == string(raw) && r.sentMark == r.mark {
		r.mu.Unlock()
		return
	}
	s.Mark, s.At = r.mark, r.now().UnixMilli()
	seq, err := r.next()
	if err != nil {
		r.mu.Unlock()
		r.went(&PushError{Code: "keep", Detail: shorten(err.Error(), 200)})
		return
	}
	n, err := seal(p.Keys.Out, p.ID, toPhone, seq, s)
	r.mu.Unlock()
	if err != nil {
		return
	}
	bad := r.put(ctx, c, pair, &n)
	r.mu.Lock()
	if bad == nil && r.phone == p {
		r.sent, r.sentMark = string(raw), s.Mark
	}
	r.mu.Unlock()
	r.went(bad)
}

// next is a number that no message had before, not even before a restart: the
// phone takes nothing with one it knows. The caller holds the lock.
func (r *remote) next() (uint64, error) {
	if r.seq >= r.seqTop {
		was := r.phone.Seq
		r.phone.Seq = r.seq + seqAhead
		if err := r.keep(); err != nil {
			r.phone.Seq = was
			return 0, err
		}
		r.seqTop = r.phone.Seq
	}
	r.seq++
	return r.seq - 1, nil
}

// listen waits for messages of the phone.
func (r *remote) listen() {
	var after int64
	for {
		c, _ := r.conf()
		pair, ok := r.line()
		wait := r.pause()
		if !ok {
			wait = time.Second
		}
		if wait > 0 {
			select {
			case <-r.h.checks.Done():
				return
			case <-time.After(wait):
			}
			if !ok {
				continue
			}
		}
		ctx, cancel := context.WithCancel(r.h.checks)
		r.mu.Lock()
		r.cancel = cancel
		r.mu.Unlock()
		if now, _ := r.line(); now != pair { // it has changed before it could be cancelled
			cancel()
			continue
		}
		var got struct {
			OK   bool
			Slot bool
			Msgs []struct {
				ID  int64
				Msg note
			}
		}
		begun := time.Now()
		bad := reach(ctx, r.client, c, "GET", relayPath(pair, url.Values{"wait": {fmt.Sprint(pollFor)}, "after": {fmt.Sprint(after)}}), nil, 1<<20, &got)
		stopped := ctx.Err() != nil
		cancel()
		if r.h.checks.Err() != nil {
			return
		}
		if stopped {
			continue
		}
		if bad == nil && !got.OK {
			bad = &PushError{Code: "other"}
		}
		if bad != nil && (bad.Code == "path" || bad.Code == "other") {
			bad.Code = "old"
		}
		r.went(bad)
		if bad != nil {
			continue
		}
		for _, m := range got.Msgs {
			after = max(after, m.ID)
			r.hear(pair, m.Msg)
		}
		if !got.Slot { // the server was started anew and has forgotten it
			r.again(pair)
		}
		if early := leastPoll - time.Since(begun); early > 0 && len(got.Msgs) == 0 { // it should have waited
			select {
			case <-r.h.checks.Done():
				return
			case <-time.After(early):
			}
		}
	}
}

// again lets the last message be sent once more.
func (r *remote) again(pair string) {
	r.mu.Lock()
	if x := r.shake; x != nil && x.id == pair {
		if r.answer == nil && x.pub == "" {
			n := x.offer()
			if x.commit != "" {
				n = note{Kind: "nonce", Nonce: x.nonce, Mac: macOf(x.secret, "nonce", x.id, x.commit, x.nonce)}
			}
			r.answer = &n
		}
	} else {
		r.sent, r.sentMark = "", ""
	}
	r.mu.Unlock()
	nudge(r.wake)
}

// hear takes a message of the phone. Whatever is not in order is left aside
// without a word: only the phone could have made it right.
func (r *remote) hear(pair string, n note) {
	r.mu.Lock()
	defer r.mu.Unlock()
	if x := r.shake; x != nil {
		if x.id != pair || !r.now().Before(r.until) {
			return
		}
		switch n.Kind {
		case "join":
			if answer, err := x.joins(n); err == nil {
				r.answer = &answer
			}
		case "reveal":
			if x.reveals(n) == nil {
				r.until = r.now().Add(pairTime) // to compare
			}
		}
		nudge(r.wake)
		go r.h.changed()
		return
	}
	p := r.phone
	if p == nil || p.ID != pair || n.Seq <= r.heard {
		return
	}
	var says remoteSays
	if open(p.Keys.In, p.ID, toPC, n, &says) != nil {
		return
	}
	r.heard = n.Seq
	if says.Type == "act" {
		go r.act(*p, says)
		return
	}
	if r.renew(); says.Mark == "" || says.Mark != r.mark && says.Mark != r.markWas {
		return // from before, or somebody has held it back
	}
	first := !r.now().Before(r.watched)
	r.seenAt = r.now()
	if says.Type == "watch" {
		r.watched = r.now().Add(watchFor)
		if r.talk.card != says.Card || r.talk.who != says.Who {
			r.talk = openTalk{card: says.Card, who: says.Who}
		}
	}
	nudge(r.wake)
	if first {
		go r.h.changed()
	}
}

// ---- requests of the page ----

func (h *Hub) remoteRoutes(api *http.ServeMux) {
	view := func() (any, error) { return h.remote.view(), nil }
	api.HandleFunc("GET /api/remote", handle(func(*http.Request, struct{}) (any, error) { return view() }))
	api.HandleFunc("POST /api/remote/pair", handle(func(*http.Request, struct{}) (any, error) {
		if err := h.remote.begin(); err != nil {
			return nil, err
		}
		return view()
	}))
	api.HandleFunc("DELETE /api/remote/pair", handle(func(*http.Request, struct{}) (any, error) {
		h.remote.stop("cancelled")
		return view()
	}))
	api.HandleFunc("POST /api/remote/confirm", handle(func(_ *http.Request, in struct {
		Code      string
		StateOnly bool // from now on only what they do is told in the clear
	}) (any, error) {
		if err := h.remote.confirm(strings.TrimSpace(in.Code)); err != nil {
			return nil, err
		}
		defer h.changed()
		if in.StateOnly {
			p := h.push.Load()
			p.mu.Lock()
			c := p.conf
			p.mu.Unlock()
			if err := p.edit(PushEdit{On: c.On, Server: c.Server, Device: c.Device, Level: levelState}); err != nil {
				return nil, err
			}
		}
		return view()
	}))
	api.HandleFunc("PUT /api/remote", handle(func(_ *http.Request, in struct{ Off bool }) (any, error) {
		if err := h.remote.onlyLook(in.Off); err != nil {
			return nil, err
		}
		return view()
	}))
	api.HandleFunc("DELETE /api/remote", handle(func(*http.Request, struct{}) (any, error) {
		if err := h.remote.remove(); err != nil {
			return nil, err
		}
		return view()
	}))
}
