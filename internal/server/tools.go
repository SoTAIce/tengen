package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"

	"tengen/internal/agent"
	"tengen/internal/store"
)

// Tool is something an agent in a terminal can ask Tengen to do, in the form
// MCP uses.
type Tool struct {
	Name        string          `json:"name"`
	Description string          `json:"description"`
	InputSchema json.RawMessage `json:"inputSchema"`
}

// ToolArgs holds the arguments of all tools; each uses some of them.
type ToolArgs struct {
	Agent    string `json:"agent,omitempty"`
	Task     string `json:"task,omitempty"`
	Name     string `json:"name,omitempty"`
	Model    string `json:"model,omitempty"`
	Helper   string `json:"helper,omitempty"`
	Message  string `json:"message,omitempty"`
	Plan     string `json:"plan,omitempty"`
	Parts    string `json:"parts,omitempty"`
	Question string `json:"question,omitempty"`
	Decision string `json:"decision,omitempty"`
	Reason   string `json:"reason,omitempty"`
	Brief    string `json:"brief,omitempty"`
	Page     string `json:"page,omitempty"`
	DoneWhen string `json:"done_when,omitempty"`
	Script   string `json:"script,omitempty"`
	After    string `json:"after,omitempty"`
	Part     string `json:"part,omitempty"`
	Repo     string `json:"repo,omitempty"`
	Record   string `json:"record,omitempty"`
	Title    string `json:"title,omitempty"`
	Why      string `json:"why,omitempty"`
}

type param struct {
	name, about string
	optional    bool
	oneOf       []string
}

func tool(name, about string, params ...param) Tool {
	props, required := map[string]any{}, []string{}
	for _, p := range params {
		v := map[string]any{"type": "string", "description": p.about}
		if p.oneOf != nil {
			v["enum"] = p.oneOf
		}
		props[p.name] = v
		if !p.optional {
			required = append(required, p.name)
		}
	}
	raw, _ := json.Marshal(map[string]any{"type": "object", "properties": props, "required": required})
	return Tool{name, about, raw}
}

var helperParam = param{name: "helper", about: "The id of the helper"}

