package host

import "context"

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
