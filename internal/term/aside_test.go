package term

import (
	"strings"
	"testing"
)

func TestFindAside(t *testing.T) {
	rule := strings.Repeat("▔", 60)
	claude := func(foot string, body ...string) []string {
		return append(append([]string{"● working", "", rule, "  /btw an earlier one", "  /btw what is it, and", "why?", ""}, body...), "", "  "+foot, "", "")
	}
	for name, c := range map[string]struct {
		lines []string
		want  aside
	}{
		"nothing":  {[]string{"❯ /btw what", "  esc to interrupt"}, aside{}},
		"thinking": {claude("esc to close", "    * Answering…"), aside{open: true, text: "* Answering…"}},
		"answer": {claude("c to copy · f to fork · esc to close",
			"    这是一句很长的话，长到这个只有六十格宽的屏幕上放不下，所以",
			"    会折到下一行。", "", "    - one", "    - two", "      | a | b |"),
			aside{open: true, done: true, text: "这是一句很长的话，长到这个只有六十格宽的屏幕上放不下，所以会折到下一行。\n\n- one\n- two\n  | a | b |"}},
		"words": {claude("c to copy · esc to close",
			"    This sentence is so long that it does not fit into one", "    line."),
			aside{open: true, done: true, text: "This sentence is so long that it does not fit into one line."}},
		"cut": {claude("↑/↓ to scroll · c to copy · esc to close",
			"    first"+strings.Repeat(" ", 49)+"↓"), aside{open: true, done: true, cut: true, text: "first"}},
		"covered": {append(claude("c to copy · esc to close", "    old"), "Do you want to proceed?"), aside{}},
		"agy": {[]string{"> work", "", " ┃ /btw what", " ┃", " ┃   第 0",
			" ┃   行说明文字长长长长长长长长长长长长长长长长长长长长", " ┃   结束。", " ┃", " ┃   • one", " ┃ Tab to expand · Enter/Esc to dismiss", "────", ">"},
			aside{open: true, done: true, cut: true, text: "第 0 行说明文字长长长长长长长长长长长长长长长长长长长长结束。\n\n• one"}},
		"agy at work": {[]string{" ┃ /btw what", " ┃ ⣻  Working... (Enter/Esc to cancel)", ">"}, aside{open: true}},
		"agy higher":  {[]string{" ┃   text", " ┃ Tab to collapse · Enter/Esc to dismiss", ">"}, aside{open: true}},
		"agy quote":   {[]string{"> x", " ┃ a quote", ">"}, aside{}},
	} {
		if got := findAside(c.lines, 60); got != c.want {
			t.Errorf("%s: got %+v, want %+v", name, got, c.want)
		}
	}
}
