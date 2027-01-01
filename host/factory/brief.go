package factory

import (
	"context"
	"fmt"
	"path/filepath"
)

const sessionWords = 4000

func (f *Factory) SessionWords(ctx context.Context) (string, error) {
	c, err := f.Config(ctx)
	if err != nil {
		return "", err
	}
	dir, err := f.Substrate(ctx, c.Source)
	if err != nil {
		return "", err
	}
	words, err := SkillText(dir, c.Session.Skill)
	return Veil(words), err
}

func BriefLacks(dir string) (notes []string) {
	substrate := filepath.Join(dir, Folder)
	if !Exists(filepath.Join(substrate, ConfigFile)) {
		return nil
	}
	agents, _ := AgentsIn(substrate)
	machine := &Factory{Root: mainCheckout(dir)}
	for _, program := range Briefed() {
		if _, err := machine.Finds(program); err != nil && len(UsersOf(program, agents)) == 0 {
			continue
		}
		if path, lacks := Hooked[program].lacksBrief(dir); lacks {
			notes = append(notes, fmt.Sprintf("%s: no hook gives a session of %s the brief: satelle %s install brief, run in that checkout, adds it", path, program, program))
		}
	}
	if c, err := ConfigIn(substrate); err == nil && c.Session.Skill == "" {
		notes = append(notes, ConfigFile+": session.skill is not set, so the brief has no words of the factory")
	}
	return notes
}
