package main

import (
	"encoding/json"
	"fmt"
	"io"

	"github.com/orbelle/satelle/v2/frame"
)

func printAttention(w io.Writer, items []frame.Attention, asJSON bool) error {
	if asJSON {
		b, err := json.MarshalIndent(items, "", "  ")
		if err != nil {
			return err
		}
		if _, err := fmt.Fprintln(w, string(b)); err != nil {
			return err
		}
	} else {
		for _, a := range items {
			if _, err := fmt.Fprintln(w, a.Line()); err != nil {
				return err
			}
		}
	}
	if len(items) > 0 {
		return exitStatus(1)
	}
	return nil
}
