package server

import (
	"cmp"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakePhone does what RemoteCrypto.java and RemoteSession.java do.
type fakePhone struct {
	t         *testing.T
	base      string
	id        string
	secret    []byte
	key       *ecdh.PrivateKey
	nonce     string
	keys      keys
	code      string
	lock      *ecdsa.PrivateKey // nil without a screen lock
	seq, seen uint64
	after     int64
	mark      string
}

// relay stands in for relay.mjs.
type relay struct {
	*httptest.Server
	mu    sync.Mutex
	last  int64
	slots map[string]json.RawMessage
	ids   map[string]int64
	queue map[string][]map[string]any
	seen  []string // all that ever went through
	old   bool
}

func newRelay(t *testing.T) *relay {
	b := &relay{slots: map[string]json.RawMessage{}, ids: map[string]int64{}, queue: map[string][]map[string]any{}}
	b.Server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		say := func(code int, v any) { w.WriteHeader(code); json.NewEncoder(w).Encode(v) }
		side, pair := strings.TrimPrefix(r.URL.Path, "/api/relay/"), r.URL.Query().Get("pair")
		b.mu.Lock()
		defer b.mu.Unlock()
		if side != "pc" && side != "phone" {
			say(200, map[string]any{"ok": true})
			return
		}
		if b.old {
			say(404, map[string]any{"error": "not found"})
			return
		}
		if want := map[string]string{"pc": pushToken, "phone": "view"}[side]; r.Header.Get("Authorization") != "Bearer "+want || strings.Contains(r.URL.RawQuery, want) {
			say(401, map[string]any{})
			return
		}
		after, _ := strconv.ParseInt(r.URL.Query().Get("after"), 10, 64)
		b.last++
		if r.Method == "POST" {
			var in struct{ Msg json.RawMessage }
			json.NewDecoder(r.Body).Decode(&in)
			b.seen = append(b.seen, string(in.Msg))
			if side == "phone" {
				b.queue[pair] = append(b.queue[pair], map[string]any{"id": b.last, "msg": in.Msg})
			} else if b.slots[pair], b.ids[pair] = in.Msg, b.last; string(in.Msg) == "null" {
				delete(b.slots, pair)
			}
			say(200, map[string]any{"ok": true})
			return
		}
		if side == "phone" {
			if b.slots[pair] == nil || b.ids[pair] <= after {
				say(200, map[string]any{"ok": true, "id": after, "msg": nil})
			} else {
				say(200, map[string]any{"ok": true, "id": b.ids[pair], "msg": b.slots[pair]})
			}
			return
		}
		for end := time.Now().Add(3 * time.Second); time.Now().Before(end) && r.Context().Err() == nil; {
			for len(b.queue[pair]) > 0 && b.queue[pair][0]["id"].(int64) <= after {
				b.queue[pair] = b.queue[pair][1:]
			}
			if len(b.queue[pair]) > 0 {
				break
			}
			b.mu.Unlock()
			time.Sleep(10 * time.Millisecond)
			b.mu.Lock()
		}
		say(200, map[string]any{"ok": true, "slot": b.slots[pair] != nil, "msgs": append([]map[string]any{}, b.queue[pair]...)})
	}))
	t.Cleanup(b.Close)
	return b
}

func (b *relay) through() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return strings.Join(b.seen, "\n")
}

func (p *fakePhone) say(n note) {
	p.t.Helper()
	raw, _ := json.Marshal(map[string]any{"msg": n})
	req, _ := http.NewRequest("POST", p.base+"/api/relay/phone?pair="+p.id, strings.NewReader(string(raw)))
	req.Header.Set("Authorization", "Bearer view")
	resp, err := http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != 200 {
		p.t.Fatal(err, resp)
	}
	resp.Body.Close()
}

func (p *fakePhone) get() (n note, news bool) {
	p.t.Helper()
	req, _ := http.NewRequest("GET", fmt.Sprintf("%s/api/relay/phone?pair=%s&after=%d", p.base, p.id, p.after), nil)
	req.Header.Set("Authorization", "Bearer view")
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer resp.Body.Close()
	var got struct {
		ID  int64
		Msg *note
	}
	json.NewDecoder(resp.Body).Decode(&got)
	if got.Msg == nil {
		return note{}, false
	}
	p.after = got.ID
	return *got.Msg, true
}

