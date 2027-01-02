package main

import (
	"bytes"
	"math/rand/v2"
	"testing"
)

func TestATableWrittenRowByRowIsLaidOutAsOneThatIsHeld(t *testing.T) {
	t.Parallel()
	const seed = 7
	random := rand.New(rand.NewPCG(seed, seed))
	cells := []string{"", "", "a", "ab c", "a longer cell", "é", "日本語", "<a> & b", magenta + onlyYou + usual, "two\nlines", "a\tb", "a\vb", "\v", "a\fb", "\f", "a\fb\vc\f"}
	for range 5000 {
		rows := make([][]string, random.IntN(12))
		for i := range rows {
			for range random.IntN(6) {
				rows[i] = append(rows[i], cells[random.IntN(len(cells))])
			}
		}
		var held, got bytes.Buffer
		call{out: &held}.table(rows)
		err := call{out: &got}.tableOf(func(see func([]string) error) error {
			for _, row := range rows {
				if err := see(row); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil || got.String() != held.String() {
			t.Fatalf("%q is written as\n%q\nand held as\n%q\n%v", rows, got.String(), held.String(), err)
		}
	}
}
