package server

import (
	"regexp"
	"strings"

	"tengen/internal/store"
)

// A commit is called after what it changes, as others read it on GitHub. The
// lead of a team says that in a line. Without one it is picked from what the
// user has asked for since the last commit: often a request begins with how
// things are, and that would be the title otherwise.

const maxTitle = 60

// titled is the title for the commit with this result.
func (r outcome) titled(w store.Workspace) string {
	if w.Named && w.AcceptedAt == nil {
		return w.Name
	}
	if r.title != "" {
		return r.title
	}
	for _, ask := range r.asked {
		if s := goalIn(ask); s != "" {
			return s
		}
	}
	return w.Name
}

func oneLine(s string) string {
	s = strings.Join(strings.Fields(s), " ")
	return shorten(strings.TrimRight(strings.Trim(s, "\"“”`*# "), "。.，,；;：: "), maxTitle)
}

var (
	sentenceEnd = regexp.MustCompile(`[。！？；!?;\n]+|\.(?:\s|$)`)
	clauseEnd   = regexp.MustCompile(`[，,]\s*`)
	// changes finds words for something that is to be done.
	changes = regexp.MustCompile(`(?i)增加|新增|添加|加上|加个|加一|改|修复|修正|修一|删|去掉|移除|做一|做个|写一|写个|写成|实现|支持|优化|更新|升级|重构|换成|替换|整理|生成|创建|新建|设计|调整|翻译|合并|拆分|补上|^[给把为在].*[加做写换]|\b(?:add|fix|change|make|write|create|implement|remove|delete|update|support|improve|refactor|rename|replace|show|build|translate|redesign)\b`)
	// asides are about how things are, or about how to work.
	asides = regexp.MustCompile(`(?i)已经|已安装|刚才|之前|不要|不用|别|如果|因为|先不|只读|^(?:现在|目前|当前)|\b(?:already|don't|do not|if|because|without)\b`)
	// unsaid is what nobody wants to see in the title of a commit.
	unsaid   = regexp.MustCompile(`(?i)://|口令|密码|密钥|令牌|password|token|secret|api.?key`)
	polite   = regexp.MustCompile(`(?i)^(?:另外|然后|还有|其次|首先|请你?|麻烦你?|帮我|帮忙|我希望你?|我想要?|希望你?|需要你?|能不能|能否|可以|please|can you|could you|i want(?: you)? to|i(?:'d| would) like(?: you)? to|let's|now)[，,\s]*`)
	bulleted = regexp.MustCompile(`^(?:[-*•>#]+\s+|\d{1,2}[.、)）]\s*|(?:@\S+\s+)+)`)
)

// goalIn is the part of a request that says what to do, or nothing if none
// clearly does.
func goalIn(ask string) string {
	if strings.HasPrefix(ask, "/") { // an order for the command line
		return ""
	}
	for _, s := range sentenceEnd.Split(ask, -1) {
		parts := clauseEnd.Split(s, -1)
		if len([]rune(s)) <= maxTitle/2 {
			parts = append([]string{s}, parts...)
		}
		for _, p := range parts {
			if p = asTitle(p); p != "" {
				return p
			}
		}
	}
	return ""
}

func asTitle(s string) string {
	if s = strings.TrimSpace(s); asides.MatchString(s) || unsaid.MatchString(s) {
		return ""
	}
	for {
		short := strings.TrimSpace(polite.ReplaceAllString(bulleted.ReplaceAllString(s, ""), ""))
		if short == s {
			break
		}
		s = short
	}
	if !changes.MatchString(s) || len([]rune(s)) < 4 {
		return ""
	}
	return oneLine(s)
}
