package server

import (
	"bufio"
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"tengen/internal/store"
	"tengen/internal/term"
)

// The phone answers what waits for the user. Six things have to be in order
// before anything is done: it is encrypted with the key of the phone (hear), it
// comes for the first time, it was made just now, the question still waits, the
// phone has shown the same as there is here, and it is something that may be
// done from there. Whatever is not in order does nothing, and the phone is told.

const (
	mostActs  = 50
	keepDid   = 3 * time.Minute // the phone waits less long for a result
	mostSaid  = 4000            // characters of an answer
	mostShown = 5               // entries of the log in the settings
)

// remoteAct is something that the user has done on the phone.
type remoteAct struct {
	ID      string `json:"id"` // of its own, and the same if it is sent again
	Mark    string `json:"mark"`
	Do      string `json:"do"`             // allow, deny, answer, agree, return, stop, say or go
	Item    string `json:"item"`           // the ID of a remoteItem
	Hash    string `json:"hash"`           // of all that was shown of it
	Card    string `json:"card,omitempty"` // to stop, say or go: the conversation
	Who     string `json:"who,omitempty"`  // to say or go: to whom
	Options []int  `json:"options"`
	Text    string `json:"text"`
}

// remoteDid is what became of it. Why is empty if it was done, or answered,
// changed, computer (it can only be done there), late, lock, off or failed. What
// was said can also be too long, a command, or have come while it asks something
// first, is busy, has another one in the queue, or is gone. Detail is "queued"
// if it is told later.
type remoteDid struct {
	ID     string `json:"id"`
	OK     bool   `json:"ok"`
	Why    string `json:"why,omitempty"`
	Detail string `json:"detail,omitempty"`
	at     time.Time
	busy   bool
}

// needsLock are the ones that make an agent do something. To say no and to stop
// must always be possible.
func needsLock(do string) bool { return do != "deny" && do != "stop" }

func itemHash(raw string) string { return b64.EncodeToString(hashed("item", raw)) }

// shownItems is what the phone gets to see, as text and as it is here.
func (r *remote) shownItems() (raw []string, list []remoteItem) {
	raw, list = []string{}, r.h.remoteItems()
	for _, x := range list {
		b, err := encode(x)
		if err != nil {
			b = []byte("{}")
		}
		raw = append(raw, string(b))
	}
	return
}

// results are for the phone. The caller holds the lock.
func (r *remote) results() (out []remoteDid) {
	r.did = slices.DeleteFunc(r.did, func(d remoteDid) bool { return r.now().Sub(d.at) > 2*keepDid })
	for _, d := range r.did {
		if !d.busy && r.now().Sub(d.at) < keepDid {
			out = append(out, d)
		}
	}
	return
}

func (r *remote) act(p paired, says remoteSays) {
	var a remoteAct
	if json.Unmarshal([]byte(says.Body), &a) != nil || a.ID == "" || len(a.ID) > 64 {
		return
	}
	r.mu.Lock()
	if r.phone == nil || r.phone.ID != p.ID || len(r.did) >= mostActs || slices.ContainsFunc(r.did, func(d remoteDid) bool { return d.ID == a.ID }) {
		r.mu.Unlock() // it is being done, or was, and the phone gets the result
		return
	}
	r.renew()
	fresh := a.Mark != "" && (a.Mark == r.mark || a.Mark == r.markWas)
	r.did = append(r.did, remoteDid{ID: a.ID, at: r.now(), busy: true})
	r.seenAt, r.watched = r.now(), r.now().Add(watchFor)
	off := r.phone.Off
	r.mu.Unlock()

	why, detail, about := "", "", ""
	switch {
	case !fresh:
		why = "late"
	case off:
		why = "off"
	case needsLock(a.Do) && !unlocked(p.Sign, p.ID, says.Body, says.Sig):
		why = "lock"
	default:
		if a.Do != "stop" { // which must not have to wait for anything
			r.acting.Lock()
		}
		about, why, detail = r.do(a)
		if a.Do != "stop" {
			r.acting.Unlock()
		}
	}
	r.mu.Lock()
	for i := range r.did {
		if r.did[i].ID == a.ID {
			r.did[i] = remoteDid{ID: a.ID, OK: why == "", Why: why, Detail: detail, at: r.now()}
		}
	}
	r.keepLog(remoteLog{At: r.now(), Do: a.Do, About: about, Why: why})
	r.mu.Unlock()
	r.reread()
	r.h.changed()
}

