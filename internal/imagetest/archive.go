package imagetest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"regexp"
	"strings"
	"testing"
	"time"
)

const (
	Main     = "bookworm"
	Updates  = "bookworm-updates"
	Security = "bookworm-security"
	Token    = "a-token-for-anybody"

	keyring = "usr/share/keyrings/debian-archive-keyring.gpg"
	prefix  = "/v2/library/debian/"
)

type File struct {
	Kind       byte
	Name, Link string
	Mode       int64
	UID, GID   int
	Text       string
}

func Folder(name string) File { return File{Kind: tar.TypeDir, Name: name, Mode: 0o755} }
func Text(name, text string) File {
	return File{Kind: tar.TypeReg, Name: name, Mode: 0o644, Text: text}
}
func Program(name, text string) File {
	return File{Kind: tar.TypeReg, Name: name, Mode: 0o755, Text: text}
}
func Link(name, to string) File {
	return File{Kind: tar.TypeSymlink, Name: name, Link: to, Mode: 0o777}
}

type Package struct {
	Suite, Name, Version, Fields string
	About, Files                 []File
}

func (p Package) control(arch string) string {
	return fmt.Sprintf("Package: %s\nVersion: %s\nArchitecture: %s\n%s", p.Name, p.Version, arch, p.Fields)
}

type Archive struct {
	Arch     string
	Base     []File
	Packages []Package
	Until    time.Time
	Alter    func(path string, body []byte) []byte
}

func Root(t testing.TB, name string) string {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	made := &x509.Certificate{SerialNumber: big.NewInt(1), Subject: pkix.Name{CommonName: name}, NotBefore: time.Now().Add(-time.Hour),
		NotAfter: time.Now().Add(time.Hour), IsCA: true, BasicConstraintsValid: true}
	raw, err := x509.CreateCertificate(rand.Reader, made, made, key.Public(), key)
	if err != nil {
		t.Fatal(err)
	}
	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: raw}))
}

func New(t testing.TB, arch string) *Archive {
	t.Helper()
	status := ""
	for _, p := range []Package{{Name: "libc6", Version: "2.36-9", Fields: "Multi-Arch: same\n"}, {Name: "debconf", Version: "1.5.82", Fields: "Provides: debconf-2.0\n"}} {
		status += strings.Replace(p.control(arch), "\n", "\nStatus: install ok installed\n", 1) + "\n"
	}
	return &Archive{
		Arch:  arch,
		Until: time.Now().Add(24 * time.Hour),
		Base: []File{Folder("etc"), Folder("etc/dpkg"), Folder("etc/dpkg/dpkg.cfg.d"), Folder("etc/skel"), Folder("home"), Folder("usr"), Folder("usr/bin"),
			Folder("usr/lib"), Folder("var"), Folder("var/lib"), Folder("var/lib/dpkg"), Folder("var/lib/dpkg/info"), Link("bin", "usr/bin"), Link("lib", "usr/lib"),
			Text("etc/passwd", "root:x:0:0:root:/root:/bin/bash\n"), Text("etc/group", "root:x:0:\n"), Text("etc/subuid", ""), Text("etc/subgid", ""),
			{Kind: tar.TypeReg, Name: "etc/shadow", Mode: 0o640, GID: 42, Text: "root:*:20805:0:99999:7:::\n"}, {Kind: tar.TypeReg, Name: "etc/gshadow", Mode: 0o640, GID: 42, Text: "root:*::\n"},
			Text("etc/skel/.profile", "a profile\n"),
			Text("etc/dpkg/dpkg.cfg.d/docker", "path-exclude /usr/share/doc/*\npath-include /usr/share/doc/*/copyright\n"),
			Program("usr/bin/bash", "bash"), Text("var/lib/dpkg/status", status)},
		Packages: []Package{
			{Name: "ca-certificates", Version: "20250419", Fields: "Depends: debconf (>= 0.5) | debconf-2.0\n", About: []File{Program("postinst", "")},
				Files: []File{Text("usr/share/ca-certificates/mozilla/One_Root.crt", Root(t, "One Root")), Text("usr/share/ca-certificates/mozilla/Two_(Root).crt", Root(t, "Two Root"))}},
			{Name: "git", Version: "1:2.39.5-0", Files: []File{Program("usr/bin/git", "git")}},
			{Name: "procps", Version: "2:4.0.2-3", Files: []File{Program("bin/ps", "ps")}},
			{Name: "tini", Version: "0.19.0-1", Files: []File{Program("usr/bin/tini", "tini")}},
			{Name: "xz-utils", Version: "5.4.1-1", About: []File{Program("postinst", "")}, Files: []File{Program("usr/bin/xz", "xz")}},
		},
	}
}

func packed(t testing.TB, files []File) []byte {
	t.Helper()
	var whole bytes.Buffer
	out := tar.NewWriter(&whole)
	for _, f := range files {
		if err := out.WriteHeader(&tar.Header{Typeflag: f.Kind, Name: f.Name, Linkname: f.Link, Mode: f.Mode, Uid: f.UID, Gid: f.GID, Size: int64(len(f.Text)),
			ModTime: time.Unix(1700000000, 0)}); err != nil {
			t.Fatal(err)
		}
		if _, err := out.Write([]byte(f.Text)); err != nil {
			t.Fatal(err)
		}
	}
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	return whole.Bytes()
}

