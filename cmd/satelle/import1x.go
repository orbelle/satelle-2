package main

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
	"github.com/orbelle/satelle/v2/internal/v1x"
)

const importUse = "usage: satelle story import-1x FILE --member M [--dry-run] [--allow-unverified] (the owner, in the control checkout)"

type importPlan struct {
	item       v1x.Item
	state      string
	unverified bool
	refusal    string
	chain      bool
	imported   string
	skip       string
}

func storyImport1x(args []string, g globals) error {
	if len(args) == 0 || strings.HasPrefix(args[0], "-") {
		return errors.New(importUse)
	}
	file := args[0]
	flags := flag.NewFlagSet("story import-1x", flag.ContinueOnError)
	flags.SetOutput(io.Discard)
	member := flags.String("member", "", "")
	dry := flags.Bool("dry-run", false, "")
	allow := flags.Bool("allow-unverified", false, "")
	if err := flags.Parse(args[1:]); err != nil || flags.NArg() != 0 || strings.TrimSpace(*member) == "" {
		return errors.New(importUse)
	}
	if err := personOnly("story import-1x"); err != nil {
		return err
	}
	items, err := readExport(file)
	if err != nil {
		return refused(err)
	}
	dir, _, err := ledgerPaths(g.dir)
	if err != nil {
		return err
	}
	f, actor, err := guardedLedger(dir, g.actor)
	if err != nil {
		return err
	}
	if err := f.Refresh(10*time.Second, true); err != nil {
		return err
	}
	s, err := f.Snapshot()
	if err != nil {
		return err
	}
	if err := s.CheckImport(actor, *member); err != nil {
		return refused(err)
	}
	start := ""
	workflow, station, startErr := s.ImportStart(*member)
	if startErr == nil {
		start = workflow + "/" + station
	}
	plans := make([]importPlan, 0, len(items))
	for _, it := range items {
		p := importPlan{item: it, state: factory.ImportedState(it.Summary.Status)}
		switch {
		case it.Summary.Kind != "" && it.Summary.Kind != factory.StoryKind:
			p.skip = "kind " + it.Summary.Kind + " is not a story"
		case s.ImportedAs(it.Summary.ID) != "":
			p.imported = s.ImportedAs(it.Summary.ID)
		case p.state == factory.StateOpen && startErr != nil:
			p.refusal = startErr.Error()
		default:
			err := checkItem(it)
			switch {
			case err == nil:
			case errors.Is(err, v1x.ErrChain) && *allow:
				p.unverified = true
			default:
				p.refusal, p.chain = err.Error(), errors.Is(err, v1x.ErrChain)
			}
		}
		plans = append(plans, p)
	}
	var recorded, already, skipped int
	var refusals, chains []string
	var batch []factory.Import
	var pending []*importPlan
	size := 0
	flush := func() error {
		if len(batch) == 0 {
			return nil
		}
		out, err := f.ImportStories(actor, batch)
		if err != nil {
			return refused(fmt.Errorf("%w (imported %d before this batch of %d)", err, recorded, len(batch)))
		}
		for i, o := range out {
			p := pending[i]
			if o.Already {
				already++
				fmt.Printf("%s already imported as %s; nothing recorded\n", o.V1ID, o.ID)
				continue
			}
			recorded++
			fmt.Printf("imported %s (%q) as %s: 1.x status %s, recorded %s\n", o.V1ID, p.item.Title(), o.ID, dash(p.item.Summary.Status), p.mapped(start))
		}
		batch, pending, size = nil, nil, 0
		return nil
	}
	for i := range plans {
		p := &plans[i]
		id := p.item.Summary.ID
		switch {
		case p.skip != "":
			skipped++
			fmt.Printf("skip %s: %s\n", id, p.skip)
			continue
		case p.imported != "":
			already++
			fmt.Printf("%s already imported as %s; nothing recorded\n", id, p.imported)
			continue
		case p.refusal != "":
			if p.chain {
				chains = append(chains, id+": "+p.refusal)
			} else {
				refusals = append(refusals, id+": "+p.refusal)
			}
			fmt.Printf("refuse %s (%q): %s\n", id, p.item.Title(), p.refusal)
			continue
		case *dry:
			fmt.Printf("would import %s (%q): 1.x status %s, recorded %s\n", id, p.item.Title(), dash(p.item.Summary.Status), p.mapped(start))
			recorded++
			continue
		}
		in, err := importOf(f, p.item, *member, p.unverified)
		if err != nil {
			return fmt.Errorf("1.x item %s: %w (imported %d before it)", id, err, recorded)
		}
		n := importSize(in)
		if len(batch) > 0 && (len(batch) >= importBatch || size+n > importBatchBytes) {
			if err := flush(); err != nil {
				return err
			}
		}
		batch, pending, size = append(batch, in), append(pending, p), size+n
	}
	if err := flush(); err != nil {
		return err
	}
	refused := len(refusals) + len(chains)
	switch {
	case *dry:
		fmt.Printf("dry run: %d would be imported, %d already imported, %d refused, %d skipped; nothing was recorded\n", recorded, already, refused, skipped)
	case recorded == 0 && refused == 0:
		fmt.Printf("nothing to import: %d already imported, %d skipped; nothing was recorded\n", already, skipped)
	default:
		fmt.Printf("imported %d, %d already imported, %d refused, %d skipped\n", recorded, already, refused, skipped)
	}
	return importRefusals(refusals, chains)
}