// do carries out what is still in order.
func (r *remote) do(a remoteAct) (about, why, detail string) {
	h := r.h
	if a.Do == "say" || a.Do == "go" {
		return r.say(a)
	}
	if a.Do == "stop" {
		t, err := h.terminal(a.Card)
		if err != nil {
			return "", "answered", ""
		}
		w, _, err := h.workspace(t.WorkspaceID)
		if err == nil {
			err = h.StopTask(cmp.Or(w.TaskID, w.ID))
		}
		for _, x := range h.remoteItems() { // who waits for an answer does not work, and is not stopped by that
			if err == nil && x.Card == a.Card && x.Kind != "other" {
				err = h.Interrupt(x.terminal)
			}
		}
		return failed(w.Name, err)
	}
	raw, list := r.shownItems()
	i := slices.IndexFunc(list, func(x remoteItem) bool { return x.ID == a.Item })
	if i < 0 {
		return "", "answered", ""
	}
	x := list[i]
	about = shorten(strings.Join(strings.Fields(x.Talk+"："+textOf(x)), " "), 200)
	if itemHash(raw[i]) != a.Hash {
		return about, "changed", ""
	}
	if !slices.Contains(x.Can, a.Do) {
		return about, "computer", ""
	}
	said := strings.TrimSpace(cutAt(a.Text, mostSaid))
	switch a.Do {
	case "allow", "deny":
		at := x.yes
		if a.Do == "deny" {
			at = x.no
		}
		if at < 0 {
			return about, "computer", ""
		}
		_, why, detail = failed("", h.answerFrom("phone", x.terminal, x.menu, term.Choice{Option: at}, a.Do, textOf(x)))
	case "answer":
		c := term.Choice{Text: said}
		var words []string
		for _, n := range a.Options {
			if n < 0 || n >= len(x.Options) || x.Options[n].Write || slices.Contains(c.Options, n) {
				return about, "changed", ""
			}
			c.Options, words = append(c.Options, n), append(words, x.Options[n].Label)
		}
		if said != "" {
			words = append(words, said)
		}
		if len(words) == 0 || !x.Multi && len(words) > 1 {
			return about, "changed", ""
		}
		if !x.Multi && said == "" {
			c = term.Choice{Option: a.Options[0]}
		}
		_, why, detail = failed("", h.answerFrom("phone", x.terminal, x.menu, c, "answer", strings.Join(words, "、")))
	case "agree", "return":
		_, why, detail = failed("", h.DecidePlan(x.terminal, a.Do == "agree", said, nil, x.plan))
	default:
		why = "computer"
	}
	return
}

// textOf is what a thing is about, for people.
func textOf(x remoteItem) string {
	if x.File != "" {
		return x.File
	}
	return x.Text
}

func failed(about string, err error) (string, string, string) {
	switch {
	case err == nil:
		return about, "", ""
	case errors.Is(err, errNotFound), strings.Contains(err.Error(), "asks something else by now"), strings.Contains(err.Error(), "has changed meanwhile"), strings.Contains(err.Error(), "no plan to decide on"):
		return about, "answered", ""
	}
	return about, "failed", shorten(err.Error(), 300)
}

// onlyLook takes from the phone that it can answer, or gives it back.
func (r *remote) onlyLook(off bool) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.phone == nil {
		return errors.New("no phone is paired")
	}
	was := r.phone.Off
	r.phone.Off = off
	if err := r.keep(); err != nil {
		r.phone.Off = was
		return err
	}
	nudge(r.wake)
	go r.h.changed()
	return nil
}

// ---- what was done from the phone ----

type remoteLog struct {
	At    time.Time `json:"at"`
	Do    string    `json:"do"`
	About string    `json:"about,omitempty"`
	Why   string    `json:"why,omitempty"` // it was not done
}

func (r *remote) logFile() string { return filepath.Join(filepath.Dir(r.file), "remote.log") }

// keepLog writes down what was done. The caller holds the lock.
func (r *remote) keepLog(l remoteLog) {
	raw, err := encode(l)
	if err != nil {
		return
	}
	f, err := os.OpenFile(r.logFile(), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
	if err == nil {
		_, err = f.Write(append(raw, '\n'))
		err = errors.Join(err, f.Close())
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "tengen: what the phone has done was not written down:", err)
	}
	if r.log = append(r.log, l); len(r.log) > mostShown {
		r.log = slices.Clone(r.log[len(r.log)-mostShown:])
	}
}

// readLog returns the end of it, and shortens the file if it has become long.
func (r *remote) readLog() (out []remoteLog) {
	raw, err := os.ReadFile(r.logFile())
	if err != nil {
		return nil
	}
	if len(raw) > 1<<20 {
		raw = raw[len(raw)-1<<19:]
		raw = raw[bytes.IndexByte(raw, '\n')+1:]
		store.WriteFile(r.logFile(), raw)
	}
	for s := bufio.NewScanner(bytes.NewReader(raw)); s.Scan(); {
		var l remoteLog
		if json.Unmarshal(s.Bytes(), &l) == nil {
			out = append(out, l)
		}
	}
	return out[max(0, len(out)-mostShown):]
}