func (p *fakePhone) wait(what string, ok func(note) bool) {
	p.t.Helper()
	for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
		if n, news := p.get(); news && ok(n) {
			return
		}
	}
	p.t.Fatal("the phone does not get", what)
}

// scan reads the link and goes on until there are digits to compare.
func scan(t *testing.T, link string, lock *ecdsa.PrivateKey) *fakePhone {
	t.Helper()
	u, err := url.Parse(link)
	if err != nil || u.Scheme != "aidashboard" || u.Host != "pair" {
		t.Fatal(link, err)
	}
	q := u.Query()
	p := &fakePhone{t: t, base: q.Get("server"), id: q.Get("pair"), seq: 1, lock: lock}
	p.secret, _ = b64.DecodeString(q.Get("key"))
	x, _ := newHandshake()
	p.key, p.nonce = x.key, x.nonce
	var pc note
	p.wait("the offer", func(n note) bool {
		pc = n
		return n.Kind == "offer" && signed(p.secret, n.Mac, "offer", p.id, n.Pub)
	})
	pub, lockPub := b64.EncodeToString(p.key.PublicKey().Bytes()), ""
	if lock != nil {
		lockPub = b64.EncodeToString(must(lock.PublicKey.Bytes()))
	}
	commit := b64.EncodeToString(hashed("commit", p.id, pub, p.nonce, lockPub))
	p.say(note{Kind: "join", Commit: commit, Mac: macOf(p.secret, "join", p.id, pc.Pub, commit)})
	var nonce string
	p.wait("the number", func(n note) bool {
		nonce = n.Nonce
		return n.Kind == "nonce" && signed(p.secret, n.Mac, "nonce", p.id, commit, n.Nonce)
	})
	name := b64.EncodeToString([]byte("小米 14"))
	p.say(note{Kind: "reveal", Pub: pub, Nonce: p.nonce, Name: name, Sign: lockPub, Mac: macOf(p.secret, "reveal", p.id, pub, p.nonce, name, lockPub)})
	raw, _ := b64.DecodeString(pc.Pub)
	other, _ := ecdh.P256().NewPublicKey(raw)
	shared, _ := p.key.ECDH(other)
	all := hashed("all", p.id, pc.Pub, pub, nonce, p.nonce, lockPub)
	p.keys, _ = agreed(shared, p.secret, all)
	p.code = digits(all)
	return p
}

// state waits for something that the phone can read.
func (p *fakePhone) state(what string, ok func(remoteState) bool) (s remoteState) {
	p.t.Helper()
	p.wait(what, func(n note) bool {
		s = remoteState{}
		if n.Seq <= p.seen || open(p.keys.Out, p.id, toPhone, n, &s) != nil {
			return false
		}
		p.seen, p.mark = n.Seq, cmp.Or(s.Mark, p.mark)
		return ok(s)
	})
	return s
}

func (p *fakePhone) tell(v any) note {
	p.t.Helper()
	n, err := seal(p.keys.In, p.id, toPC, p.seq, v)
	if err != nil {
		p.t.Fatal(err)
	}
	p.seq++
	p.say(n)
	return n
}

