package status

import (
	"sort"
	"strconv"
	"strings"
)

// Events are the callbacks a Scanner makes, in stream order. Nil ones are skipped.
type Events struct {
	Report      func(Report)
	Query       func()
	Title       func(string)
	PromptStart func()
	Reset       func()
	Bell        func()
}

type scanState int

const (
	ground scanState = iota
	escape
	csi
	osc
	oscEsc
	str // DCS, SOS, PM, APC: skipped until ST
	strEsc
)

// Scanner is an incremental escape-sequence reader. Sequences may be split
// across Write calls at any byte.
type Scanner struct {
	Events Events

	state scanState
	buf   []byte
	over  bool // the OSC body outgrew the cap and will be dropped
	modes map[int]bool
}

func (s *Scanner) Write(p []byte) {
	for _, c := range p {
		s.step(c)
	}
}

func (s *Scanner) step(c byte) {
	switch s.state {
	case ground:
		switch c {
		case 0x1b:
			s.state = escape
		case 0x07:
			call(s.Events.Bell)
		}
	case escape:
		s.afterEsc(c)
	case csi:
		switch {
		case c == 0x1b:
			s.state = escape
		case c >= 0x40 && c <= 0x7e:
			s.state = ground
			s.finishCSI(c)
		case len(s.buf) < 128:
			s.buf = append(s.buf, c)
		}
	case osc:
		switch c {
		case 0x07:
			s.state = ground
			s.finishOSC()
		case 0x1b:
			s.state = oscEsc
		case 0x18, 0x1a: // CAN and SUB abort the sequence
			s.state = ground
		default:
			if len(s.buf) >= maxBody+8 {
				s.over = true
			} else {
				s.buf = append(s.buf, c)
			}
		}
	case oscEsc:
		s.state = ground
		s.finishOSC()
		if c != '\\' {
			s.afterEsc(c)
		}
	case str:
		switch c {
		case 0x1b:
			s.state = strEsc
		case 0x18, 0x1a:
			s.state = ground
		}
	case strEsc:
		switch c {
		case '\\':
			s.state = ground
		case 0x1b:
		default:
			s.state = str
		}
	}
}

func (s *Scanner) afterEsc(c byte) {
	s.buf, s.over = s.buf[:0], false
	switch c {
	case '[':
		s.state = csi
	case ']':
		s.state = osc
	case 'P', 'X', '^', '_':
		s.state = str
	case 0x1b:
		s.state = escape
	case 'c':
		s.state = ground
		s.modes = nil
		call(s.Events.Reset)
	default:
		s.state = ground
	}
}

func (s *Scanner) finishCSI(final byte) {
	if (final != 'h' && final != 'l') || len(s.buf) == 0 || s.buf[0] != '?' {
		return
	}
	for _, p := range strings.Split(string(s.buf[1:]), ";") {
		if n, err := strconv.Atoi(p); err == nil && len(s.modes) < 256 {
			if s.modes == nil {
				s.modes = map[int]bool{}
			}
			s.modes[n] = final == 'h'
		}
	}
}

func (s *Scanner) finishOSC() {
	if s.over {
		return
	}
	code, body, _ := strings.Cut(string(s.buf), ";")
	switch code {
	case "0", "2":
		if s.Events.Title != nil {
			s.Events.Title(strings.ToValidUTF8(body, ""))
		}
	case "133":
		if body == "A" || strings.HasPrefix(body, "A;") {
			call(s.Events.PromptStart)
		}
	case "7501":
		r, query, ok := ParseBody(body)
		switch {
		case !ok:
		case query:
			call(s.Events.Query)
		case s.Events.Report != nil:
			s.Events.Report(r)
		}
	}
}

// Mode reports whether a DEC private mode was last switched on.
func (s *Scanner) Mode(n int) bool { return s.modes[n] }

// ModePrefix rebuilds the private modes a program has set, for replaying a
// stream whose beginning was discarded.
func (s *Scanner) ModePrefix() []byte {
	var nums []int
	for n := range s.modes {
		nums = append(nums, n)
	}
	sort.Ints(nums)
	var b strings.Builder
	for _, n := range nums {
		final := "l"
		if s.modes[n] {
			final = "h"
		}
		b.WriteString("\x1b[?" + strconv.Itoa(n) + final)
	}
	return []byte(b.String())
}

func call(f func()) {
	if f != nil {
		f()
	}
}
