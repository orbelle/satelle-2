package server_test

import (
	"encoding/json"
	"testing"

	"github.com/orbelle/satelle/v2/kernel"
)

const declaredServices = "service:web, service:server, service:hub, service:cli, service:platform"

func servicesMembers() map[string]kernel.Member {
	m := twoMembers()
	app := m["satelle-2"]
	app.Services = []string{"web", "server", "hub", "cli", "platform"}
	m["satelle-2"] = app
	return m
}

func TestMCPCreateStoryCarriesOneDeclaredServiceAndGetItemNamesItAC2AC3AC4(t *testing.T) {
	e, data := writeEnv(t, servicesMembers())
	token := e.writeToken(bob.Subject)
	for name, tags := range map[string][]string{"none": nil, "unknown": {"service:web2"}, "two": {"service:web", "service:hub"}} {
		args := createArgs("Service "+name, "satelle-2", goodSections())
		args["tags"] = tags
		e.refusedCreate(t, data, token, args, declaredServices)
	}
	plain := createArgs("Service on self", "self", goodSections())
	plain["tags"] = []string{"service:hub"}
	e.refusedCreate(t, data, token, plain, "declares no services")

	args := createArgs("Service hub", "satelle-2", goodSections())
	args["tags"] = []string{"service:hub"}
	id := e.create(token, args)["id"].(string)
	v := e.ok(e.readToken(bob.Subject, readFactory), "get_item", map[string]any{"factory": readFactory, "item_id": id})
	item, _ := v["item"].(map[string]any)
	if item["service"] != "hub" {
		t.Fatalf("AC2: get_item does not name the service: %v", item)
	}

	tmpl := e.ok(e.readToken(bob.Subject, readFactory), "story_template", map[string]any{"factory": readFactory})
	if services, _ := json.Marshal(tmpl["services"]); string(services) != `[{"member":"satelle-2","services":["web","server","hub","cli","platform"]}]` {
		t.Errorf("AC5: story_template services %s", services)
	}
}