func TestRemote(t *testing.T) {
	quickly(t)
	e := team(t, true, true)
	b := newRelay(t)
	view := func() (v RemoteView) { e.must("GET", "/api/remote", nil, &v); return }
	waitFor := func(what string, ok func(RemoteView) bool) RemoteView {
		t.Helper()
		for end := time.Now().Add(8 * time.Second); time.Now().Before(end); time.Sleep(15 * time.Millisecond) {
			if v := view(); ok(v) {
				return v
			}
		}
		t.Fatalf("no %s: %+v", what, view())
		return RemoteView{}
	}
	begin := func() string {
		t.Helper()
		var v RemoteView
		e.must("POST", "/api/remote/pair", nil, &v)
		if v.Pair == nil || strings.Contains(v.Pair.Link, pushToken) || strings.Contains(v.Pair.Link, "oken") {
			t.Fatalf("%+v", v.Pair)
		}
		return v.Pair.Link
	}
	if e.call("POST", "/api/remote/pair", nil, nil) == nil {
		t.Error("without a dashboard")
	}
	e.must("PUT", "/api/push", PushEdit{On: true, Server: b.URL, Token: pushToken, Device: "desk", Level: levelFull}, nil)

	// An old server cannot do this, and that is said.
	b.mu.Lock()
	b.old = true
	b.mu.Unlock()
	begin()
	waitFor("problem", func(v RemoteView) bool { return v.Error != nil && v.Error.Code == "old" })
	b.mu.Lock()
	b.old = false
	b.mu.Unlock()
	e.must("DELETE", "/api/remote/pair", nil, nil)
	if v := view(); v.Pair != nil || v.Over != "cancelled" {
		t.Errorf("%+v", v)
	}

	p := scan(t, begin(), nil)
	v := waitFor("digits", func(v RemoteView) bool { return v.Pair != nil && v.Pair.Code != "" })
	if v.Pair.Code != p.code || len(p.code) != 6 || v.Pair.Name != "小米 14" || v.Pair.Link != "" || v.Phone != nil {
		t.Errorf("%+v, and the phone has %s", v.Pair, p.code)
	}
	wrong := fmt.Sprintf("%06d", (must(strconv.Atoi(p.code))+1)%1_000_000)
	if e.call("POST", "/api/remote/confirm", map[string]any{"code": wrong}, nil) == nil {
		t.Error("other digits will do")
	}
	e.must("POST", "/api/remote/confirm", map[string]any{"code": p.code, "stateOnly": true}, nil)
	if v := view(); v.Phone == nil || v.Phone.Name != "小米 14" || v.Pair != nil {
		t.Errorf("%+v", v)
	}
	if v := e.hub.push.Load().view(); v.Level != levelState || !v.On || !v.HasToken {
		t.Errorf("%+v", v)
	}
	if info := must(os.Stat(filepath.Join(e.home, "remote.json"))); info.Mode().Perm() != 0o600 {
		t.Error(info.Mode())
	}

	// Nothing to see leaves the computer until the phone says that it looks.
	const secret = "rm -rf the-secret-folder"
	go e.tool("plan", ToolArgs{Plan: "Of medium size.", Parts: "api :: codex :: " + secret + " :: alone"})
	e.until("plan", func(s State) bool { return s.Terminals[0].Status.Kind == "plan" })
	s := p.state("a sign of life", func(s remoteState) bool { return s.Mark != "" })
	if s.Watched || len(s.Items) > 0 || s.Device != "desk" {
		t.Errorf("%+v", s)
	}
	stale := p.tell(remoteSays{Type: "watch", Mark: "from-long-ago"})
	time.Sleep(200 * time.Millisecond)
	if view().Phone.Watching {
		t.Error("an old message counts")
	}
	p.tell(remoteSays{Type: "watch", Mark: s.Mark})
	s = p.state("the plan", func(s remoteState) bool { return s.Watched && len(s.Items) == 1 })
	var x remoteItem
	json.Unmarshal([]byte(s.Items[0]), &x)
	if !s.Acts || s.Lock {
		t.Error("it had no screen lock")
	}
	if x.Kind != "plan" || len(x.Parts) != 1 || x.Parts[0].What != secret || x.Parts[0].Agent != "codex" || x.Card != e.lead || x.Cut || !strings.HasPrefix(x.ID, e.lead+".") {
		t.Errorf("%+v", x)
	}
	if v := view(); !v.Phone.Watching {
		t.Errorf("%+v", v.Phone)
	}
	if strings.Contains(b.through(), "secret-folder") || strings.Contains(b.through(), "Of medium size") {
		t.Error("the server can read it")
	}
	p.say(stale) // once more, which does nothing
	p.say(note{Kind: "sealed", Seq: 99, Nonce: stale.Nonce, Data: stale.Data})

	// The server forgets everything, and gets it again.
	b.mu.Lock()
	clear(b.slots)
	b.mu.Unlock()
	p.state("the plan again", func(s remoteState) bool { return len(s.Items) == 1 })

	// What is decided on the computer is gone from the phone.
	e.must("POST", "/api/terminals/"+e.lead+"/plan", map[string]any{"approve": false, "note": "smaller"}, nil)
	p.state("that nothing waits", func(s remoteState) bool { return s.Watched && len(s.Items) == 0 })

	// After a restart the phone is still known, and no number comes twice.
	was := p.seen
	e.hub.Close()
	h2 := must(NewHub(e.home))
	defer h2.Close()
	if h2.remote.phone == nil || h2.remote.seq <= was {
		t.Fatal(h2.remote.phone, h2.remote.seq, was)
	}
	s = p.state("a sign of life", func(s remoteState) bool { return s.Type == "state" && !s.Watched })
	if s.Mark == "" {
		t.Error("no mark")
	}

	// Removed is removed.
	old := p.keys
	if err := h2.remote.remove(); err != nil {
		t.Fatal(err)
	}
	p.state("that it is removed", func(s remoteState) bool { return s.Type == "removed" })
	if _, err := os.Stat(filepath.Join(e.home, "remote.json")); err == nil || h2.remote.view().Phone != nil {
		t.Error("still there")
	}
	p.keys = old
	p.tell(remoteSays{Type: "watch", Mark: s.Mark})
	time.Sleep(300 * time.Millisecond)
	if n, news := p.get(); news {
		t.Errorf("it still gets something: %+v", n)
	}
}

