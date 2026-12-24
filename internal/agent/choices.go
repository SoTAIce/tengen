package agent

import (
	"regexp"
	"slices"
	"strconv"
	"strings"
)

// Choices lists the models of an agent among which a lead may choose by how
// hard a part is, the default first. Only what the CLI says about its models
// counts, not what their names sound like, and nothing that is known to cost
// more than the default. It is empty if there is nothing to choose.
func (r *Registry) Choices(id string) []Model {
	usual, _, _ := strings.Cut(r.Default(id), "[") // "claude-opus-5-6[1m]" is the same with more room
	all := r.Models(id)
	at := slices.IndexFunc(all, func(m Model) bool { return m.ID == usual })
	if usual == "" || at < 0 {
		return nil // so it cannot be said what is less
	}
	def := all[at]
	out := []Model{def}
	if id == "antigravity" { // says only how much each thinks
		name, level := thinking(def)
		for _, m := range all {
			if n, l := thinking(m); n == name && l > 0 && l < level {
				m.About = "the same model with less thinking"
				out = append(out, m)
			}
		}
	} else {
		most, priced := price(def)
		for _, m := range all {
			cost, ok := price(m)
			if m.ID == def.ID || m.About == "" || outdated.MatchString(m.About) || ok && (!priced || cost > most) {
				continue
			}
			out = append(out, m)
		}
	}
	if len(out) < 2 {
		return nil
	}
	return out
}

var (
	outdated = regexp.MustCompile(`(?i)\b(legacy|previous generation)\b`)
	prices   = regexp.MustCompile(`\$([0-9.]+)/\$([0-9.]+)`)
	levels   = regexp.MustCompile(`^(.*) \((Low|Medium|High)\)$`)
)

// price is what a model costs for what it writes, if that is said.
func price(m Model) (float64, bool) {
	p := prices.FindStringSubmatch(m.About)
	if p == nil {
		return 0, false
	}
	n, err := strconv.ParseFloat(p[2], 64)
	return n, err == nil
}

// thinking splits "Gemini 4 Neon (High)" into the model and a level.
func thinking(m Model) (name string, level int) {
	p := levels.FindStringSubmatch(m.Name)
	if p == nil {
		return m.Name, 0
	}
	return p[1], map[string]int{"Low": 1, "Medium": 2, "High": 3}[p[2]]
}

// Describe writes choices down for a lead.
func Describe(list []Model) string {
	var out []string
	for i, m := range list {
		s := m.ID
		if i == 0 {
			s += " (the default)"
		}
		if m.About != "" {
			s += ": " + strings.TrimSuffix(m.About, ".")
		}
		out = append(out, s)
	}
	return strings.Join(out, "; ")
}
