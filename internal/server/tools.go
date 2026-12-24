package server

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	"narwhal/internal/agent"
	"narwhal/internal/store"
)

// Tool is something an agent in a terminal can ask Narwhal to do, in the form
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
	Question string `json:"question,omitempty"`
	Decision string `json:"decision,omitempty"`
	Reason   string `json:"reason,omitempty"`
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
	switch {
	case role == agent.Helper && !isLead(t):
		return []Tool{ask}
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
		out := []Tool{}
		if role == agent.Helper {
			out = append(out, ask)
		}
		if t.PlanFirst {
			out = append(out, tool("plan", "Submit the plan to the user: who does what, in short Markdown. Returns when the user has approved it or asks for changes. Needed before the first helper starts.",
				param{name: "plan", about: "The plan in Markdown, in the language of the user"}))
		}
		return append(out,
			tool("start", "Start a helper on a part of the task and return at once with its id. It works in its own copy of your files as they are now, and sees nothing of this conversation. Always use this instead of running claude, codex or agy in a shell, where the user cannot follow them.",
				param{name: "agent", about: "Which agent: " + known(ids), oneOf: ids},
				param{name: "task", about: "The complete task, with all context, file names and what to report back"},
				param{name: "name", about: "A few words that tell the user what this helper does", optional: true},
				param{name: "model", about: "Another model of that agent, only if the user or the task asks for one." + models, optional: true}),
			tool("wait", "Wait until a helper has finished, failed or asks a question, and return that news. Can take many minutes."),
			tool("message", "Answer the question of a helper, or give one that has finished more to do. It remembers what it did.", helperParam, param{name: "message", about: "What to tell it"}),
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
func (h *Hub) CallTool(ctx context.Context, id, name string, a ToolArgs) (string, error) {
	t, err := h.terminal(id)
	if err != nil {
		return "", err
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
	for _, s := range []*string{&a.Agent, &a.Task, &a.Name, &a.Model, &a.Helper, &a.Message, &a.Plan, &a.Question, &a.Decision, &a.Reason} {
		*s = strings.TrimSpace(*s)
	}
	a.Agent, a.Model = h.agents.Named(a.Agent, a.Model)
	switch name {
	case "plan":
		return h.proposePlan(ctx, t, a.Plan)
	case "start":
		return h.startHelper(t, a)
	case "wait":
		return h.wait(ctx, t)
	case "message":
		return h.messageHelper(t, a.Helper, a.Message)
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