func importRefusals(refusals, chains []string) error {
	var parts []string
	if len(refusals) > 0 {
		parts = append(parts, fmt.Sprintf("%d 1.x items refused:\n  %s", len(refusals), strings.Join(refusals, "\n  ")))
	}
	if len(chains) > 0 {
		parts = append(parts, fmt.Sprintf("%d 1.x items refused because their chain does not verify (--allow-unverified records them marked unverified):\n  %s",
			len(chains), strings.Join(chains, "\n  ")))
	}
	if len(parts) == 0 {
		return nil
	}
	return refused(errors.New(strings.Join(parts, "\n")))
}

const (
	importBatch      = 100
	importBatchBytes = 512 << 10
)

func importSize(in factory.Import) int {
	b, _ := json.Marshal(in)
	return len(b)
}

func (p importPlan) mapped(start string) string {
	mapped := p.state
	if p.state == factory.StateOpen {
		mapped = "parked at " + start
	}
	if p.unverified {
		mapped += " (unverified)"
	}
	return mapped
}

func readExport(file string) ([]v1x.Item, error) {
	in, err := os.Open(file)
	if err != nil {
		return nil, err
	}
	defer in.Close()
	items, err := v1x.Read(in)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", file, err)
	}
	return items, nil
}

func checkItem(it v1x.Item) error {
	if err := it.Verify(); err != nil {
		return err
	}
	for _, a := range it.Attachments {
		data, err := a.Content()
		if err != nil {
			return fmt.Errorf("%w: %v", v1x.ErrChain, err)
		}
		if a.SHA256 != "" {
			sum := sha256.Sum256(data)
			if want := strings.TrimPrefix(a.SHA256, "sha256:"); want != hex.EncodeToString(sum[:]) {
				return fmt.Errorf("%w: attachment %q does not hash to its recorded sha256 %s", v1x.ErrChain, a.Name, a.SHA256)
			}
		}
	}
	return nil
}

func importOf(f interface{ PutBlob([]byte) (string, error) }, it v1x.Item, member string, unverified bool) (factory.Import, error) {
	history, err := it.History(!unverified)
	if err != nil {
		return factory.Import{}, err
	}
	in := factory.Import{V1ID: it.Summary.ID, Title: it.Title(), Body: it.Body(), Criteria: it.Criteria(), Member: member,
		Status: it.Summary.Status, Unverified: unverified}
	if in.History, err = f.PutBlob(history); err != nil {
		return factory.Import{}, err
	}
	for _, a := range it.Attachments {
		data, err := a.Content()
		if err != nil {
			if !unverified {
				return factory.Import{}, err
			}
			continue
		}
		sum, err := f.PutBlob(data)
		if err != nil {
			return factory.Import{}, err
		}
		in.Attachments = append(in.Attachments, factory.ImportAttachment{Name: a.Name, SHA256: sum, V1SHA256: a.SHA256, MediaType: a.MediaType})
	}
	return in, nil
}
