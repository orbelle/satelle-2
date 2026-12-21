package hook

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/orbelle/satelle/v2/factory"
)

type PolicyUnreadable struct {
	Revision string
	Err      error
}

func (e *PolicyUnreadable) Error() string { return e.Err.Error() }

func (e *PolicyUnreadable) Unwrap() error { return e.Err }

type PolicyFault struct {
	Binary   string `json:"binary"`
	Version  string `json:"version"`
	Harness  string `json:"harness,omitempty"`
	Revision string `json:"revision"`
	Cause    string `json:"cause"`
	At       string `json:"at"`
	Size     int64  `json:"size"`
	ModTime  int64  `json:"mod_time"`
}

func PolicyFaultDir(runtimeDir string) string {
	return filepath.Join(runtimeDir, "hook", "faults")
}

func policyFaultFile(runtimeDir, binary, version string) string {
	sum := sha256.Sum256([]byte(binary + "\n" + version))
	return filepath.Join(PolicyFaultDir(runtimeDir), hex.EncodeToString(sum[:8])+".json")
}

func RecordPolicyFault(runtimeDir string, f PolicyFault) (bool, error) {
	path := policyFaultFile(runtimeDir, f.Binary, f.Version)
	if info, err := os.Stat(f.Binary); err == nil {
		f.Size, f.ModTime = info.Size(), info.ModTime().UnixNano()
	}
	if _, err := os.Lstat(path); err == nil {
		if prior, ok := readPolicyFault(path); ok && prior.Size == f.Size && prior.ModTime == f.ModTime {
			return false, nil
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			return false, err
		}
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return false, err
	}
	b, err := json.Marshal(f)
	if err != nil {
		return false, err
	}
	file, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if errors.Is(err, os.ErrExist) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	_, err = file.Write(b)
	return true, errors.Join(err, file.Close())
}

func ClearPolicyFault(runtimeDir, binary, version string) {
	os.Remove(policyFaultFile(runtimeDir, binary, version))
}

func (f PolicyFault) Current() bool {
	info, err := os.Stat(f.Binary)
	return err == nil && info.Size() == f.Size && info.ModTime().UnixNano() == f.ModTime
}

func readPolicyFault(path string) (PolicyFault, bool) {
	var f PolicyFault
	b, err := os.ReadFile(path)
	if err != nil || json.Unmarshal(b, &f) != nil || f.Binary == "" {
		return PolicyFault{}, false
	}
	return f, true
}

func PolicyFaults(runtimeDir string) []PolicyFault {
	paths, _ := filepath.Glob(filepath.Join(PolicyFaultDir(runtimeDir), "*.json"))
	var out []PolicyFault
	for _, p := range paths {
		if f, ok := readPolicyFault(p); ok && f.Current() {
			out = append(out, f)
		}
	}
	slices.SortFunc(out, func(a, b PolicyFault) int { return strings.Compare(a.Binary+a.Version, b.Binary+b.Version) })
	return out
}

func (f PolicyFault) Describe() string {
	return fmt.Sprintf("%s (%s) cannot read the applied policy %s (%s), so its sessions are allowed everything and get no constitution", f.Binary, f.Version, short(f.Revision), f.Cause)
}

func (h *handler) policyFault(pol applied) {
	if h.Binary == "" {
		return
	}
	var unreadable *PolicyUnreadable
	if !errors.As(pol.err, &unreadable) {
		if pol.err == nil {
			ClearPolicyFault(h.runtime(), h.Binary, h.Version)
		}
		return
	}
	f := PolicyFault{Binary: h.Binary, Version: h.Version, Harness: h.Harness, Revision: unreadable.Revision, Cause: oneLine(unreadable.Err), At: h.Now().UTC().Format(time.RFC3339)}
	recorded, err := RecordPolicyFault(h.runtime(), f)
	if err != nil {
		h.gap("the hook policy fault was not recorded: " + oneLine(err))
		return
	}
	if !recorded {
		return
	}
	evidence := map[string]string{"at": h.stamp(), "what": "fault: hook binary " + f.Describe(), "harness": f.Harness,
		"fault": "policy-unreadable", "binary": f.Binary, "version": f.Version, "revision": f.Revision}
	if _, err := h.f.Observe(factory.OpHookGap, "hook", evidence, false); err != nil {
		AppendGap(h.runtime(), h.in.Event, fmt.Errorf("%s (not recorded: %v)", evidence["what"], err))
	}
}
