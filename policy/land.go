package policy

import "strings"

type LandVars struct {
	SHA, Main, Remote, Base, Item, Branch, Scripts string
}

func (v LandVars) Expand(command string) string {
	pairs := []string{
		"{sha}", ShellQuote(v.SHA),
		"{main}", ShellQuote(v.Main),
		"{remote}", ShellQuote(v.Remote),
		"{base}", ShellQuote(v.Base),
		"{item}", ShellQuote(v.Item),
		"{branch}", ShellQuote(v.Branch),
	}
	if v.Scripts != "" {
		pairs = append(pairs, ScriptsPlaceholder, ShellQuote(v.Scripts))
	}
	return strings.NewReplacer(pairs...).Replace(command)
}

func (v LandVars) Env() []string {
	env := []string{"SATELLE_ITEM=" + v.Item, "SATELLE_SHA=" + v.SHA, "SATELLE_MAIN=" + v.Main,
		"SATELLE_REMOTE=" + v.Remote, "SATELLE_BASE=" + v.Base, "SATELLE_BRANCH=" + v.Branch}
	if v.Scripts != "" {
		env = append(env, ScriptsEnv+"="+v.Scripts)
	}
	return env
}
