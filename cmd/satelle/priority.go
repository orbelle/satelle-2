package main

import (
	"errors"
	"fmt"
	"os"
	"strings"
	"text/tabwriter"

	"github.com/orbelle/satelle/v2/factory"
)

const priorityUse = "usage: satelle priority set (--tag TAG | --story ITEM) LEVEL | satelle priority clear (--tag TAG | --story ITEM) | satelle priority ls [--json] (LEVEL is urgent, high or low; set and clear are role orchestrator's or operator's, outside a lease)"

type priorityTarget struct{ tag, story, level string }

func priorityArgs(args []string, wantLevel bool) (priorityTarget, error) {
	var p priorityTarget
	use := errors.New(priorityUse)
	for i := 0; i < len(args); i++ {
		a := args[i]
		switch {
		case a == "--tag" || a == "-tag" || a == "--story" || a == "-story":
			if i+1 >= len(args) || p.tag != "" || p.story != "" {
				return p, use
			}
			i++
			if strings.HasSuffix(a, "tag") {
				p.tag = args[i]
			} else {
				p.story = args[i]
			}
		case strings.HasPrefix(a, "-"):
			return p, use
		case wantLevel && p.level == "":
			p.level = a
		default:
			return p, use
		}
	}
	if p.tag == "" && p.story == "" || wantLevel && p.level == "" {
		return p, use
	}
	return p, nil
}

func priorityCommand(args []string, g globals) error {
	if len(args) == 0 {
		return errors.New(priorityUse)
	}
	switch args[0] {
	case "ls", "list":
		return priorityList(args[1:], g)
	case "set", "clear":
	default:
		return errors.New(priorityUse)
	}
	set := args[0] == "set"
	p, err := priorityArgs(args[1:], set)
	if err != nil {
		return err
	}
	if set {
		if p.level, err = factory.PriorityLevel(p.level); err != nil {
			return refused(err)
		}
	}
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(errors.New("priority " + args[0] + " runs outside a lease (role orchestrator or operator); SATELLE_ITEM is set, so this session works an item, and a session does not reorder the queue"))
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	if p.story != "" {
		return prioritiseStory(f, actor, p)
	}
	if set {
		err = f.SetTagPriority(actor, p.tag, p.level)
	} else {
		err = f.ClearTagPriority(actor, p.tag)
	}
	if err != nil {
		return refused(err)
	}
	if set {
		fmt.Printf("tag %s has priority %s, set by %s\n", p.tag, p.level, actor)
	} else {
		fmt.Printf("tag %s has no priority, cleared by %s\n", p.tag, actor)
	}
	return nil
}

type tagger interface {
	Snapshot() (*factory.State, error)
	TagStory(actor, id string, add, rm []string) (*factory.Item, error)
}

func prioritiseStory(f tagger, actor string, p priorityTarget) error {
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	it := s.Items[p.story]
	if it == nil || it.Kind != factory.StoryKind {
		return refused(fmt.Errorf("no story %s", p.story))
	}
	add, rm := factory.StoryPriorityChange(it, p.level)
	if len(add) == 0 && len(rm) == 0 {
		return refused(fmt.Errorf("story %s already has priority %s: nothing changes", p.story, factory.PriorityName(factory.PriorityRank(it.Tags))))
	}
	tagged, err := f.TagStory(actor, p.story, add, rm)
	if err != nil {
		return refused(err)
	}
	fmt.Printf("%s tagged by %s: %s\n", p.story, actor, dash(strings.Join(tagged.Tags, ",")))
	return nil
}

func priorityList(args []string, g globals) error {
	asJSON := false
	for _, a := range args {
		if a != "--json" && a != "-json" {
			return errors.New(priorityUse)
		}
		asJSON = true
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, _, err := openLedger(dir, g.actor)
	if err != nil {
		return err
	}
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	rows := s.TagPriorityRows()
	if asJSON {
		return printJSON(rows)
	}
	if len(rows) == 0 {
		fmt.Println("no tag has a priority")
		return nil
	}
	w := tabwriter.NewWriter(os.Stdout, 0, 4, 2, ' ', 0)
	fmt.Fprintln(w, "TAG\tLEVEL\tSET BY\tOPEN STORIES")
	for _, r := range rows {
		fmt.Fprintf(w, "%s\t%s\t%s\t%d\n", r.Tag, r.Level, r.By, r.Open)
	}
	return w.Flush()
}
