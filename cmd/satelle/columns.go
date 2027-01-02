package main

import (
	"errors"
	"fmt"
	"strings"
	"unicode/utf8"
)

const columnGap = 2

var flat = strings.NewReplacer("\n", " ", "\t", " ")

type sameWidth struct{ last, width int }

type columns struct {
	widths [][]sameWidth
	line   int
}

func lineOf(row []string) string {
	var cells []string
	for _, cell := range row {
		cells = append(cells, flat.Replace(cell))
	}
	return "  " + strings.TrimRight(strings.Join(cells, "\t"), "\t")
}

func cellsOf(line string) []string {
	return strings.Split(strings.ReplaceAll(line, "\v", "\t"), "\t")
}

func (c *columns) measure(row []string) {
	for i, line := range strings.Split(lineOf(row), "\f") {
		if i != 0 {
			c.line++
		}
		cells := cellsOf(line)
		for i, cell := range cells[:len(cells)-1] {
			if i == len(c.widths) {
				c.widths = append(c.widths, nil)
			}
			width, of := utf8.RuneCountInString(cell)+columnGap, c.widths[i]
			if n := len(of); n != 0 && of[n-1].last == c.line-1 {
				of[n-1] = sameWidth{c.line, max(of[n-1].width, width)}
			} else {
				c.widths[i] = append(of, sameWidth{c.line, width})
			}
		}
		c.line++
	}
}

func (c *columns) lay(row []string) (string, error) {
	var out strings.Builder
	for i, line := range strings.Split(lineOf(row), "\f") {
		if i != 0 {
			c.line++
		}
		cells := cellsOf(line)
		for i, cell := range cells[:len(cells)-1] {
			for i < len(c.widths) && len(c.widths[i]) != 0 && c.widths[i][0].last < c.line {
				c.widths[i] = c.widths[i][1:]
			}
			pad := -1
			if i < len(c.widths) && len(c.widths[i]) != 0 {
				pad = c.widths[i][0].width - utf8.RuneCountInString(cell)
			}
			if pad < 0 {
				return "", errors.New("the ledger changed while it was read")
			}
			out.WriteString(cell + strings.Repeat(" ", pad))
		}
		out.WriteString(cells[len(cells)-1] + "\n")
		c.line++
	}
	return out.String(), nil
}

func (c call) tableOf(each func(see func(row []string) error) error) error {
	var of columns
	err := each(func(row []string) error {
		of.measure(row)
		return nil
	})
	if err != nil {
		return err
	}
	of.line = 0
	return each(func(row []string) error {
		text, err := of.lay(row)
		if err == nil {
			_, err = fmt.Fprint(c.out, text)
		}
		return err
	})
}