// Tools lists what the agent in t may use. It depends on its part in the task.
func (h *Hub) Tools(t store.Terminal) []Tool {
	role := h.role(t)
	ask := tool("ask_lead", "Ask the agent that leads this task for a decision or missing information. Returns its answer.", param{name: "question", about: "The question, with what the lead needs to know to answer it"})
	view := tool("look", "See a page as people see it: pictures at the width of a desktop and of a phone, and errors of its scripts. Use it before you hand over or report anything that people look at, instead of writing your own scripts for a browser: the user would have to approve each of those. The page reaches this computer and the usual libraries, but not the rest of the internet.",
		param{name: "page", about: "A file in your folder such as index.html, or an address such as http://localhost:3000"},
		param{name: "script", about: "JavaScript that runs in the page before each picture, to press something or to measure it, such as: document.querySelector('#edit').click(); return document.body.innerText.length. You get what it returns", optional: true})
	other := param{name: "helper", about: "To read only: the id of a helper, for all of what it has handed over instead", optional: true}
	part := param{name: "part", about: "To read only: which part of a long text, if you were told that there are several", optional: true}
	read := tool("brief", "Read the newest state of what the whole team knows: the user's own words, the brief of the lead, who does what, and what others have handed over.", other, part)
	switch {
	case role == agent.Helper && !isLead(t):
		return []Tool{ask, read, view}
	case isLead(t):
		var ids []string
		models := ""
		seen := map[string]bool{}
		for _, m := range t.Team {
			switch {
			case !seen[m.Agent]:
				ids = append(ids, m.Agent)
				if m.Model != "" {
					models += " Without it, " + m.Agent + " uses " + m.Model + "."
				}
			case m.Model != "":
				models += " " + m.Agent + " can also use " + m.Model + "."
			}
			seen[m.Agent] = true
		}
		pick := param{name: "model", about: "Another model of that agent, only if the user or the task asks for one." + models, optional: true}
		why := param{name: "why", about: "In a few words in the language of the user: how hard this part is, or why this model. The user sees it. Needed with model", optional: true}
		better := []param{helperParam, {name: "message", about: "What to tell it"}}
		if open := h.modelChoices(t); open != "" {
			pick.about = "Which model does it, by how hard the part is. " + open + models
			better = append(better, param{name: "model", about: "A stronger model of the same agent, or default. For one that has finished and did not reach the conditions with a lighter model: do not try that a second time", optional: true}, why)
		}
		names := h.repoNames(t.WorkspaceID)
		in := param{name: "repo", about: "In which repository it works. A helper works in one only", oneOf: names}
		form := partsForm
		if names != nil {
			form += partsRepo + strings.Join(names, ", ")
		}
		out := []Tool{}
		if role == agent.Helper {
			out = append(out, ask, read)
		}
		if t.PlanFirst {
			open := h.modelChoices(t)
			if open != "" {
				open = " The model is by how hard the part is. " + open
			}
			out = append(out, tool("plan", "Propose to the user which helpers you want to start. The user can give a part to somebody else, put parts together or take them out; returns what holds then. Needed before the first helper starts, and again with only the added parts if you want more helpers later. Not needed if you do the task yourself: then just do it.",
				param{name: "plan", about: "One or two sentences in the language of the user: how large the task is, and why it takes this many helpers"},
				param{name: "parts", about: "Who does what, in the language of the user, " + form + ". Keep each field to one short sentence; the user reads it on a small card. What you do yourself does not belong here." + open + models}))
		}
		write, about, reading := "brief", "", []param{other, part}
		if role == agent.Helper { // brief is there to read
			write, reading = "brief_helpers", nil
		} else {
			about = " Without a text it gives you back where the task stands: the user's own words, the approved plan, your brief and conditions, who does what, what was handed over and what is not merged yet. Read that when you go on after a break or cannot see the beginning of the conversation any more."
		}
		if h.recorded(t) {
			out = append(out, tool("record", "Write the entry about this task in the record of the project. New conversations in this project get the latest entries and know nothing else of what was done here, and the user reads them too. Write it when the work is done, before your report; a later one for the same task replaces it. Which files were changed and the report itself are added for you.",
				param{name: "title", about: "What this task changed, as the title of a commit that anybody may read: one line in the language of the user, at most 50 characters, such as: Add a 30-day trend of the quotas. Say what is different now, not what was asked or who did it"},
				param{name: "record", about: "In short Markdown without headings, in the language of the user, at most 1200 characters: what there is now, and how to open and check it; what was decided and has to stay so, with the reason; what is open or comes next. Only what the task has really shown, nothing about who did what"}))
		}
		task := param{name: "task", about: "The complete task, with all context, file names and what to report back"}
		after := param{name: "after", about: "Ids of finished helpers on whose work this part builds, separated by commas. It gets all they have handed over. Their files have to be merged before", optional: true}
		begin := []param{{name: "agent", about: "Which agent: " + known(ids), oneOf: ids}, task, {name: "name", about: "A few words that tell the user what this helper does", optional: true}, after, pick, why}
		if names != nil {
			begin = append(begin, in)
		}
		if t.PlanFirst && (t.PlanState != "approved" || len(t.Parts) > 0) {
			begin = []param{{name: "part", about: "The number of the part in the plan that the user has approved. It says which agent and model do it"}, task, after,
				{name: "agent", about: "Only if the plan of the one that was agreed on is used up: who does it instead", optional: true, oneOf: ids}}
		}
		return append(out, view,
			tool(write, "Tell your whole team what everybody has to know. Write it before you start helpers, and again whenever something is decided: it replaces the earlier one. Helpers get it together with the user's own words, the user's answers and what other helpers have handed over, so do not repeat those."+about,
				append([]param{{name: "brief", about: "In short Markdown: the goal and who it is for; what makes the result good, and what matters most; what has been decided and why; names, formats and files that several parts share; what not to do", optional: reading != nil},
					{name: "done_when", about: "The conditions for being done, one per line, each of which can be checked: the state that has to be reached, and how that is shown (a command and its result, a number, something seen on the page). Needed with the first brief for each request of the user", optional: true}}, reading...)...),
			tool("start", "Start a helper on a part of the task and return at once with its id. It works in its own copy of your files as they are now, and sees nothing of this conversation. Always use this instead of running claude, codex or agy in a shell, where the user cannot follow them.",
				begin...),
			tool("wait", "Wait until a helper has finished, failed or asks a question, and return that news. Can take many minutes."),
			tool("message", "Answer the question of a helper, tell one at work something new, or give one that has finished more to do. It remembers what it did. One at work reads it between two steps and goes on; use that when something was decided or it is on a wrong way.", better...),
			tool("stop", "Stop a helper that is at work, because its part is not needed any more or has to be done differently. Its files stay as they are: you can merge them, or let it go on with message.", helperParam,
				param{name: "reason", about: "Why, in a few words in the language of the user, who sees it"}),
			tool("merge", "Take over the files a finished helper has changed into your folder.", helperParam),
			tool("decide", "Answer when a helper asks for permission to do something. Applies to this one time only.", helperParam,
				param{name: "decision", about: "allow, deny, or user to leave it to the user", oneOf: []string{"allow", "deny", "user"}},
				param{name: "reason", about: "Why, in a few words. The helper reads it when you deny, the user when you leave it to them", optional: true}))
	}
	list := h.Delegates(t)
	if len(list) == 0 {
		return []Tool{}
	}
	var ids, names []string
	for _, a := range list {
		ids, names = append(ids, a.ID), append(names, a.Name)
	}
	return []Tool{tool("delegate", "Hand a self-contained part of your work to a coding agent of another model ("+strings.Join(names, ", ")+") and get its final answer. "+
		"It works in the same folder as you, can read and edit the files there, and sees nothing of this conversation. "+
		"The call returns when it is done, which can take many minutes. Calls can run in parallel if the agents do not edit the same files.",
		param{name: "agent", about: "Which agent should do it: " + known(ids), oneOf: ids},
		param{name: "task", about: "The complete task, with all context, file paths and what to report back"},
		param{name: "model", about: "Which model of that agent, only if the user names one", optional: true})}
}

