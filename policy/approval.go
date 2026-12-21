package policy

import "fmt"

const DefaultApprovalSkillName = "approval"

func (p *Policy) ApprovalSkill(repo string) (string, error) {
	found := false
	var skill string
	var err error
	if p.Revision != "" {
		skill, found, err = p.findSkill(repo, DefaultApprovalSkillName)
	}
	if err == nil && !found {
		err = fmt.Errorf("an approval gate names no skill and the applied policy has no .satelle/skills/%s.md: add that file or name a skill on the gate", DefaultApprovalSkillName)
	}
	return skill, err
}
