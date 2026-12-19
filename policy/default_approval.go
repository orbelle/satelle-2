package policy

import "io/fs"

const DefaultApprovalSkillName = "approval"

const defaultApprovalSkillFile = "packs/kaikaku/skills/approval.md"

func DefaultApprovalSkill() (string, error) {
	data, err := fs.ReadFile(Packs, defaultApprovalSkillFile)
	return string(data), err
}
