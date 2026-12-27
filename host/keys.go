package host

import (
	"os"
)

const gitToken = "SATELLE_GIT_TOKEN"

func (a Agent) given() (names []string) {
	for _, name := range a.SignIn {
		if os.Getenv(name) != "" {
			names = append(names, name)
		}
	}
	return names
}

func concealKeys(agents map[string]Agent) {
	for _, a := range agents {
		for _, name := range a.given() {
			if value := os.Getenv(name); len(value) >= secretLength {
				conceal(value)
			}
		}
	}
}
