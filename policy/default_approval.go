package policy

import "io/fs"

const DefaultApprovalSkillName = "approval"

const defaultApprovalSkillFile = "packs/kaikaku/skills/approval.md"

func DefaultApprovalSkill() (string, error) {
	data, err := fs.ReadFile(Packs, defaultApprovalSkillFile)
	return string(data), err
}

func (p *Policy) ApprovalSkill(repo string) (string, error) {
	if p.Revision == "" {
		return DefaultApprovalSkill()
	}
	skill, found, err := p.findSkill(repo, DefaultApprovalSkillName)
	if err != nil || found {
		return skill, err
	}
	return DefaultApprovalSkill()
}
