package host

import (
	"context"
	"fmt"
	"path/filepath"
)

const sessionWords = 4000

func (f *Factory) SessionWords(ctx context.Context) (words string, set bool, err error) {
	c, err := f.Config(ctx)
	if err != nil {
		return "", false, err
	}
	dir, err := f.substrate(ctx, c.source)
	if err != nil {
		return "", false, err
	}
	words, err = skillText(dir, c.Session.Skill)
	return veil(words), c.Session.Skill != "", err
}

func BriefLacks(dir string) (notes []string) {
	substrate := filepath.Join(dir, folder)
	if !exists(filepath.Join(substrate, configFile)) {
		return nil
	}
	agents, _ := agentsIn(substrate)
	machine := &Factory{Root: mainCheckout(dir)}
	for _, program := range Briefed() {
		if _, err := machine.finds(program); err != nil && len(usersOf(program, agents)) == 0 {
			continue
		}
		if path, lacks := hooked[program].lacksBrief(dir); lacks {
			notes = append(notes, fmt.Sprintf("%s: no hook gives a session of %s the brief: satelle %s install brief, run in that checkout, adds it", path, program, program))
		}
	}
	if c, err := configIn(substrate); err == nil && c.Session.Skill == "" {
		notes = append(notes, configFile+": session.skill is not set, so the brief has no words of the factory")
	}
	return notes
}
