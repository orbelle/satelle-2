package integration

import (
	"path/filepath"
	"strings"
	"testing"
)

func (i *installed) service() *program {
	i.t.Helper()
	return i.start(i.command("satelle", "SHELL=/bin/sh")("service", "run"))
}

func TestAC2JoinGivesTheFactoryToTheService(t *testing.T) {
	t.Parallel()
	i := install(t)
	server, b := i.signInService()
	i.makeFactory()
	i.login(server, b)
	list := filepath.Join(i.home, ".config", "satelle", "factories", "list.json")
	if out := i.ok("join"); !strings.Contains(out, i.factory+" is given to the service") {
		t.Errorf("join says %s", out)
	}
	if text := mustRead(t, list); strings.Count(text, i.factory) != 1 {
		t.Errorf("the list holds %s", text)
	}
	second := *i.another()
	second.home, second.env = i.home, i.env
	if out := second.ok("join"); !strings.Contains(out, "joined to "+server) || !strings.Contains(out, "not given to the service: the service works for this factory in "+i.factory) {
		t.Errorf("join of a second checkout says %s", out)
	}
	if text := mustRead(t, list); strings.Contains(text, second.factory) {
		t.Errorf("the list holds %s", text)
	}
}

func TestAC2TheHubKnowsTheVersionOfAMachineThatTheServiceWorksOn(t *testing.T) {
	t.Parallel()
	i := install(t)
	server, b := i.signInService()
	i.makeFactory()
	i.login(server, b)
	i.ok("join")
	i.service()
	i.until("the host is prime", func() bool {
		h, found := i.prime()
		return found && h.This
	})
	if h, _ := i.prime(); h.Version != "dev" {
		t.Errorf("the hub knows this host as %+v", h)
	}
}
