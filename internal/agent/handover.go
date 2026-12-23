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

// HandOver adds the conversation so far to a request, the oldest parts left out
// if it is long.
func HandOver(request string, before []string) string {
	head := handOverEN
	if strings.IndexFunc(request, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0 {
		head = handOverZH
	}
	size, from := 0, len(before)
	for from > 0 && size+len([]rune(before[from-1])) <= maxHandOver {
		from--
		size += len([]rune(before[from]))
	}
	kept := before[from:]
	if len(kept) == 0 && len(before) > 0 { // one very long answer: its end says the most
		last := []rune(before[len(before)-1])
		kept = []string{"…" + string(last[len(last)-maxHandOver:])}
	} else if from > 0 {
		kept = append([]string{"…"}, kept...)
	}
	return request + "\n\n" + head + "\n\n" + strings.Join(kept, "\n\n")
}
