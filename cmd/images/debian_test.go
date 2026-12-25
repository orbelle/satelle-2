package main

import (
	"archive/tar"
	"bytes"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/orbelle/satelle/v2/internal/imagetest"
)

func TestTheWorkerImageHoldsTheNewestPackagesOfDebianAndAllThatTheyNeed(t *testing.T) {
	t.Parallel()
	a := imagetest.New(t, "amd64")
	for i, f := range a.Base {
		if f.Name == "var/lib/dpkg/status" {
			a.Base[i].Text += "Package: perl-base\nStatus: install ok installed\nArchitecture: amd64\nVersion: 5.36.0-7\n\n"
		}
	}
	a.Base = append(a.Base, imagetest.Program("usr/bin/perl", "old perl"), imagetest.Text("usr/lib/perl-old", "old"),
		imagetest.Text("var/lib/dpkg/info/perl-base.list", "/.\n/usr\n/usr/bin\n/usr/bin/perl\n/usr/lib\n/usr/lib/perl-old\n"), imagetest.Text("var/lib/dpkg/info/perl-base.md5sums", "old"))
	program := func(suite, name, version, fields string, more ...imagetest.File) imagetest.Package {
		return imagetest.Package{Suite: suite, Name: name, Version: version, Fields: fields, Files: append(more, imagetest.Program("bin/"+name, name+" "+version))}
	}
	scripted := func(p imagetest.Package, about ...imagetest.File) imagetest.Package {
		p.About = append(about, imagetest.Program("postinst", ""))
		return p
	}
	a.Packages = []imagetest.Package{
		a.Packages[0],
		program(imagetest.Main, "git", "1:2.39.5-0+deb12u9", "Depends: perl:any\n"),
		scripted(program(imagetest.Security, "git", "1:2.39.5-0+deb12u10", "Depends: perl:any, libgone | libcurl (>= 7.56), libc6 (>= 2.34)\nPre-Depends: helper-abi (= 3)\n",
			imagetest.Folder("usr/share/doc/git"), imagetest.Text("usr/share/doc/git/copyright", "a licence"), imagetest.Text("usr/share/doc/git/README", "a page"),
			imagetest.File{Kind: tar.TypeLink, Name: "bin/a-git", Link: "bin/git", Mode: 0o755}, imagetest.Text("etc/git.conf", "set\n")), imagetest.Text("conffiles", "/etc/git.conf\n")),
		program(imagetest.Security, "libcurl", "7.88.1", "Multi-Arch: same\nDepends: helper\n", imagetest.Link("lib/libcurl.so", "libcurl.so.4"), imagetest.Text("lib/libcurl.so.4", "curl")),
		program(imagetest.Main, "helper", "1", "Provides: helper-abi (= 3)\n"),
		scripted(program(imagetest.Security, "perl", "5.36.0-7+deb12u1", "Pre-Depends: perl-base (= 5.36.0-7+deb12u1)\n")),
		scripted(imagetest.Package{Suite: imagetest.Security, Name: "perl-base", Version: "5.36.0-7+deb12u1", Files: []imagetest.File{imagetest.Text("lib/perl-new", "new")}}),
		program(imagetest.Main, "procps", "2:4.0.2", ""),
		program(imagetest.Updates, "procps", "9.0", ""),
		program(imagetest.Main, "tini", "0.19", ""),
		program(imagetest.Security, "tini", "0.19~rc1", ""),
		a.Packages[4],
		program(imagetest.Main, "nobody-needs", "1", ""),
	}
	files := builtImage(t, a, "worker").Files
	for name, want := range map[string]string{"git": "git 1:2.39.5-0+deb12u10", "libcurl": "libcurl 7.88.1", "helper": "helper 1", "perl": "perl 5.36.0-7+deb12u1",
		"procps": "procps 2:4.0.2", "tini": "tini 0.19", "bash": "bash"} {
		if got := files["usr/bin/"+name]; got.Text != want || got.Mode != 0o755 {
			t.Errorf("usr/bin/%s is %q with the mode %o, not %q", name, got.Text, got.Mode, want)
		}
	}
	for _, name := range []string{"usr/bin/nobody-needs", "usr/lib/perl-old", "var/lib/dpkg/info/perl-base.md5sums", "usr/share/doc/git/README"} {
		if _, ok := files[name]; ok {
			t.Errorf("the image holds %s", name)
		}
	}
	for name, want := range map[string]string{"usr/share/doc/git/copyright": "a licence", "usr/lib/perl-new": "new", "usr/lib/libcurl.so.4": "curl",
		"var/lib/dpkg/info/libcurl:amd64.list": "/.\n/lib/libcurl.so\n/lib/libcurl.so.4\n/bin/libcurl\n"} {
		if files[name].Text != want {
			t.Errorf("%s holds %q", name, files[name].Text)
		}
	}
	for name, to := range map[string]string{"bin": "usr/bin", "lib": "usr/lib", "usr/bin/a-git": "usr/bin/git", "usr/lib/libcurl.so": "libcurl.so.4",
		"usr/bin/lzma": "/etc/alternatives/lzma", "etc/alternatives/lzma": "/usr/bin/xz", "usr/bin/lzgrep": "/etc/alternatives/lzgrep", "etc/alternatives/lzgrep": "/usr/bin/xzgrep",
		"etc/ssl/certs/Two_=Root=.pem": "/usr/share/ca-certificates/mozilla/Two_(Root).crt"} {
		if files[name].Link != to {
			t.Errorf("%s leads to %q, not %q", name, files[name].Link, to)
		}
	}
	status := map[string]string{}
	for _, stanza := range strings.Split(strings.TrimSpace(files["var/lib/dpkg/status"].Text), "\n\n") {
		c := control(stanza + "\n")
		if _, twice := status[c.field("Package")]; twice || c.field("Status") != "install ok installed" {
			t.Errorf("dpkg reads\n%s", stanza)
		}
		status[c.field("Package")] = c.field("Version")
	}
	if len(status) != 11 || status["perl-base"] != "5.36.0-7+deb12u1" || status["libc6"] != "2.36-9" {
		t.Errorf("dpkg knows %v", status)
	}
	if want := "Conffiles:\n /etc/git.conf fd328e7dac414ef8cac94502a95ccb4e\n"; !strings.Contains(files["var/lib/dpkg/status"].Text, want) {
		t.Errorf("dpkg does not know the settings of git:\n%s", files["var/lib/dpkg/status"].Text)
	}
}

