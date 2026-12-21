package server_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

var keptInMemory = map[string]string{
	"auth.RP.mu":                     "the provider's discovery document and signing keys, fetched from the provider again on a miss",
	"auth.RP.keys":                   "the provider's signing keys, fetched from the provider again on a miss",
	"auth.files.mu":                  "the file store of a hub with no database, which runs on one machine",
	"auth.files.devMu":               "the file store of a hub with no database, which runs on one machine",
	"auth.memDevices.reqs":           "the file store's device requests; with a database they are in auth_device_requests",
	"auth.memDevices.failed":         "the file store's wrong-code counts; with a database they are in auth_device_failures",
	"auth.memNotes.mu":               "the file store's notes and attempts; with a database they are in auth_notes and auth_attempts",
	"auth.memNotes.notes":            "the file store's notes; with a database they are in auth_notes",
	"auth.memNotes.attempts":         "the file store's attempts; with a database they are in auth_attempts",
	"ledgerpg.Listener.mu":           "the wake-up channels of the long polls this process holds, raised by pg_notify",
	"ledgerpg.Listener.waits":        "the wake-up channels of the long polls this process holds, raised by pg_notify",
	"ledgerpg.line.mu":               "this process's line for the factory's lock (how many wait, how long one holds it), which sheds a command its deadline cannot wait for",
	"ledgerpg.Store.mu":              "the factory id and the first load's verification, read again from the database by a new process",
	"ledgerpg.expiryCache.mu":        "a copy of hub_lease_expiries, read again from the table once it is older than the cache age; this process's renewals are committed to the table before the copy",
	"web.forgeHosts":                 "a constant table",
	"web.filterKeys":                 "a constant table",
	"web.orderAliases":               "a constant table",
	"ledgerpg.Store.stateBytes":      "the size of the state this process last loaded or sealed, reported as a metric and replaced on the next load",
	"ledgerpg.Store.lastWrite":       "the bytes of state this process's last commit wrote, read by the cost gate's test and never read to decide",
	"ledgerpg.Store.commits":         "this process's count of commits toward its next sampled whole-state audit; a new process starts the count again",
	"ledgerpg.Store.mismatches":      "this process's count of commits its whole-state audit refused, reported as a metric and never read to decide",
	"server.timedLedger.counted":     "the store's audit mismatches already added to the metric's counter, so each is counted once; never read to decide",
	"server.timedLedger.countedNoop": "the store's no-op audit mismatches already added to the metric's counter, so each is counted once; never read to decide",
	"ledgerpg.Store.noops":           "this process's count of no-op commands toward the next sampled check of their held state; a new process starts the count again",
	"ledgerpg.Store.noopMismatches":  "this process's count of no-op commands the sampled check refused, reported as a metric and never read to decide",
	"metrics.Metrics.mismatches":     "this process's own count of commits the ledger's audit refused, reported by its metrics endpoint and never read to decide",
	"ledgerpg.stateSizes.mu":         "the sizes of the header and item rows this process last loaded or wrote, for the state-bytes metric, replaced on the next load",
	"ledgerpg.stateSizes.items":      "the sizes of the item rows this process last loaded or wrote, for the state-bytes metric, replaced on the next load",
	"metrics.Metrics.mu":             "this process's own request timings, reported by its metrics endpoint and never read to decide",
	"metrics.Metrics.routes":         "this process's own request timings, reported by its metrics endpoint and never read to decide",
	"metrics.Metrics.costs":          "this process's own count of the Postgres statements and bytes written per route, reported by its metrics endpoint and never read to decide",
	"metrics.Metrics.stateBytes":     "this process's own last state size, reported by its metrics endpoint and never read to decide",
	"metrics.Metrics.polls":          "this process's own count of open long polls, reported by its metrics endpoint and never read to decide",
	"metrics.histogram.mu":           "this process's own request timings, reported by its metrics endpoint and never read to decide",
	"metrics.window.mu":              "this process's own request timings of the last hour, reported by its diagnostics and never read to decide",
	"metrics.minuteSlot.routes":      "this process's own request timings of one minute, reported by its diagnostics and never read to decide",
	"metrics.minuteSlot.commands":    "this process's own count of commands by outcome in one minute, reported by its diagnostics and never read to decide",
	"metrics.Metrics.spent":          "this process's own CPU by route, reported by its metrics endpoint and never read to decide",
	"metrics.Metrics.commands":       "this process's own count of commands by outcome, reported by its metrics endpoint and never read to decide",
	"metrics.accountant.mu":          "this process's own CPU split among the requests in flight, reported by its logs and metrics and never read to decide",
	"metrics.accountant.shares":      "the requests in flight sharing this process's CPU, reported by its logs and metrics and never read to decide",
	"metrics.Usage.Commands":         "a diagnostics answer's count of commands by outcome, built for one read and never kept",
	"server.Diagnostics.Usage":       "a diagnostics answer's usage by window, built for one read and never kept",
	"metrics.rolling.mu":             "this process's own request summary of the last hour, reported by /healthz and its diagnostics and never read to decide",
	"metrics.rollingSlot.routes":     "this process's own request summary of one minute, reported by /healthz and its diagnostics and never read to decide",
	"metrics.rollingSlot.commands":   "this process's own count of commands by outcome in one minute, reported by /healthz and its diagnostics and never read to decide",
	"metrics.rollingSlot.refusals":   "this process's own count of refused commands by reason in one minute, reported by /healthz and its diagnostics and never read to decide",
	"metrics.routeMinute.statuses":   "this process's own count of one route's requests by status in one minute, reported by /healthz and its diagnostics and never read to decide",
	"metrics.routeMinute.steps":      "this process's own step timings of one route in one minute, reported by /healthz and its diagnostics and never read to decide",
	"metrics.RouteSummary.Statuses":  "one summary answer, gone when it returns",
	"metrics.RouteSummary.Steps":     "one summary answer, gone when it returns",
	"metrics.Summary.Commands":       "one summary answer, gone when it returns",
	"metrics.Summary.Refusals":       "one summary answer, gone when it returns",
	"server.Healthz.Summary":         "one /healthz answer, gone when it returns",
	"server.Diagnostics.Summary":     "one diagnostics answer, gone when it returns",
	"server.health.mu":               "the dependencies this process last found failing, so a change is logged once",
	"server.Healthz.Checks":          "one /healthz answer, gone when it returns",
	"server.Diagnostics.Requests":    "one diagnostics answer, gone when it returns",
	"mcp.Tool.InputSchema":           "a tool's declared schema, a constant",
	"mcp.createArgs.Sections":        "one request's arguments, gone when it returns",
	"mcp.createArgs.given":           "one request's arguments, gone when it returns",
}

