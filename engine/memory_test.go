package engine

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestOnlyAnAmountOfMemoryIsTakenAndOnlyWhereAScriptRuns(t *testing.T) {
	check := func(step, gate string) error {
		t.Helper()
		dir := t.TempDir()
		text := "name = \"small\"\nstart = \"first\"\n[steps.first]\n" + step + "\ngates = [\"seen\"]\npass = \"last\"\n[steps.last]\nend = true\n" +
			"[gates.seen]\n" + gate + "\n[workflows]\ndefault = \"small\"\n"
		if err := os.WriteFile(filepath.Join(dir, "small.toml"), []byte(text), 0o600); err != nil {
			t.Fatal(err)
		}
		set, err := Load(dir)
		if err == nil {
			_, err = Check(set)
		}
		return err
	}
	const command, asks = "command = \"small\"", "ask = \"send\"\nanswer = \"reply\""
	for _, amount := range []string{`"512M"`, `"8G"`, `"1T"`} {
		key := "\nmemory = " + amount
		for _, c := range [][2]string{{command + key, command}, {command, command + key}, {command, asks + key}} {
			if err := check(c[0], c[1]); err != nil {
				t.Errorf("%q is refused: %v", c, err)
			}
		}
	}
	for _, amount := range []string{`"0G"`, `"-1G"`, `"1.5G"`, `"8"`, `"8g"`, `"8GB"`, `"G"`, `""`, `"9999999999T"`, "8", "0", "true", "1.5"} {
		key := "\nmemory = " + amount
		for _, c := range [][2]string{{command + key, command}, {command, command + key}, {command, asks + key}} {
			want := fmt.Sprintf("memory is %q, and it is a whole number above 0 with M, G or T", strings.Trim(amount, `"`))
			if err := check(c[0], c[1]); err == nil || !strings.Contains(err.Error(), want) {
				t.Errorf("%q gives %v, and not %q", c, err, want)
			}
		}
	}
	for _, c := range [][3]string{
		{command + "\nmemory = {}", command, "step first: its memory is a table"},
		{command, command + "\nmemory = {}", "gate seen: its memory is a table"},
		{command, asks + "\n[gates.seen.memory]", "gate seen: its memory is a table"},
		{command, command + "\nmemory = []", "memory = []"},
	} {
		if err := check(c[0], c[1]); err == nil || !strings.Contains(err.Error(), c[2]) {
			t.Errorf("%q gives %v, and not %q", c[:2], err, c[2])
		}
	}
	const key = "\nmemory = \"8G\""
	for _, step := range []string{"agent = \"coder\"\nskill = \"do\"", "person = \"owner\"", ""} {
		if err := check(step+key, command); err == nil || !strings.Contains(err.Error(), "step first: it has memory") {
			t.Errorf("the step %q with memory gives %v", step, err)
		}
	}
	for _, gate := range []string{"review = \"look\"\nagents = [\"reader\"]", "person = \"owner\""} {
		if err := check(command, gate+key); err == nil || !strings.Contains(err.Error(), "gate seen: it has memory") {
			t.Errorf("the gate %q with memory gives %v", gate, err)
		}
	}
}