// Nobody can take the place of the phone, or of the computer.
func TestHandshake(t *testing.T) {
	pc := must(newHandshake())
	offer := pc.offer()
	if !signed(pc.secret, offer.Mac, "offer", pc.id, offer.Pub) || signed(random(32), offer.Mac, "offer", pc.id, offer.Pub) {
		t.Error("offer")
	}
	phone := must(newHandshake())
	pub, nonce := phone.ownPub(), phone.nonce
	commit := b64.EncodeToString(hashed("commit", pc.id, pub, nonce, ""))
	join := note{Kind: "join", Commit: commit, Mac: macOf(pc.secret, "join", pc.id, offer.Pub, commit)}
	bad := join
	bad.Mac = macOf(random(32), "join", pc.id, offer.Pub, commit)
	if _, err := pc.joins(bad); err == nil {
		t.Error("somebody without the secret has joined")
	}
	if pc.reveals(note{}) == nil {
		t.Error("revealed before it joined")
	}
	if _, err := pc.joins(join); err != nil {
		t.Fatal(err)
	}
	if _, err := pc.joins(join); err != nil {
		t.Error("the answer was lost, and there is no second one")
	}
	other := b64.EncodeToString(hashed("commit", pc.id, offer.Pub, nonce, ""))
	if _, err := pc.joins(note{Kind: "join", Commit: other, Mac: macOf(pc.secret, "join", pc.id, offer.Pub, other)}); err == nil {
		t.Error("a second phone has joined")
	}
	reveal := func(pub, nonce, name string) note {
		return note{Kind: "reveal", Pub: pub, Nonce: nonce, Name: name, Mac: macOf(pc.secret, "reveal", pc.id, pub, nonce, name, "")}
	}
	if pc.reveals(reveal(must(newHandshake()).ownPub(), nonce, "")) == nil || pc.reveals(reveal(pub, pc.nonce, "")) == nil || pc.code != "" {
		t.Error("another key than it was bound to")
	}
	added := reveal(pub, nonce, "")
	added.Sign = pub
	added.Mac = macOf(pc.secret, "reveal", pc.id, pub, nonce, "", pub)
	if pc.reveals(added) == nil {
		t.Error("another key to sign with than it was bound to")
	}
	if err := pc.reveals(reveal(pub, nonce, b64.EncodeToString([]byte(" my \n phone ")))); err != nil || pc.name != "my phone" || len(pc.code) != 6 {
		t.Error(err, pc.name, pc.code)
	}
	// A point that is not on the curve.
	pc2 := must(newHandshake())
	raw := must(b64.DecodeString(pub))
	raw[64] ^= 1
	off := b64.EncodeToString(raw)
	commit = b64.EncodeToString(hashed("commit", pc2.id, off, nonce, ""))
	pc2.commit = commit
	if pc2.reveals(note{Kind: "reveal", Pub: off, Nonce: nonce, Mac: macOf(pc2.secret, "reveal", pc2.id, off, nonce, "", "")}) == nil {
		t.Error("not on the curve")
	}
}

