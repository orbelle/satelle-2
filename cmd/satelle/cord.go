package main

import (
	"errors"
	"fmt"
	"os"
	"strconv"
	"strings"

	"github.com/orbelle/satelle/v2/factory"
	"golang.org/x/term"
)

func askCommand(args []string, g globals) error {
	const use = "usage: satelle ask --file F [--item ID]"
	var file, item string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--file", "-file":
			if file != "" || i+1 >= len(args) {
				return errors.New(use)
			}
			i++
			file = args[i]
		case "--item", "-item":
			if item != "" || i+1 >= len(args) {
				return errors.New(use)
			}
			i++
			item = args[i]
		default:
			return errors.New(use)
		}
	}
	if file == "" {
		return errors.New(use)
	}
	bound := os.Getenv("SATELLE_ITEM")
	if bound != "" && item != "" && item != bound {
		return refused(fmt.Errorf("--item %s is not %s, the item this session holds", item, bound))
	}
	if item == "" {
		item = bound
	}
	data, err := os.ReadFile(file)
	if err != nil {
		return err
	}
	ask, err := factory.ParseAsk(data)
	if err != nil {
		return err
	}
	ask.Item = item
	if raw := os.Getenv("SATELLE_EPOCH"); raw != "" {
		epoch, nerr := strconv.ParseUint(raw, 10, 64)
		if nerr != nil || epoch == 0 {
			return refused(errors.New("ask --item under a lease needs SATELLE_EPOCH matching that lease"))
		}
		ask.Epoch = epoch
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	r, err := f.Ask(actor, ask)
	if err != nil {
		return refused(err)
	}
	fmt.Println(r.ID)
	if r.Item.Andon.Status == "delegated" {
		fmt.Printf("%s settled by policy %s; not forwarded\n", r.ID, r.Item.Andon.Policy)
		return nil
	}
	fmt.Printf("%s forwarded unscreened to role %s\n", r.ID, r.Item.Andon.Role)
	return nil
}

func answerCommand(args []string, g globals) error {
	const use = "usage: satelle answer REQ ANSWER [--receipt R]"
	if os.Getenv("SATELLE_ITEM") != "" {
		return refused(errors.New("answering is a person's act; SATELLE_ITEM is set, so this is not an operator (SPEC 15.4)"))
	}
	if err := personAct("answering", "a person with role operator"); err != nil {
		return err
	}
	var req, answer, receipt string
	for i := 0; i < len(args); i++ {
		switch args[i] {
		case "--receipt", "-receipt":
			if receipt != "" || i+1 >= len(args) {
				return errors.New(use)
			}
			i++
			receipt = args[i]
		default:
			if strings.HasPrefix(args[i], "-") {
				return errors.New(use)
			}
			switch {
			case req == "":
				req = args[i]
			case answer == "":
				answer = args[i]
			default:
				return errors.New(use)
			}
		}
	}
	if req == "" || answer == "" {
		return errors.New(use)
	}
	if factory.RecoveryID(req) && receipt == "" {
		return answerRecovery(g, req, answer)
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	// A person answer is the OS user's principal. -actor cannot pose as
	// someone else, including an agent posing as a person. A remote answer
	// is the hub token, which Answer refuses unless that principal is a person.
	f, actor, err := openLedger(dir, "")
	if err != nil {
		return err
	}
	if g.actor != "" && g.actor != actor {
		return refused(fmt.Errorf("-actor %s is not the principal mapped to this OS user (%s); a person answer cannot pose as someone else", g.actor, actor))
	}
	if f.Local != nil && !term.IsTerminal(int(os.Stdin.Fd())) {
		return refused(errors.New("answering is a person's act and needs an interactive terminal"))
	}
	if err := f.Answer(actor, req, answer, receipt); err != nil {
		return refused(err)
	}
	fmt.Printf("%s answered %q by %s\n", req, answer, actor)
	return nil
}

func faultCommand(args []string, g globals) error {
	const use = "usage: satelle fault ITEM --gate G [--finding ID]... [--cause C] [--evidence E]"
	var item, gate, cause, evidence string
	var findings []string
	for i := 0; i < len(args); i++ {
		take := func() (string, error) {
			if i+1 >= len(args) {
				return "", errors.New(use)
			}
			i++
			return args[i], nil
		}
		switch args[i] {
		case "--gate", "-gate":
			if gate != "" {
				return errors.New(use)
			}
			v, err := take()
			if err != nil {
				return err
			}
			gate = v
		case "--finding", "-finding":
			v, err := take()
			if err != nil {
				return err
			}
			findings = append(findings, v)
		case "--cause", "-cause":
			if cause != "" {
				return errors.New(use)
			}
			v, err := take()
			if err != nil {
				return err
			}
			cause = v
		case "--evidence", "-evidence":
			if evidence != "" {
				return errors.New(use)
			}
			v, err := take()
			if err != nil {
				return err
			}
			evidence = v
		default:
			if strings.HasPrefix(args[i], "-") || item != "" {
				return errors.New(use)
			}
			item = args[i]
		}
	}
	if item == "" || gate == "" {
		return errors.New(use)
	}
	if env := os.Getenv("SATELLE_ITEM"); env != "" && env != item {
		return refused(fmt.Errorf("SATELLE_ITEM=%s does not match %s", env, item))
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	var epoch uint64
	if raw := os.Getenv("SATELLE_EPOCH"); raw != "" && os.Getenv("SATELLE_ITEM") == item {
		if epoch, err = strconv.ParseUint(raw, 10, 64); err != nil || epoch == 0 {
			return refused(errors.New("fault under a lease needs SATELLE_EPOCH matching that lease"))
		}
	}
	opened, err := f.RecordFault(actor, item, factory.FaultReport{Gate: gate, Findings: findings, Cause: cause, Evidence: evidence, Epoch: epoch})
	if err != nil {
		return refused(err)
	}
	fmt.Printf("fault recorded on %s\n", item)
	if opened != "" {
		fmt.Printf("correction %s\n", opened)
	}
	return nil
}
