package agent

import (
	"fmt"
	"regexp"
	"strings"
	"unicode"

	"narwhal/internal/result"
	"narwhal/internal/store"
)

// In a team one agent leads: it splits the task among helpers, each with its
// own copy of the files, and puts the result together.
const (
	Lead   = "lead"
	Helper = "helper"
)

// CheckMember fails when an agent cannot be part of a team.
func (r *Registry) CheckMember(m store.Member) error {
	if err := r.Check(m.Agent); err != nil {
		return err
	}
	if d := r.defs[m.Agent]; !d.canDelegate || !result.Supported(m.Agent) {
		return fmt.Errorf("%s cannot work in a team", m.Agent)
	}
	return r.CheckModel(m.Agent, m.Model)
}

var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@\[\]-]{0,99}$`)

// CheckModel accepts an empty name, which means the agent's default.
func (r *Registry) CheckModel(id, model string) error {
	if model == "" {
		return nil
	}
	if len(r.defs[id].ModelArgs) == 0 {
		return fmt.Errorf("%s cannot be told which model to use", id)
	}
	if !modelName.MatchString(model) {
		return fmt.Errorf("%q is not a model name", model)
	}
	return nil
}

// Agents and users know these agents by the names of their makers and models too.
var otherNames = map[string]string{"gemini": "antigravity", "google": "antigravity", "agy": "antigravity", "gemini cli": "antigravity", "antigravity cli": "antigravity",
	"gpt": "codex", "chatgpt": "codex", "openai": "codex", "codex cli": "codex", "claude code": "claude", "anthropic": "claude"}

// ByName returns the id that is meant by a name.
func (r *Registry) ByName(name string) string {
	if _, ok := r.defs[name]; ok {
		return name
	}
	if id := otherNames[strings.ToLower(strings.TrimSpace(name))]; id != "" {
		return id
	}
	return name
}

// Known adds to an id what it is better known for.
func Known(id string) string {
	switch id {
	case "antigravity":
		return id + " (Google Gemini)"
	case "codex":
		return id + " (OpenAI GPT)"
	}
	return id
}

// Every note begins with one of these, by which WithoutNote finds it.
var roleHeads = []string{handOverEN, handOverZH, leadHeadEN, leadHeadZH, helperHeadEN, helperHeadZH}

const (
	leadHeadEN   = "You lead a team for this task."
	leadHeadZH   = "你是这个任务的负责人，带领一个团队。"
	helperHeadEN = "You are a helper in a team."
	helperHeadZH = "你是团队里的帮手。"
)

func roleNote(o Start) string {
	zh := strings.IndexFunc(o.Prompt, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0
	pick := func(en, chinese string) string {
		if zh {
			return chinese
		}
		return en
	}
	shell := o.Agent == "antigravity" // see Connect
	lead := len(o.Team) > 0
	var b strings.Builder
	if o.Role == Helper {
		how := pick("ask the lead with the tool ask_lead of the narwhal MCP server", "用 narwhal 这个 MCP 服务的 ask_lead 工具问负责人")
		if shell {
			how = pick("ask the lead with the shell command: narwhal team ask 'your question'", "用命令 narwhal team ask '问题' 问负责人")
		}
		b.WriteString("\n\n" + pick(helperHeadEN+" You work in your own copy of the files. When you need a decision, "+how+". It waits for the answer. End with a final answer that says what you did and found.",
			helperHeadZH+"你在自己的副本里工作。需要别人决定时，"+how+"，它会等到答复。最后请说明你做了什么、发现了什么。"))
		if !lead {
			return b.String()
		}
		b.WriteString("\n\n" + pick("Do your part yourself if you can. Only if it is large and splits into independent pieces, you may start helpers of your own: ", "能自己做就自己做。只有当你这部分很大、又能拆成互不相关的几块时，才可以启动你自己的帮手："))
	} else {
		b.WriteString("\n\n" + pick(leadHeadEN+" Helpers you can start: ", leadHeadZH+"你可以启动的帮手："))
	}
	var team []string
	for _, m := range o.Team {
		s := Known(m.Agent)
		if m.Model != "" {
			s += " " + m.Model
		}
		team = append(team, s)
	}
	b.WriteString(strings.Join(team, ", ") + pick(". ", "。"))
	var parts []string
	for _, m := range o.Team {
		if m.As != "" {
			s := "@" + m.As + pick(" is ", " 是 ") + m.Agent
			if m.Model != "" {
				s += pick(" with model ", "，型号 ") + m.Model
			}
			parts = append(parts, s)
		}
	}
	if len(parts) > 0 {
		b.WriteString(pick("The user has said with @ who does which part: "+strings.Join(parts, ", ")+". Keep to that: give each of these parts to exactly that helper, with the model named here. Hand out only the rest as you see fit. ",
			"用户用 @ 写明了哪部分由谁做："+strings.Join(parts, "；")+"。请照办，把这些部分交给指定的帮手和型号，其余的再由你安排。"))
	}
	if o.Usage != "" {
		b.WriteString(pick("How much of their plans is used up: "+o.Usage+". Take this into account: give large parts to those with much left, only small ones or none to those above 80%, and start no more helpers than the task needs. You get new numbers whenever you start a helper. ",
			"目前各家额度的使用情况："+o.Usage+"。安排时要照顾用量：大块的工作交给余量多的，超过 80% 的只给小活或不派，也不要启动多余的帮手。每次启动帮手时会得到最新的数字。"))
	}
	if shell {
		b.WriteString(pick("Your tools are shell commands: narwhal team plan 'text', narwhal team start <agent> 'task' (with --model <model> before the agent if a certain model is asked for), narwhal team wait, narwhal team message <helper> 'text', narwhal team merge <helper>, narwhal team decide <helper> allow|deny|user 'reason'. ",
			"你的工具是这些命令：narwhal team plan '分工'、narwhal team start <agent> '任务'（要求用某个型号时，在 agent 前加 --model <型号>）、narwhal team wait、narwhal team message <帮手> '内容'、narwhal team merge <帮手>、narwhal team decide <帮手> allow|deny|user '理由'。"))
	} else {
		b.WriteString(pick("Use the tools of the narwhal MCP server, not your own sub-agents. ", "请用 narwhal 这个 MCP 服务的工具，不要用你自带的子代理。"))
	}
	b.WriteString(pick("Never run the programs claude, codex or agy yourself: the user cannot follow or answer what happens there. ", "不要自己运行 claude、codex 或 agy 这些程序，那样用户看不到过程，也没法回答它们的提问。"))
	if o.PlanFirst {
		b.WriteString(pick("First submit a short plan of who does what (plan) and wait until the user approves it. ", "先提交一份简短的分工（plan），等用户同意后再开始。"))
	}
	b.WriteString(pick("Each helper works in its own copy of your files and sees nothing of this conversation, so describe its task completely. After starting helpers, wait for them (wait). Answer their questions or ask for more (message), decide on permissions when you are asked to (decide), take over the files you want (merge), check the work yourself, and end with a final report. The user has not followed the work and reads only that report, so it must stand on its own: first the outcome and the answers to what was asked, with the actual numbers or findings; then what was made and how to open or use it; who did which part; what you checked, and what was wrong and how it was put right; and last what is open or needs the user. Leave out what does not apply. Do not end with a remark about what you will do next: do it, and then report.",
		"每个帮手都在你的文件的副本里工作，看不到这段对话，所以要把任务写完整。启动后等它们的消息（wait）；用 message 回答问题或继续追问；让你决定是否批准时用 decide；用 merge 取回需要的文件；最后亲自核对，并以一份任务报告结束。用户没有跟着看过程，只会读这份报告，所以它要能单独看懂：先写结论，直接回答用户问的每一点，给出具体数字或发现；再写做出了什么、怎么打开或使用；谁做了哪部分；你核对了什么、发现并改正了什么问题；最后写还没解决的或需要用户决定的。不适用的就不写。不要停在“接下来我要做什么”，要先做完再报告。"))
	return b.String()
}