// CallTool runs a tool for the agent in terminal id. Ending ctx gives up.
func (h *Hub) CallTool(ctx context.Context, id, name string, a ToolArgs) (Reply, error) {
	if name == "look" {
		t, err := h.terminal(id)
		if err != nil {
			return Reply{}, err
		}
		if !slices.ContainsFunc(h.Tools(t), func(x Tool) bool { return x.Name == name }) {
			return Reply{}, errors.New("the tool \"look\" is not available here")
		}
		return h.lookAt(ctx, t, strings.TrimSpace(a.Page), strings.TrimSpace(a.Script))
	}
	text, err := h.callTool(ctx, id, name, a)
	return Reply{Text: text}, err
}

func (h *Hub) callTool(ctx context.Context, id, name string, a ToolArgs) (string, error) {
	t, err := h.terminal(id)
	if err != nil {
		return "", err
	}
	if h.goesBack(t) {
		return "", errRewinding
	}
	allowed := false
	for _, x := range h.Tools(t) {
		allowed = allowed || x.Name == name
	}
	if !allowed {
		if name == "plan" && isLead(t) {
			return "", errors.New("the user wants no plan, start right away")
		}
		return "", fmt.Errorf("the tool %q is not available here", name)
	}
	for _, s := range []*string{&a.Agent, &a.Task, &a.Name, &a.Model, &a.Helper, &a.Message, &a.Plan, &a.Parts, &a.Question, &a.Decision, &a.Reason, &a.Brief, &a.DoneWhen, &a.After, &a.Part, &a.Repo, &a.Record, &a.Why} {
		*s = strings.TrimSpace(*s)
	}
	a.Agent, a.Model = h.agents.Named(a.Agent, a.Model)
	switch name {
	case "plan":
		return h.proposePlan(ctx, t, a.Plan, a.Parts)
	case "brief", "brief_helpers":
		if name == "brief" && (h.role(t) == agent.Helper || a.Brief == "" && a.DoneWhen == "") {
			return h.readBrief(t, a.Helper, a.Part)
		}
		if a.Brief == "" {
			return "", errors.New("the brief is empty")
		}
		return h.setBrief(t, a.Brief, a.DoneWhen)
	case "record":
		return h.setRecord(t, a.Title, a.Record)
	case "start":
		return h.startHelper(t, a)
	case "wait":
		return h.wait(ctx, t)
	case "message":
		return h.messageHelper(ctx, t, a)
	case "stop":
		return h.stopHelper(ctx, t, a.Helper, a.Reason)
	case "merge":
		return h.mergeHelper(t, a.Helper)
	case "decide":
		return h.decide(t, a.Helper, a.Decision, a.Reason)
	case "ask_lead":
		return h.askLead(ctx, t, a.Question)
	}
	return h.Delegate(ctx, id, a.Agent, a.Model, a.Task)
}

func known(ids []string) string {
	var out []string
	for _, id := range ids {
		out = append(out, agent.Known(id))
	}
	return strings.Join(out, ", ")
}
