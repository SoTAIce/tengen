package agent

import (
	"strings"
	"unicode"
)

// What another agent is told when it takes over a conversation. WithoutNote
// removes it again, so the user sees only the request.
const (
	handOverEN = "You take over from another agent. The files in this folder are as it left them. This is what was said so far; answer only the request above:"
	handOverZH = "你从另一个 agent 手里接着做，这个文件夹里的文件就是它留下的样子。下面是之前的对话，请只回答上面这个新要求："
)

// The command line of a program is limited to 32767 characters on Windows.
const maxHandOver = 14000

// maxFirst is how much of that is kept for how it began, which says what it is
// all about.
const maxFirst = 4000

// HandOver adds the conversation so far to a request. If it is long,
// parts from the middle are left out.
func HandOver(request string, before []string) string {
	head := handOverEN
	if strings.IndexFunc(request, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0 {
		head = handOverZH
	}
	size := func(s string) int { return len([]rune(s)) }
	if len(before) > 0 {
		last := len(before) - 1
		room := maxHandOver
		var kept []string
		if last > 0 {
			first := []rune(before[0])
			if len(first) > maxFirst {
				first = append(first[:maxFirst:maxFirst], '…')
			}
			kept = []string{string(first)}
			room -= len(first)
		}
		from := len(before)
		for from > 1 && size(before[from-1]) <= room {
			from--
			room -= size(before[from])
		}
		switch {
		case last == 0 && size(before[0]) <= room:
			kept = before
		case from > last: // one very long answer: its end says the most
			r := []rune(before[last])
			kept = append(kept, "…"+string(r[len(r)-min(room, len(r)):]))
		case from > 1:
			kept = append(append(kept, "…"), before[from:]...)
		default:
			kept = append(kept, before[1:]...)
		}
		before = kept
	}
	return request + "\n\n" + head + "\n\n" + strings.Join(before, "\n\n")
}
