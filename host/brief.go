package host

import (
	"context"
	"path/filepath"
)

const sessionWords = 4000

func (f *Factory) SessionWords(ctx context.Context) (string, error) {
	c, err := f.Config(ctx)
	if err != nil {
		return "", err
	}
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
	if c, err := configIn(substrate); err == nil && c.Session.Skill == "" {
		notes = append(notes, configFile+": session.skill is not set, so the brief has no words of the factory")
	}
	return notes
}
