package kernel

import (
	"fmt"
	"slices"
	"strings"

	"github.com/pelletier/go-toml/v2"
)

func SkillText(text string) (body string, principles []string) {
	if rest, ok := strings.CutPrefix(text, "+++\n"); ok {
		if front, after, ok := strings.Cut(rest, "\n+++\n"); ok {
			var meta struct{ Principles []string }
			_ = toml.Unmarshal([]byte(front), &meta)
			return strings.TrimSpace(after), meta.Principles
		}
	}
	return strings.TrimSpace(text), nil
}

func SkillFiles(name string) []string {
	return []string{"skills/" + name + ".md", "skills/" + name + "/SKILL.md"}
}

type skillSize struct {
	name  string
	bytes int
}

func (p Process) skillSizes(read func(name string) ([]byte, error)) func(string) skillSize {
	seen := map[string]skillSize{}
	return func(name string) skillSize {
		if name == "" {
			return skillSize{}
		}
		if s, ok := seen[name]; ok {
			return s
		}
		s := skillSize{name: name}
		for _, file := range SkillFiles(name) {
			data, err := read(file)
			if err != nil {
				continue
			}
			s.bytes = len(data)
			_, principles := SkillText(string(data))
			for _, pr := range principles {
				if text, err := read("principles/" + pr + ".md"); err == nil {
					s.bytes += len(text)
				}
			}
			break
		}
		seen[name] = s
		return s
	}
}

func (p Process) memberStartAgents(member string, skill func(string) skillSize) map[string]skillSize {
	need := map[string]skillSize{}
	take := func(agent string, s skillSize) {
		if cur, ok := need[agent]; !ok || s.bytes > cur.bytes {
			need[agent] = s
		}
	}
	m := p.Members[member]
	for _, wf := range names(p.Workflows) {
		if !m.Selects(wf) {
			continue
		}
		f := p.Workflows[wf]
		for _, sn := range stationNames(f.Stations) {
			st := f.Stations[sn]
			if st.Performed() {
				for _, agent := range p.Performers(st) {
					take(agent, skill(st.Skill))
				}
			}
			for _, gn := range st.Gates {
				g := p.Gates[gn]
				if g.Kind != "judge" && g.Kind != "approval" {
					continue
				}
				resolved, roster := p.ReviewRoster(st, g)
				roster, _ = p.RosterWithBackups(roster)
				for _, agent := range roster {
					take(agent, skill(resolved.Skill))
				}
			}
		}
	}
	return need
}

func (p Process) DiagnoseStartFit(read func(name string) ([]byte, error)) Diagnostics {
	var out Diagnostics
	skill := p.skillSizes(read)
	for _, member := range names(p.Members) {
		cs := p.Composed(member)
		if len(cs) == 0 {
			continue
		}
		carried, files := len(KernelPrinciplesPrompt()), make([]string, 0, len(cs))
		for _, c := range cs {
			carried += c.Size
			files = append(files, fmt.Sprintf("%s (%d bytes)", c.File, c.Size))
		}
		file := cs[len(cs)-1].File
		need := p.memberStartAgents(member, skill)
		for _, agent := range slices.Sorted(func(yield func(string) bool) {
			for a := range need {
				if !yield(a) {
					return
				}
			}
		}) {
			limit, ok := p.Agents[agent].PromptLimit()
			if !ok {
				continue
			}
			s := need[agent]
			sum := carried + s.bytes
			what := fmt.Sprintf("member %s's constitutions %s, the kernel's principles (%d bytes) and its largest skill with principles, %s (%d bytes), total %d bytes",
				member, strings.Join(files, " and "), len(KernelPrinciplesPrompt()), orDefault(s.name, "none"), s.bytes, sum)
			loc := "agents." + agent + "." + KeyMaxPromptBytes
			switch {
			case limit.Bytes < sum:
				out = append(out, diagnostic(file, loc,
					fmt.Sprintf("agent %s's max_prompt_bytes %d is less than %s", agent, limit.Bytes, what),
					"every start of this member for that agent would be refused before launch",
					"shorten the constitution, the skill or its principles, or raise agents."+agent+".max_prompt_bytes through a process item"))
			case (limit.Bytes-sum)*4 < limit.Bytes:
				out = append(out, warning(file, loc,
					fmt.Sprintf("tight-start: %s leave agent %s less than a quarter of its max_prompt_bytes %d (%d bytes left)", what, agent, limit.Bytes, limit.Bytes-sum),
					"a story's own sections, findings and resume tail must fit in what is left",
					"shorten the constitution or the skill, raise max_prompt_bytes, or accept this advisory (satelle advisory accept)"))
			}
		}
	}
	return out
}
