package main

import (
	"context"
	"errors"
	"fmt"
	"os"

	"github.com/orbelle/satelle/v2/driver"
	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/judge"
	"github.com/orbelle/satelle/v2/kernel"
)

func judgeCommand(ctx context.Context, args []string, g globals) error {
	if len(args) != 1 || g.actor != "" {
		return errors.New("usage: satelle judge ID (the applied policy selects the reviewer)")
	}
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(errors.New("run judge on the serve host outside a performer session"))
	}
	dir, _, control, err := controlRepo(g, "judge")
	if err != nil {
		return err
	}
	if bin, err := os.Executable(); err == nil {
		if err := driver.UseSatelle(control, bin); err != nil {
			return err
		}
	}
	f, err := factory.Open(dir)
	if err != nil {
		return err
	}
	f.Origin = localOrigin()
	result, err := judge.Run(ctx, f, control, args[0])
	if err != nil {
		return refused(err)
	}
	if err := printJSON(result); err != nil {
		return err
	}
	for _, r := range result.Gates {
		if result.Result == "reject" && r.Result == "reject" && r.Mode == kernel.Enforce && r.Kind != "check" {
			return refused(fmt.Errorf("%s rejected %s", r.Gate, args[0]))
		}
	}
	return nil
}