func TestSeal(t *testing.T) {
	key := random(32)
	n := must(seal(key, "pair", toPhone, 7, map[string]string{"a": "<b>"}))
	var got map[string]string
	if err := open(key, "pair", toPhone, n, &got); err != nil || got["a"] != "<b>" {
		t.Fatal(err, got)
	}
	same := must(seal(key, "pair", toPhone, 7, map[string]string{"a": "<b>"}))
	if same.Nonce == n.Nonce || len(must(b64.DecodeString(n.Nonce))) != 12 {
		t.Error("the nonce")
	}
	for what, f := range map[string]func(*note) (string, string, []byte){
		"another pair":      func(*note) (string, string, []byte) { return "other", toPhone, key },
		"sent back":         func(*note) (string, string, []byte) { return "pair", toPC, key },
		"another number":    func(n *note) (string, string, []byte) { n.Seq++; return "pair", toPhone, key },
		"another key":       func(*note) (string, string, []byte) { return "pair", toPhone, random(32) },
		"another nonce":     func(n *note) (string, string, []byte) { n.Nonce = same.Nonce; return "pair", toPhone, key },
		"a short nonce":     func(n *note) (string, string, []byte) { n.Nonce = "AAAA"; return "pair", toPhone, key },
		"a changed letter":  func(n *note) (string, string, []byte) { n.Data = "A" + n.Data[1:]; return "pair", toPhone, key },
		"nothing in it":     func(n *note) (string, string, []byte) { n.Data = ""; return "pair", toPhone, key },
		"of the wrong kind": func(n *note) (string, string, []byte) { n.Kind = "offer"; return "pair", toPhone, key },
	} {
		x := n
		pair, dir, k := f(&x)
		if x.Data == n.Data && what == "a changed letter" {
			x.Data = "B" + n.Data[1:]
		}
		if open(k, pair, dir, x, &got) == nil {
			t.Error("opened:", what)
		}
	}
}