func memoryKind(expr ast.Expr) bool {
	switch t := expr.(type) {
	case *ast.MapType:
		return true
	case *ast.StarExpr:
		return memoryKind(t.X)
	case *ast.SelectorExpr:
		if pkg, ok := t.X.(*ast.Ident); ok {
			return pkg.Name == "sync" && t.Sel.Name != "WaitGroup" && t.Sel.Name != "Once" || pkg.Name == "atomic"
		}
	}
	return false
}

func TestServerKeepsOnlyCachesInMemoryAC5(t *testing.T) {
	found := map[string]bool{}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && d.Name() == "oidctest" {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, err := parser.ParseFile(token.NewFileSet(), path, nil, 0)
		if err != nil {
			return err
		}
		pkg := file.Name.Name
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gen.Specs {
				switch s := spec.(type) {
				case *ast.ValueSpec:
					kept := s.Type != nil && memoryKind(s.Type)
					for _, v := range s.Values {
						if lit, ok := v.(*ast.CompositeLit); ok && memoryKind(lit.Type) {
							kept = true
						}
					}
					if kept {
						for _, n := range s.Names {
							found[pkg+"."+n.Name] = true
						}
					}
				case *ast.TypeSpec:
					st, ok := s.Type.(*ast.StructType)
					if !ok {
						continue
					}
					for _, f := range st.Fields.List {
						if !memoryKind(f.Type) {
							continue
						}
						for _, n := range f.Names {
							found[pkg+"."+s.Name.Name+"."+n.Name] = true
						}
					}
				}
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	var unexplained, gone []string
	for name := range found {
		if keptInMemory[name] == "" {
			unexplained = append(unexplained, name)
		}
	}
	for name, why := range keptInMemory {
		if why != "" && !found[name] {
			gone = append(gone, name)
		}
	}
	slices.Sort(unexplained)
	slices.Sort(gone)
	if len(unexplained) > 0 {
		t.Errorf("AC5: kept in memory across requests and not a cache rebuilt from the database: %v", unexplained)
	}
	if len(gone) > 0 {
		t.Errorf("AC5: listed as kept in memory but no longer in the source: %v", gone)
	}
}
