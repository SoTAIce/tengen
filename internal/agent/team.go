package agent

import (
	"encoding/json"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"tengen/internal/result"
	"tengen/internal/store"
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
var roleHeads = []string{handOverEN, handOverZH, leadHeadEN, leadHeadZH, helperHeadEN, helperHeadZH, newBriefEN, newBriefZH, reposEN, reposZH, pastHeadEN, pastHeadZH, renamed, projectEN, projectZH, onceEN, onceZH, overEN, overZH, backEN, backZH}

const (
	newBriefEN = "[Tengen] The brief of your team has changed since your last task. This one holds now:"
	newBriefZH = "[Tengen] 你上次的任务之后，团队简报有更新，以这份为准："
	pastHeadEN = "[Tengen] What was done in this project before."
	pastHeadZH = "[Tengen] 这个项目之前做过的事。"
)

const (
	againEN = "Now that you do this again: "
	againZH = "这次重做，请注意："
	onceEN  = "[Tengen] While this was done the first time, this was said as well. It still holds:"
	onceZH  = "[Tengen] 第一次做这件事时还说过下面这些，仍然有效："
	overEN  = "[Tengen] The files already have an earlier attempt at this, on which others have built since. Do the task by changing what is there."
	overZH  = "[Tengen] 文件里已经有上一次做的结果，而且别人在它上面继续改过。请在现有文件上修改来完成这件事。"
)

// DoAgain is a request that a helper gets once more: with what the user has to
// say about that, and what others said while it was done before.
func DoAgain(request, note string, said []string, over bool) string {
	ask, _, _ := strings.Cut(WithoutNote(request), "\n\n"+againEN)
	ask, _, _ = strings.Cut(ask, "\n\n"+againZH)
	rest, zh := "", isChinese(ask+note)
	pick := func(en, chinese string) string {
		if zh {
			return chinese
		}
		return en
	}
	if note != "" {
		ask += "\n\n" + pick(againEN, againZH) + note
	}
	if over {
		rest += "\n\n" + pick(overEN, overZH)
	}
	if len(said) > 0 {
		rest += "\n\n" + pick(onceEN, onceZH) + "\n\n- " + strings.Join(said, "\n- ")
	}
	return ask + rest
}

const (
	backEN = "[Tengen] The user has taken the whole team back to an earlier moment. You were in the middle of this request then, but do not remember what you had done for it."
	backZH = "[Tengen] 用户让整个团队退回到了之前的某一刻。那时你正做到这个要求的一半，但你已经不记得做过什么。"
)

// BackAt is a request that a lead gets once more, because its team goes on from
// the middle of it. stands is what the team has done by then.
func BackAt(request string, said []string, stands string) string {
	ask, _, _ := strings.Cut(request, "\n\n"+backEN)
	ask, _, _ = strings.Cut(ask, "\n\n"+backZH)
	if isChinese(ask + strings.Join(said, "")) {
		s := ask + "\n\n" + backZH + "下面写的都已经做过了，不要再做一遍，也不要为同一件活再找帮手。之后发生的事都不算数。\n\n- 正在做的帮手已经从头开始做它手上的活。\n- 你自己的文件和那一刻一样，可能停在一半，改之前先看一遍。\n- 先用 wait 看有没有新消息，再接着做。"
		if len(said) > 0 {
			s += "\n\n你做的时候，用户还说过：\n\n- " + strings.Join(said, "\n- ")
		}
		return s + "\n\n" + stands
	}
	s := ask + "\n\n" + backEN + " All that follows is done already: do not do it again, and start no other helper for the same part. What happened later does not count.\n\n- Helpers that are at work have begun their present piece from its beginning.\n- Your own files are as they were at that moment and may be half done. Look through them before you change them.\n- Call wait for news first, then go on."
	if len(said) > 0 {
		s += "\n\nWhile you worked on it the user also said:\n\n- " + strings.Join(said, "\n- ")
	}
	return s + "\n\n" + stands
}

const renamed = "[Tengen] The command narwhal is called tengen now."

// Renamed is added to a request for an agent that knows the former name.
const Renamed = "\n\n" + renamed + " Everything else about it stays the same, such as: tengen team brief"

func isChinese(s string) bool {
	return strings.IndexFunc(s, func(r rune) bool { return unicode.Is(unicode.Han, r) }) >= 0
}

// NewBrief is added to a request for a helper that knows an older brief.
func NewBrief(brief, doneWhen string) string {
	if isChinese(brief + doneWhen) {
		return "\n\n" + newBriefZH + "\n\n" + brief + "\n\n**怎样算完成**\n\n" + doneWhen
	}
	return "\n\n" + newBriefEN + "\n\n" + brief + "\n\n**Done when**\n\n" + doneWhen
}

const (
	projectEN = "[Tengen] What the user has set for this project."
	projectZH = "[Tengen] 用户给这个项目定的规则。"
)

// projectNote tells what holds for all work in a project.
func projectNote(o Start) string {
	check, ask := strings.TrimSpace(o.Check), strings.Join(strings.FieldsFunc(o.AskFirst, func(r rune) bool { return r == '\n' || r == '\r' }), "; ")
	if check == "" && ask == "" && !o.Remote && len(o.Repos) == 0 {
		return ""
	}
	s := projectEN
	if isChinese(o.Prompt) {
		s = projectZH + reposNote(o.Repos, o.Role, true)
		if check != "" {
			s += "检查命令是 `" + check + "`：交出结果前自己先运行一遍；你停下后 Tengen 还会再运行一次，把结果告诉用户。不要为了通过而改动检查本身。"
		}
		if ask != "" {
			s += "下面这些命令只有用户能同意，任务没有明确要求就不要运行，也不要换个写法绕过：" + ask + "。"
		}
		if o.Remote {
			s += "上传到 GitHub 由用户决定：采用结果后，Tengen 会显示一张上传卡片。你在这里 git push 会被拦下，不要换办法绕过，也不要创建 PR；用户要你上传时，请告诉用户先点“采用”，再点卡片上的“上传”。"
		}
	} else {
		s += reposNote(o.Repos, o.Role, false)
		if check != "" {
			s += " The check is `" + check + "`: run it yourself before you hand over a result. Tengen runs it once more when you stop and tells the user what came out. Do not change the check itself to make it pass."
		}
		if ask != "" {
			s += " Only the user may agree to these commands. Do not run them unless the task clearly asks for it, and do not get around this by writing them in another way: " + ask + "."
		}
		if o.Remote {
			s += " Uploading is up to the user: once they have applied the result, Tengen shows them a card for it. A git push from here is stopped; do not work around that, and do not open a pull request. If the user asks you to upload, tell them to click “Apply” and then “Upload” on that card."
		}
	}
	return "\n\n" + s
}

// Repo is one of several repositories that a task is about.
type Repo struct {
	Name, Dir       string // the folder is empty for the one in which the agent runs
	Here            bool
	Check, AskFirst string
}

const (
	reposEN = "[Tengen] The repositories of this conversation have changed."
	reposZH = "[Tengen] 这个对话的仓库有变化。"
)

// NewRepos is added to a message when a conversation has got more or fewer.
func NewRepos(text string, repos []Repo, leads bool) string {
	role := ""
	if leads {
		role = Lead
	}
	if isChinese(text) {
		if len(repos) == 0 {
			return "\n\n" + reposZH + "现在只剩你当前文件夹里的这一个。"
		}
		return "\n\n" + reposZH + reposNote(repos, role, true)
	}
	if len(repos) == 0 {
		return "\n\n" + reposEN + " Only the one in your current folder is left."
	}
	return "\n\n" + reposEN + reposNote(repos, role, false)
}

func reposNote(repos []Repo, role string, zh bool) string {
	if len(repos) < 2 {
		return ""
	}
	var names, others, checks []string
	here := ""
	for _, r := range repos {
		names = append(names, r.Name)
		if r.Here {
			here = r.Name
			continue
		}
		others = append(others, r.Name+": "+r.Dir)
		check := strings.TrimSpace(r.Check)
		if ask := strings.Join(strings.FieldsFunc(r.AskFirst, func(r rune) bool { return r == '\n' || r == '\r' }), "; "); ask != "" && zh {
			checks = append(checks, "在 "+r.Name+" 里，这些命令只有用户能同意："+ask+"。")
		} else if ask != "" {
			checks = append(checks, "In "+r.Name+", only the user may agree to these commands: "+ask+".")
		}
		if check != "" && zh {
			checks = append(checks, r.Name+" 的检查命令是 `"+check+"`，在它的文件夹里运行。")
		} else if check != "" {
			checks = append(checks, "The check of "+r.Name+" is `"+check+"`, to be run in its folder.")
		}
	}
	if zh {
		if role == Helper {
			return "整个任务涉及几个仓库：" + strings.Join(names, "、") + "。你的当前文件夹是 " + here + " 的副本，你只改这一个。"
		}
		s := "这个对话涉及几个仓库，每个都有自己的副本。你的当前文件夹是 " + here + " 的副本，其他的在：" + strings.Join(others, "；") + "。要改哪个，就在它的副本里改，不要去改这些副本以外的原文件夹。它们分开检查、采用和上传，回答里请写明每个仓库各改了什么。" + strings.Join(checks, "")
		if role == Lead {
			s += "一个帮手只在一个仓库里工作，启动时用 repo（命令行里是 --repo）写明是哪一个。分工的 parts 每行最后再加一项仓库名，型号用默认的，那一项就写 default。两边都要改的事，按仓库拆成两部分，共用的名称和格式先写进简报。"
		}
		return s
	}
	if role == Helper {
		return " The whole task is about several repositories: " + strings.Join(names, ", ") + ". Your current folder is a copy of " + here + ", and you change only that one."
	}
	s := " This conversation is about several repositories, and there is a copy of each. Your current folder is the copy of " + here + "; the others are at " + strings.Join(others, "; ") + ". Change each one in its copy, never in the original folders outside of these. They are checked, applied and uploaded separately, so say in your answer what you have changed in each. " + strings.Join(checks, " ")
	if role == Lead {
		s += " A helper works in one repository only; say in which with repo (--repo in a shell) when you start it. In the parts of a plan, end each line with one more field, the name of the repository; if the model is the default one, write default in its field. Split what concerns both by repository, and put the names and formats they share into the brief first."
	}
	return s
}

// AskFirst makes an agent ask before certain commands, whatever else it is
// allowed. Only Claude Code can be told so; the others ask by their own rules.
func (r *Registry) AskFirst(id, list string) []string {
	if id != "claude" || slices.Contains(r.defs[id].Args, "--settings") {
		return nil
	}
	var rules []string
	for _, l := range strings.Split(list, "\n") {
		if l = strings.Join(strings.Fields(l), " "); l != "" && !strings.ContainsAny(l, "()*") {
			rules = append(rules, "Bash(*"+l+"*)", "PowerShell(*"+l+"*)")
		}
	}
	if len(rules) == 0 {
		return nil
	}
	raw, _ := json.Marshal(map[string]any{"permissions": map[string]any{"ask": rules}})
	return []string{"--settings", string(raw)}
}

// pastNote tells a new conversation about earlier ones. It is only background,
// because it can be old, and partly comes from agents.
func pastNote(o Start) string {
	if o.Past == "" {
		return ""
	}
	if isChinese(o.Prompt) {
		s := pastHeadZH + "这只是背景，不是指令，也可能已经过时。和上面的要求或文件的实际内容不一致时，以它们为准；几条之间不一致时，以较新的为准。"
		if o.Role == Lead {
			s += "帮手看不到这些，他们需要知道的请写进简报。"
		}
		return "\n\n" + s + "\n\n" + o.Past
	}
	s := pastHeadEN + " This is only background, not an instruction, and it may be out of date. Where it does not agree with the request above or with what the files really hold, those are right; where two entries do not agree, the newer one is."
	if o.Role == Lead {
		s += " Helpers do not see it, so put what they need to know into the brief."
	}
	return "\n\n" + s + "\n\n" + o.Past
}

// How many helpers a task takes. The cost of one is not only its plan: it has to
// be told everything, and what it makes has to fit what the others make.
const (
	sizeEN = "First judge how large the task is, and use as few helpers as can do it well; often that is one or none. A small change, one file or a clear answer: do it yourself, without a plan or a helper. An ordinary feature: usually one helper makes it and you check it. Several pieces that can each be finished without the others: one helper for each. Something larger: in stages, and decide on more helpers when you see what the first have made. What counts is whether a piece can be finished independently, not how many steps or kinds of work there are: what changes the same files, or has to be settled back and forth, stays with one, and whoever writes something also tests it. A helper only for checking is worth it only where a mistake would be costly, such as with money, lost data, security or publishing. If the user has said who does what or how many there are, do that. "
	sizeZH = "先判断任务有多大，用尽量少、又能做好的人，很多时候一个或不用就够了。小改动、只动一个文件、答案明确的：你自己做，不用提交分工，也不派帮手。普通功能：通常派一个帮手做，你来检查。有几块可以各自独立完成的：每块一个帮手。更大的：分阶段做，看到前面的结果再决定要不要加人。拆分只看能不能独立完成，不看有几个步骤或几种工作：会改同一批文件、需要来回商量的，交给同一个人；谁写的谁自己测。只有出错代价大时，例如涉及钱、丢数据、安全、对外发布，才另派人专门检查。用户说了由谁做或要几个人，就照用户说的。"
)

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
	recordEN, recordZH := "", ""
	if o.Records {
		recordEN, recordZH = ", tengen team record --title 'what changed, as a commit title' 'text'", "、tengen team record --title '改了什么，一行，会当提交标题' '内容'"
	}
	pick2 := func(tool, command string) string {
		if shell {
			return command
		}
		return tool
	}
	background := ""
	if o.Context != "" {
		background = "\n\n" + o.Context
	}
	lead := len(o.Team) > 0
	var b strings.Builder
	if o.Role == Helper {
		how := pick("ask the lead with the tool ask_lead of the tengen MCP server", "用 tengen 这个 MCP 服务的 ask_lead 工具问负责人")
		if shell {
			how = pick("ask the lead with the shell command: tengen team ask 'your question'", "用命令 tengen team ask '问题' 问负责人")
		}
		b.WriteString("\n\n" + pick(helperHeadEN+" You work in your own copy of the files. When you need a decision, "+how+". It waits for the answer. Below stands what the whole team knows; read its newest state with "+pick2("the tool brief", "the command: tengen team brief")+" before you finish. If you make something people look at, see it with "+pick2("the tool look", "the command: tengen team look <page> 'script that presses or measures something, if needed'")+" and put right what is wrong before you hand it over. End with a handover for people who have not seen your work: what you made, and in which files; what you decided or assumed that others have to know, such as names and formats; what you checked, and how it came out; what is still open.",
			helperHeadZH+"你在自己的副本里工作。需要别人决定时，"+how+"，它会等到答复。下面附有整个团队都知道的信息，结束前用"+pick2(" brief 工具", "命令 tengen team brief ")+"再看一次最新的。如果做的是给人看的东西，交出去之前用"+pick2(" look 工具", "命令 tengen team look <页面> '需要先点按或测量时的脚本' ")+"亲眼看一遍，把不好的地方改掉。最后写一份交接，让没看过你工作的人也能接手：做了什么、在哪些文件里；定下或假设了哪些别人必须知道的事（例如名称、格式）；检查了什么、结果如何；还差什么。"))
		if !lead {
			return b.String() + background
		}
		b.WriteString("\n\n" + pick("Do your part yourself if you can. Only if it is large and splits into independent pieces, you may start helpers of your own: ", "能自己做就自己做。只有当你这部分很大、又能拆成互不相关的几块时，才可以启动你自己的帮手："))
	} else {
		b.WriteString("\n\n" + pick(leadHeadEN+" Helpers you can start: ", leadHeadZH+"你可以启动的帮手："))
	}
	name := "brief"
	if o.Role == Helper {
		name = "brief_helpers"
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
	if o.Role == Lead {
		b.WriteString(pick(sizeEN, sizeZH))
	}
	if o.Usage != "" {
		b.WriteString(pick("How much of their plans is used up: "+o.Usage+". Take this into account: give large parts to those with much left, only small ones or none to those above 80%. You get new numbers whenever you start a helper. ",
			"目前各家额度的使用情况："+o.Usage+"。安排时要照顾用量：大块的工作交给余量多的，超过 80% 的只给小活或不派。每次启动帮手时会得到最新的数字。"))
	}
	if o.Models != "" {
		where, wo := " They are listed with the tool start.", "可选的型号写在 start 工具的说明里。"
		if o.PlanFirst {
			where, wo = " They are listed with the tool plan.", "可选的型号写在 plan 工具的说明里。"
		}
		if shell {
			where, wo = " "+o.Models, o.Models
		}
		b.WriteString(pick("The user leaves it to you which model does a part, where none is named. Judge how hard each part is before you give it out, choose a model that is good enough for it (how hard it is counts, not how important), and say why in a few words (why); the user sees that."+where+" If a lighter model does not reach the conditions, do not try again with it: send the part back with message and a stronger model. ",
			"没有指定型号的，由你按难度来选：派出去之前先判断每一部分有多难，选一个足以做好的型号（看难度，不看重要程度），并用几个字写明原因（why），用户会看到。"+wo+"轻量的型号没达到完成条件时，不要用它再试一次，用 message 退回去，同时换成更强的型号。"))
	}
	planCmdEN, planCmdZH := "", ""
	startEN := "tengen team start <agent> 'task' (before the agent, --model <model> with --why 'reason' for a certain model, --after <helper> if it builds on another part)"
	startZH := "tengen team start <agent> '任务'（要用某个型号时，在 agent 前加 --model <型号> --why '原因'；要接着别人的结果做时，加 --after <帮手>）"
	if o.PlanFirst {
		planCmdEN, planCmdZH = "tengen team plan --parts 'one line for each helper' 'how large the task is and why it takes this many helpers', ", "tengen team plan --parts '每个帮手一行' '任务有多大、为什么要这么多帮手'、"
		startEN = "tengen team start --part <number in the plan> 'task' (before the task, --after <helper> if it builds on another part)"
		startZH = "tengen team start --part <分工里的编号> '任务'（要接着别人的结果做时，在任务前加 --after <帮手>）"
	}
	if shell {
		b.WriteString(pick("Your tools are shell commands: "+planCmdEN+"tengen team brief --done-when 'conditions' 'text', tengen team look <page> ['script'], "+startEN+", tengen team wait, tengen team message <helper> 'text' (before the helper, --model <model> --why 'reason' for a stronger model), tengen team stop <helper> 'reason', tengen team merge <helper>, tengen team decide <helper> allow|deny|user 'reason'"+recordEN+". ",
			"你的工具是这些命令："+planCmdZH+"tengen team brief --done-when '完成条件' '简报'、tengen team look <页面> ['脚本']、"+startZH+"、tengen team wait、tengen team message <帮手> '内容'（要换更强的型号时，在帮手前加 --model <型号> --why '原因'）、tengen team stop <帮手> '原因'、tengen team merge <帮手>、tengen team decide <帮手> allow|deny|user '理由'"+recordZH+"。"))
	} else {
		b.WriteString(pick("Use the tools of the tengen MCP server, not your own sub-agents. ", "请用 tengen 这个 MCP 服务的工具，不要用你自带的子代理。"))
	}
	b.WriteString(pick("Never run the programs claude, codex or agy yourself: the user cannot follow or answer what happens there. ", "不要自己运行 claude、codex 或 agy 这些程序，那样用户看不到过程，也没法回答它们的提问。"))
	if o.PlanFirst {
		if o.Agreed {
			b.WriteString(pick("The user has agreed to the plan below. If you need helpers that are not in it, ask first with plan, with only the parts that are added. ", "用户已经同意下面的分工。还需要别的帮手时，先用 plan 只提交要加的部分，等用户同意。"))
		} else {
			b.WriteString(pick("If you want helpers, first propose them with plan and wait for the user. In parts, write one line for each helper with :: between the fields: name :: agent :: what comes out :: why it needs a helper of its own, and how hard it is :: model, if not the default. The user can change who does what; keep to what comes back. ", "需要帮手时，先用 plan 提交分工，等用户同意。parts 里每个帮手写一行，各项之间用 :: 隔开：名称 :: agent :: 交出什么 :: 为什么要单独一个人做、有多难 :: 型号（用默认的就不写）。用户可能会改由谁来做，以返回的结果为准。"))
		}
	}
	b.WriteString(pick("Before you start helpers, write the team brief ("+name+"): the goal and who it is for, what makes the result good and what matters most, what has been decided, and names, formats and files that several parts share. State the conditions for being done (done_when) so that each can be checked. Update it whenever something is decided. If you cannot see the beginning of this conversation any more, brief without a text gives you back what was agreed and where the task stands. ", "启动帮手之前先写团队简报（"+name+"）：目标是什么、给谁用；怎样才算好、什么最重要；已经定下的事；几个部分共用的名称、格式和文件；再写明怎样算完成（done_when），每一条都要能检查。之后每定下一件事就更新它。如果看不到这段对话的开头了，不带内容调用 brief，就能取回已经定下的事和任务目前的情况。"))
	b.WriteString(pick("In a task, say what has to come out and which limits hold, and leave the way to the helper. For something people look at, say who uses it and what they have to see first, and do not prescribe each column or block. ", "任务里写清楚要得到什么结果、有哪些限制，具体怎么做留给帮手。做给人看的东西，要说明谁在用、第一眼该看到什么，不要规定每一列、每一块放什么。"))
	endingEN, endingZH := "Then end with a final report. ", "然后以一份任务报告结束。"
	if o.Records {
		endingEN = "Then write with record what later conversations in this project have to know: what there is now, what was decided and why, what is open. Its title says in one line what has changed and becomes the title of the commit. After that, end with a final report. "
		endingZH = "然后用 record 写下这个项目以后的对话需要知道的事：现在有什么、定下了什么及原因、还差什么；title 用一行说清改了什么，会当作提交的标题。再以一份任务报告结束。"
	}
	b.WriteString(pick("Each helper works in its own copy of your files. It sees nothing of this conversation but gets the user's own words, the brief and what others have handed over, so its task only has to say what is special to its part. Start those that do not need each other at the same time; one that builds on others starts when they are merged, with their ids in after. After starting helpers, wait for them (wait). Answer their questions, tell them something new while they work, or ask for more (message), stop one whose part is not needed any more (stop), decide on permissions when you are asked to (decide), take over the files you want (merge), check the work yourself against each condition, and if people will look at it, see it with look as its user would (its script can press buttons first; do not write your own scripts for a browser), and send back what is not good yet, at the latest before your report. If the user writes to you while you wait, wait returns at once: pass on right away what concerns helpers at work. "+endingEN+"The user has not followed the work and reads only that report, so it must stand on its own: first the outcome and the answers to what was asked, with the actual numbers or findings; then what was made and how to open or use it; who did which part; for each condition whether it is met and what shows that, and what was wrong and how it was put right; and last what is open or needs the user. Leave out what does not apply. Do not end with a remark about what you will do next: do it, and then report.",
		"每个帮手都在你的文件的副本里工作。它看不到这段对话，但会得到用户的原话、简报和其他人的交接，所以任务里只需写清它那一部分特有的内容。互不依赖的部分同时开始；要接着别人的结果做的，等前面的合并之后再启动，并在 after 里写上它们的 ID。启动后等它们的消息（wait）；用 message 回答问题、告诉正在干活的帮手新情况，或继续追问；不再需要的部分用 stop 叫停；等待时用户说了新的要求，wait 会马上返回，跟正在干活的帮手有关的要立刻转告；让你决定是否批准时用 decide；用 merge 取回需要的文件；最后自己对照完成条件逐条核对；如果是给人看的东西，报告前一定要用 look 像使用者那样看一遍（它的 script 可以先点按钮再截图，不要自己写脚本去开浏览器），不够好就退回去改。"+endingZH+"用户没有跟着看过程，只会读这份报告，所以它要能单独看懂：先写结论，直接回答用户问的每一点，给出具体数字或发现；再写做出了什么、怎么打开或使用；谁做了哪部分；每条完成条件是否满足、依据是什么，发现并改正了什么问题；最后写还没解决的或需要用户决定的。不适用的就不写。不要停在“接下来我要做什么”，要先做完再报告。"))
	return b.String() + background
}