func TestWhatDebianDidNotSignOrTheBuildCannotInstallIsRefused(t *testing.T) {
	t.Parallel()
	altered := func(part string, change func(body []byte) []byte) func(a *imagetest.Archive) {
		return func(a *imagetest.Archive) {
			a.Alter = func(path string, body []byte) []byte {
				if strings.Contains(path, part) {
					return change(body)
				}
				return body
			}
		}
	}
	spoilt := func(body []byte) []byte { return append(body, 0) }
	for name, c := range map[string]struct {
		change func(a *imagetest.Archive)
		want   string
	}{
		"a release that was changed": {altered("bookworm-security/InRelease", func(body []byte) []byte {
			return bytes.Replace(body, []byte("Origin: Debian"), []byte("Origin: debian"), 1)
		}), "the signature of"},
		"a release that is too old":   {func(a *imagetest.Archive) { a.Until = time.Now().Add(-time.Hour) }, "was valid until"},
		"a list that was changed":     {altered("/by-hash/", spoilt), "has the digest"},
		"a package that was changed":  {altered("/pool/git_", spoilt), "has the digest"},
		"a base that was changed":     {altered("/blobs/", spoilt), "has the digest"},
		"a script that nobody knows":  {func(a *imagetest.Archive) { a.Packages[3].About = []imagetest.File{imagetest.Program("postinst", "")} }, "tini 0.19.0-1 has the script postinst"},
		"a need that nobody meets":    {func(a *imagetest.Archive) { a.Packages[1].Fields = "Depends: libc6 (>= 3)\n" }, "git 1:2.39.5-0 needs libc6 (>= 3)"},
		"a package that is not there": {func(a *imagetest.Archive) { a.Packages = a.Packages[:4] }, "no package xz-utils"},
	} {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			a := imagetest.New(t, "amd64")
			c.change(a)
			out, err := built(t, a, "server", "worker")
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Errorf("the build says %v, not %q", err, c.want)
			}
			if left, err := os.ReadDir(out); err != nil || len(left) != 0 {
				t.Errorf("the build left %v (%v)", left, err)
			}
		})
	}
}
