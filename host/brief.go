package host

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
	return f.wordsOf(ctx, c)
}

func SessionRole(ctx context.Context, root string) (string, error) {
	f, applied, err := rolesIn(root)
	if err != nil {
		return "", err
	}
	defer f.Close()
	inside, _, _, err := f.inside()
	if inside != "" {
		return "", nil
	}
	if err != nil {
		return "", untold(err)
	}
	f.folded = applied.Running
	c, err := f.configAt(ctx, applied.Sets[applied.Current].Source)
	if err != nil {
		return "", err
	}
	if c.Session.Skill == "" {
		return "session.skill is not set in the applied " + configFile + ", so the factory has no words for its session\n", nil
	}
	return f.wordsOf(ctx, c)
}

func (f *Factory) wordsOf(ctx context.Context, c Config) (string, error) {
	dir, err := f.substrate(ctx, c.source)
	if err != nil {
		return "", err
	}
	words, err := skillText(dir, c.Session.Skill)
	return veil(words), err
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
