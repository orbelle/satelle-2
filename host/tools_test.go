package host

import (
	"archive/tar"
	"bytes"
	"crypto/sha256"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func shelfOfTools(t *testing.T, files map[string]string) (address string) {
	t.Helper()
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		text, found := files[strings.TrimPrefix(r.URL.Path, "/")]
		if !found {
			http.NotFound(w, r)
			return
		}
		w.Write([]byte(text))
	}))
	before := http.DefaultClient.Transport
	http.DefaultClient.Transport = server.Client().Transport
	t.Cleanup(func() { http.DefaultClient.Transport = before; server.Close() })
	return server.URL + "/"
}

func summed(text string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(text))) }

func TestAC3AFileWithAnotherSumIsRefusedAndNeverRun(t *testing.T) {
	dir := t.TempDir()
	ran := filepath.Join(dir, "ran")
	program := "#!/bin/sh\ntouch " + ran + "\necho quill 1.2\n"
	from := shelfOfTools(t, map[string]string{"quill": program})
	tool := Tool{Version: "1.2", URL: from + "quill", SHA256: summed("another")}
	at := filepath.Join(dir, "tools")
	err := tool.install(t.Context(), "quill", at)
	holds(t, err, "the sha256 of "+from+"quill is "+summed(program)+", and tools.toml says "+summed("another"))
	if exists(ran) || exists(filepath.Join(at, "bin", "quill")) || exists(filepath.Join(at, "quill", "quill")) {
		t.Error("AC3: a file with another sum was run, linked or kept")
	}
	tool.SHA256 = summed(program)
	must(t, tool.install(t.Context(), "quill", at))
	if !exists(ran) {
		t.Error("AC3: the right file was not checked")
	}
	tool.Version = "1.3"
	holds(t, tool.install(t.Context(), "quill", filepath.Join(dir, "newer")), "quill --version does not say 1.3: quill 1.2")
}

func TestAC3AToolNeedsAVersionAnHttpsAddressAndASum(t *testing.T) {
	t.Parallel()
	w := newTrial(t)
	sum := summed("x")
	file := func(version, url, sum, more string) string {
		return fmt.Sprintf("[tools.quill]\nversion = %q\nurl = %q\nsha256 = %q\n%s", version, url, sum, more)
	}
	for text, want := range map[string]string{
		file("", "https://x.example/q", sum, ""):                                          "tools.quill.version is missing",
		file("1", "http://x.example/q", sum, ""):                                          "tools.quill.url is not an https address",
		file("1", "https://ann:word@x.example/q", sum, ""):                                "tools.quill.url: ",
		file("1", "https://x.example/q", sum[1:], ""):                                     "tools.quill.sha256 is not the 64 hex digits of a sha256",
		file("1", "https://x.example/q", sum, "bin = [\"../q\"]\n"):                       "tools.quill.bin names a program outside its archive",
		file("1", "https://x.example/q", sum, "colour = \"blue\"\n"):                      "colour",
		strings.Replace(file("1", "https://x.example/q", sum, ""), "quill", "\"a/b\"", 1): "is no name of a file",
	} {
		write(t, filepath.Join(w.Root, folder, toolsFile), text)
		_, err := Check(w.Root)
		holds(t, err, want)
		if strings.Contains(err.Error(), "word") {
			t.Errorf("AC5: a sign-in is said: %v", err)
		}
	}
	write(t, filepath.Join(w.Root, folder, toolsFile), file("1", "https://x.example/q", sum, "bin = [\"q/bin/quill\"]\ncheck = [\"version\"]\n"))
	if _, err := Check(w.Root); err != nil {
		t.Errorf("AC3: %v", err)
	}
}

func TestAC3AToolIsTheFileItselfOrProgramsOfAnArchive(t *testing.T) {
	t.Setenv("TRIAL_TOKEN", "a-value-of-the-start")
	var packed bytes.Buffer
	tarred := tar.NewWriter(&packed)
	for name, text := range map[string]string{
		"pen-2/bin/pen": "#!/bin/sh\ntest \"$1\" = version && echo \"pen 2.0 ${TRIAL_TOKEN-}\"\n", "pen-2/bin/nib": "#!/bin/sh\necho nib\n", "pen-2/README": "read me\n",
	} {
		mode := int64(0o755)
		if strings.HasSuffix(name, "README") {
			mode = 0o644
		}
		must(t, tarred.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(text))}))
		_, err := tarred.Write([]byte(text))
		must(t, err)
	}
	must(t, tarred.Close())
	quill := "#!/bin/sh\necho quill 1.2\n"
	from := shelfOfTools(t, map[string]string{"pen.tar": packed.String(), "quill-linux": quill})
	at := t.TempDir()
	pen := Tool{Version: "2.0", URL: from + "pen.tar", SHA256: summed(packed.String()), Bin: []string{"pen-2/bin/pen", "pen-2/bin/nib"}, Check: []string{"version"}}
	must(t, pen.install(t.Context(), "pen", at))
	must(t, Tool{Version: "1.2", URL: from + "quill-linux", SHA256: summed(quill)}.install(t.Context(), "quill", at))
	for name, want := range map[string]string{"quill": "quill 1.2\n", "nib": "nib\n"} {
		if out, err := exec.Command(filepath.Join(at, "bin", name)).CombinedOutput(); err != nil || string(out) != want {
			t.Errorf("AC3: %s says %q, %v", name, out, err)
		}
	}
	pen.Version = "a-value-of-the-start"
	if err := pen.install(t.Context(), "pen", t.TempDir()); err == nil {
		t.Error("AC5: the check of a tool is given a secret of the start")
	}
	pen.Version, pen.Bin = "2.0", []string{"pen-2/README"}
	holds(t, pen.install(t.Context(), "pen", t.TempDir()), "holds no program pen-2/README")
	if entries, err := os.ReadDir(filepath.Join(at, "bin")); err != nil || len(entries) != 3 {
		t.Errorf("AC3: the PATH has %v, %v", entries, err)
	}
}