func xz(t testing.TB, data []byte) []byte {
	t.Helper()
	cmd := exec.Command("xz", "-0c")
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.Output()
	if err != nil {
		t.Fatalf("xz: %v", err)
	}
	return out
}

func (p Package) deb(t testing.TB, arch string) []byte {
	t.Helper()
	files := make([]File, len(p.Files))
	for i, f := range p.Files {
		f.Name = "./" + f.Name
		if f.Kind == tar.TypeLink {
			f.Link = "./" + f.Link
		}
		files[i] = f
	}
	whole := bytes.NewBufferString("!<arch>\n")
	for _, m := range []struct {
		name string
		data []byte
	}{{"debian-binary", []byte("2.0\n")}, {"control.tar.xz", xz(t, packed(t, append([]File{Text("./control", p.control(arch))}, p.About...)))}, {"data.tar.xz", xz(t, packed(t, files))}} {
		fmt.Fprintf(whole, "%-16s%-12d%-6d%-6d%-8s%-10d`\n", m.name, 0, 0, 0, "100644", len(m.data))
		whole.Write(m.data)
		if len(m.data)%2 == 1 {
			whole.WriteByte('\n')
		}
	}
	return whole.Bytes()
}

func sum(data []byte) string { return fmt.Sprintf("%x", sha256.Sum256(data)) }

func (a *Archive) Describe(t testing.TB, from, to string) {
	t.Helper()
	signer := newSigner(t)
	served := map[string][]byte{}

	layer := packed(t, append(append([]File{}, a.Base...), Folder("usr/share"), Folder("usr/share/keyrings"), Text(keyring, string(signer.keyring))))
	var zipped bytes.Buffer
	out := gzip.NewWriter(&zipped)
	out.Write(layer)
	if err := out.Close(); err != nil {
		t.Fatal(err)
	}
	asJSON := func(value any) []byte {
		data, err := json.Marshal(value)
		if err != nil {
			t.Fatal(err)
		}
		return data
	}
	held := func(folder string, data []byte) map[string]any {
		served[prefix+folder+"/sha256:"+sum(data)] = data
		return map[string]any{"digest": "sha256:" + sum(data), "size": len(data)}
	}
	config := held("blobs", asJSON(map[string]any{"architecture": a.Arch, "os": "linux", "history": []any{map[string]string{"created_by": "the base"}}}))
	manifest := held("manifests", asJSON(map[string]any{"config": config, "layers": []any{held("blobs", zipped.Bytes())}}))
	manifest["platform"] = map[string]string{"os": "linux", "architecture": a.Arch}
	other := map[string]any{"digest": "sha256:" + sum(nil), "platform": map[string]string{"os": "linux", "architecture": "another"}}
	served[prefix+"manifests/bookworm-slim"] = asJSON(map[string]any{"manifests": []any{other, manifest}})

	for suite, folder := range map[string]string{Main: "/debian", Updates: "/debian", Security: "/debian-security"} {
		list := ""
		for i, p := range a.Packages {
			if p.Suite != suite && (p.Suite != "" || suite != Main) {
				continue
			}
			deb, file := p.deb(t, a.Arch), fmt.Sprintf("pool/%s_%d.deb", p.Name, i)
			served[folder+"/"+file] = deb
			list += p.control(a.Arch) + "Filename: " + file + "\nSHA256: " + sum(deb) + "\n\n"
		}
		packages := xz(t, []byte(list))
		at := folder + "/dists/" + suite + "/"
		served[at+"main/binary-"+a.Arch+"/by-hash/SHA256/"+sum(packages)] = packages
		served[at+"InRelease"] = signer.sign(t, fmt.Sprintf("Origin: Debian\nCodename: %s\nValid-Until: %s\nSHA256:\n %s %d main/binary-%s/Packages.xz\n",
			suite, a.Until.UTC().Format("Mon, 02 Jan 2006 15:04:05 UTC"), sum(packages), len(packages), a.Arch))
	}

	var server *httptest.Server
	server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/token" && r.URL.Query().Get("scope") == "pull" {
			w.Write(asJSON(map[string]string{"token": Token}))
			return
		}
		if strings.HasPrefix(r.URL.Path, "/v2/") && r.Header.Get("Authorization") != "Bearer "+Token {
			w.Header().Set("WWW-Authenticate", `Bearer realm="`+server.URL+`/token",service="registry",scope="pull"`)
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		body, ok := served[r.URL.Path]
		if !ok {
			http.NotFound(w, r)
			return
		}
		if a.Alter != nil {
			body = a.Alter(r.URL.Path, bytes.Clone(body))
		}
		w.Write(body)
	}))
	t.Cleanup(server.Close)
	text, err := os.ReadFile(from)
	if err != nil {
		t.Fatal(err)
	}
	text = regexp.MustCompile(`https://(registry-1\.docker\.io|deb\.debian\.org)/`).ReplaceAll(text, []byte(server.URL+"/"))
	if err := os.WriteFile(to, text, 0o644); err != nil {
		t.Fatal(err)
	}
}