// The app has to come to the same results, see RemoteCryptoTest in ai-dashboard.
// Set TENGEN_WRITE to write the file anew.
func TestRemoteVectors(t *testing.T) {
	fixed := func(b byte, n int) []byte { return []byte(strings.Repeat(string(rune(b)), n)) }
	key := func(b byte) *ecdh.PrivateKey { return must(ecdh.P256().NewPrivateKey(fixed(b, 32))) }
	pc := &handshake{id: "pair-for-the-test-01", secret: fixed(3, 32), key: key(1), nonce: b64.EncodeToString(fixed(4, 16))}
	pub, nonce := b64.EncodeToString(key(2).PublicKey().Bytes()), b64.EncodeToString(fixed(5, 16))
	lock := b64.EncodeToString(key(8).PublicKey().Bytes())
	commit := b64.EncodeToString(hashed("commit", pc.id, pub, nonce, lock))
	name := b64.EncodeToString([]byte("手机"))
	join := note{Kind: "join", Commit: commit, Mac: macOf(pc.secret, "join", pc.id, pc.ownPub(), commit)}
	answer := must(pc.joins(join))
	reveal := note{Kind: "reveal", Pub: pub, Nonce: nonce, Name: name, Sign: lock, Mac: macOf(pc.secret, "reveal", pc.id, pub, nonce, name, lock)}
	if err := pc.reveals(reveal); err != nil {
		t.Fatal(err)
	}
	const text = `{"t":"state","text":"删除 <a> & \"b\""}`
	down := must(sealWith(pc.keys.Out, fixed(6, 12), pc.id, toPhone, 12345678901, []byte(text)))
	up := must(sealWith(pc.keys.In, fixed(7, 12), pc.id, toPC, 1, []byte(text)))
	raw := must(json.MarshalIndent(map[string]any{
		"pair": pc.id, "secret": b64.EncodeToString(pc.secret), "phoneKey": b64.EncodeToString(fixed(2, 32)), "phoneNonce": nonce, "phoneName": "手机",
		"offer": pc.offer(), "join": join, "nonce": answer, "reveal": reveal, "code": pc.code,
		"toPhoneKey": b64.EncodeToString(pc.keys.Out), "toPcKey": b64.EncodeToString(pc.keys.In), "text": text, "down": down, "up": up, "upNonce": b64.EncodeToString(fixed(7, 12)),
		"item": text, "itemHash": itemHash(text), "act": text, "actHash": b64.EncodeToString(hashed("act", pc.id, text)),
	}, "", "  "))
	file := filepath.Join("testdata", "remote.json")
	if os.Getenv("TENGEN_WRITE") != "" {
		if err := os.WriteFile(file, append(raw, '\n'), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if want := must(os.ReadFile(file)); strings.TrimSpace(strings.ReplaceAll(string(want), "\r", "")) != string(raw) {
		t.Errorf("the app would not understand this any more:\n%s", raw)
	}
}

func TestRemoteAfterSleep(t *testing.T) {
	now := time.Now().Round(0)
	r := &remote{now: func() time.Time { return now }}
	r.renew()
	first := r.mark
	now = now.Add(markEvery - time.Second)
	if r.renew(); r.mark != first {
		t.Error("too soon")
	}
	now = now.Add(2 * time.Second)
	if r.renew(); r.mark == first || r.markWas != first {
		t.Error("what is on its way does not count any more")
	}
	second := r.mark
	now = now.Add(time.Hour)
	if r.renew(); r.mark == second || r.markWas != "" {
		t.Error("what was sent before it slept still counts")
	}
	third := r.mark
	now = now.Add(-2 * time.Hour)
	if r.renew(); r.mark == third || r.markWas != "" {
		t.Error("the clock was set back")
	}
}

func TestFitting(t *testing.T) {
	long := strings.Repeat("字", mostText+1)
	list := fitting([]remoteItem{{Text: "short", Can: []string{"deny", "allow"}}, {Text: long, Can: []string{"deny", "allow"}}, {Text: strings.Repeat("x", 30_000)}, {Text: "last"}})
	raw := must(encode(list))
	if len(list) != 4 || list[0].Cut || !list[1].Cut || !list[2].Cut && len(raw) > mostSent || len(raw) > mostSent+100 {
		t.Error(len(list), len(raw))
	}
	for _, x := range list {
		if !x.Cut && (x.Text == "" || strings.HasSuffix(x.Text, "…")) {
			t.Errorf("not marked: %.40q", x.Text)
		}
	}
	raws := []string{}
	for _, x := range list {
		raws = append(raws, string(must(encode(x))))
		if x.Cut && (slices.Contains(x.Can, "allow") || x.Never == "") {
			t.Errorf("may be allowed: %+v", x.Can)
		}
	}
	n := must(seal(random(32), "pair", toPhone, 1, remoteState{Items: raws}))
	if raw := must(encode(map[string]any{"msg": n})); len(raw) > 256<<10 {
		t.Error("too much for the dashboard:", len(raw))
	}
}

// tap does what the page of the app does: it takes what was shown, and signs.
func (p *fakePhone) tap(do string, raw string, change func(a *remoteAct), lock *ecdsa.PrivateKey) remoteAct {
	p.t.Helper()
	var x remoteItem
	json.Unmarshal([]byte(raw), &x)
	a := remoteAct{ID: b64.EncodeToString(random(9)), Mark: p.mark, Do: do, Item: x.ID, Hash: itemHash(raw), Card: x.Card}
	if change != nil {
		change(&a)
	}
	body := string(must(encode(a)))
	says := remoteSays{Type: "act", Body: body}
	if lock != nil {
		says.Sig = b64.EncodeToString(must(ecdsa.SignASN1(rand.Reader, lock, hashed("act", p.id, body))))
	}
	p.tell(says)
	return a
}

// result waits for what became of it.
func (p *fakePhone) result(a remoteAct) remoteDid {
	p.t.Helper()
	var out remoteDid
	p.state("the result of "+a.Do, func(s remoteState) bool {
		for _, d := range s.Did {
			if d.ID == a.ID {
				out = d
			}
		}
		return out.ID != ""
	})
	return out
}

func TestPhoneActs(t *testing.T) {
	e := team(t, true, false)
	b := newRelay(t)
	ask := filepath.Join(e.data, "ask")
	os.WriteFile(ask, []byte(fakeAsk), 0o755)
	e.must("PUT", "/api/push", PushEdit{On: true, Server: b.URL, Token: pushToken, Level: levelState}, nil)
	var v RemoteView
	e.must("POST", "/api/remote/pair", nil, &v)
	key := must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	p := scan(t, v.Pair.Link, key)
	e.until("digits", func(State) bool { x := e.hub.remote.view(); return x.Pair != nil && x.Pair.Code != "" })
	e.must("POST", "/api/remote/confirm", map[string]any{"code": p.code}, nil)
	p.state("a sign of life", func(s remoteState) bool { return s.Mark != "" && s.Lock })
	p.tell(remoteSays{Type: "watch", Mark: p.mark})

	item := func(text string) (raw string, x remoteItem) {
		t.Helper()
		p.state("question about "+text, func(s remoteState) bool {
			for _, i := range s.Items {
				x = remoteItem{}
				if json.Unmarshal([]byte(i), &x); x.Kind != "other" && strings.Contains(x.Text, text) {
					raw = i
					return true
				}
			}
			return false
		})
		return
	}
	said := func(id, want string) {
		t.Helper()
		e.until(want, func(State) bool { return strings.Contains(e.talk(id), want) })
	}
	helper := func(cmd string) string {
		t.Helper()
		return e.begin(ToolArgs{Task: ask + " '" + cmd + "'", Name: "asks"})
	}

	// It is allowed with the finger of the user, and with nothing else.
	one := helper("npm install one")
	raw, x := item("npm install one")
	if x.Kind != "command" || fmt.Sprintf("%v %v %v", x.Can, x.Warn, x.Never) != "[deny allow] [install] " || x.Who != "asks" || x.Card != e.lead {
		t.Fatalf("%+v", x)
	}
	stranger := must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	for why, try := range map[string]func() remoteAct{
		"lock":     func() remoteAct { return p.tap("allow", raw, nil, nil) },
		"lock ":    func() remoteAct { return p.tap("allow", raw, nil, stranger) },
		"late":     func() remoteAct { return p.tap("allow", raw, func(a *remoteAct) { a.Mark = "from-long-ago" }, key) },
		"changed":  func() remoteAct { return p.tap("allow", strings.Replace(raw, "one", "two", 1), nil, key) },
		"answered": func() remoteAct { return p.tap("allow", raw, func(a *remoteAct) { a.Item = "0.1" }, key) },
		"computer": func() remoteAct { return p.tap("always", raw, nil, key) },
	} {
		if d := p.result(try()); d.OK || d.Why != strings.TrimSpace(why) {
			t.Errorf("%s: %+v", why, d)
		}
	}
	// What was signed for one thing does not count for another.
	body := string(must(encode(remoteAct{ID: "x1", Mark: p.mark, Do: "allow", Item: x.ID, Hash: itemHash(raw)})))
	p.tell(remoteSays{Type: "act", Body: body, Sig: b64.EncodeToString(must(ecdsa.SignASN1(rand.Reader, key, hashed("act", p.id, body+" "))))})
	if d := p.result(remoteAct{ID: "x1", Do: "allow"}); d.Why != "lock" {
		t.Errorf("%+v", d)
	}
	if strings.Contains(e.talk(one), "allowed") {
		t.Fatal("it was done all the same")
	}
	a := p.tap("allow", raw, nil, key)
	if d := p.result(a); !d.OK || d.Why != "" {
		t.Fatalf("%+v", d)
	}
	said(one, "allowed npm install one")
	x1 := must(e.hub.terminal(one))
	if last := x1.Log[len(x1.Log)-1]; last.Kind != "allow" || last.With != "phone" || last.Text != "npm install one" {
		t.Errorf("%+v", last)
	}

	// The same command once more, and the answer from before once more.
	two := helper("npm install one")
	raw2, y := item("npm install one")
	if y.ID == x.ID {
		t.Fatal("not another question")
	}
	p.tap("allow", raw, func(n *remoteAct) { n.ID = a.ID }, key) // sent again: it was done
	if d := p.result(p.tap("allow", raw, nil, key)); d.Why != "answered" {
		t.Errorf("%+v", d)
	}
	if strings.Contains(e.talk(two), "allowed") {
		t.Fatal("an answer has counted twice")
	}
	// To say no needs no finger.
	if d := p.result(p.tap("deny", raw2, nil, nil)); !d.OK {
		t.Errorf("%+v", d)
	}
	said(two, "denied npm install one")

	// What can do harm is only refused from here.
	three := helper("rm -rf everything")
	raw, x = item("rm -rf everything")
	if fmt.Sprintf("%v %v", x.Can, x.Never) != "[deny] delete" {
		t.Errorf("%+v", x)
	}
	if d := p.result(p.tap("allow", raw, nil, key)); d.Why != "computer" {
		t.Errorf("%+v", d)
	}
	// Somebody at the computer is faster.
	e.must("POST", "/api/terminals/"+three+"/answer", map[string]any{"menu": x.ID, "option": 0, "verdict": "allow", "about": "rm"}, nil)
	said(three, "allowed rm")
	if d := p.result(p.tap("deny", raw, nil, nil)); d.Why != "answered" {
		t.Errorf("%+v", d)
	}

	// The user can take it all back at once, also after a restart.
	four := helper("npm install four")
	raw, _ = item("npm install four")
	e.must("PUT", "/api/remote", map[string]any{"off": true}, nil)
	if d := p.result(p.tap("deny", raw, nil, nil)); d.Why != "off" {
		t.Errorf("%+v", d)
	}
	if !strings.Contains(string(must(os.ReadFile(filepath.Join(e.home, "remote.json")))), `"off": true`) {
		t.Error("not kept")
	}
	e.must("PUT", "/api/remote", map[string]any{"off": false}, nil)
	if d := p.result(p.tap("stop", raw, nil, nil)); !d.OK {
		t.Errorf("%+v", d)
	}
	e.until("nobody waits", func(State) bool { return len(e.hub.remoteItems()) == 0 })
	if strings.Contains(e.talk(four), "allowed") {
		t.Error("stopped, and allowed")
	}
	// All of it is written down.
	log := string(must(os.ReadFile(filepath.Join(e.home, "remote.log"))))
	contains(t, "the log", log, `"do":"allow","about":"the task：npm install one"}`, `"why":"lock"`, `"why":"computer"`, `"why":"off"`, `"do":"stop"`)
	if v := e.hub.remote.view(); len(v.Phone.Log) != mostShown || v.Phone.Log[mostShown-1].Do != "stop" || len(newRemote(e.home, e.hub).log) != mostShown {
		t.Errorf("%+v", v.Phone.Log)
	}
}

func TestPhonePlan(t *testing.T) {
	e := team(t, true, true)
	key := must(ecdsa.GenerateKey(elliptic.P256(), rand.Reader))
	r := e.hub.remote
	r.phone = &paired{ID: "p", Sign: b64.EncodeToString(must(key.PublicKey.Bytes())), Keys: keys{random(32), random(32)}}
	act := func(do, raw, text string) (d remoteDid) {
		t.Helper()
		var x remoteItem
		json.Unmarshal([]byte(raw), &x)
		body := string(must(encode(remoteAct{ID: b64.EncodeToString(random(6)), Mark: r.mark, Do: do, Item: x.ID, Hash: itemHash(raw), Text: text})))
		r.act(*r.phone, remoteSays{Type: "act", Body: body, Sig: b64.EncodeToString(must(ecdsa.SignASN1(rand.Reader, key, hashed("act", "p", body))))})
		return r.did[len(r.did)-1]
	}
	told := make(chan string, 1)
	propose := func() string {
		t.Helper()
		go func() {
			s, err := e.tool("plan", ToolArgs{Plan: "Small.", Parts: "api :: codex :: the api :: alone"})
			told <- fmt.Sprint(s, err)
		}()
		e.until("plan", func(s State) bool { return s.Terminals[0].Status.Kind == "plan" })
		raw, _ := r.shownItems()
		return raw[0]
	}
	first := propose()
	if d := act("return", first, " "); d.OK || d.Why != "failed" {
		t.Errorf("nothing to change: %+v", d)
	}
	if d := act("return", first, "smaller"); !d.OK {
		t.Errorf("%+v", d)
	}
	contains(t, "what the lead is told", <-told, "wants changes: smaller")
	second := propose()
	if d := act("agree", first, ""); d.Why != "answered" {
		t.Errorf("another plan: %+v", d)
	}
	if d := act("agree", second, "in blue"); !d.OK {
		t.Errorf("%+v", d)
	}
	contains(t, "what the lead is told", <-told, "approved", "in blue")
}
