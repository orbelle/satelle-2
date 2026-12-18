package main

import (
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/orbelle/satelle/v2/migrate"
)

const v1Check = "v1"

func (h *factoryHost) v1Checks() []hostCheck {
	dirs := []string{h.control}
	for _, name := range h.members() {
		if p, ok := h.local.Members[name]; ok && p.Checkout != "" {
			dirs = append(dirs, p.Checkout)
		}
	}
	if hostEnv, err := migrate.HostFromEnv(""); err == nil {
		for _, p := range migrate.AwaitingCheckouts(hostEnv.DataDir) {
			if !slices.Contains(dirs, p) {
				dirs = append(dirs, p)
			}
		}
	}
	var out []hostCheck
	for _, dir := range dirs {
		if _, err := os.Stat(dir); err != nil || !migrate.Awaiting(dir) {
			continue
		}
		var held []string
		if migrate.IsLegacyRepo(dir) {
			held = append(held, ".satelle/ (1.x)")
		}
		for _, f := range migrate.HookFiles(dir) {
			what := f
			if slices.Contains(migrate.Stubbed(dir), f) {
				what += " (hook stub)"
			}
			held = append(held, what)
		}
		out = append(out, warn(v1Check, dir, "awaiting migration: it still carries Satelle 1.x: "+strings.Join(held, ", "),
			fmt.Sprintf("port its process to Satelle 2 (an agent reviews the 1.x .satelle against the new and removes the 1.x files), then cd %s && satelle migrate repo --plan, then satelle migrate repo to carry its open 1.x stories", migrate.ShellQuote(dir))))
	}
	if len(out) == 0 {
		return []hostCheck{pass(v1Check, "Satelle 1.x", "no checkout here or recorded by satelle migrate host awaits migration")}
	}
	return out
}
