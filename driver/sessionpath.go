package driver

import (
	"os"
	"path/filepath"
	"runtime"
)

// SessionPATH is the PATH a session (or a doctor probe) runs with: the
// directory that makes "satelle" this driver's binary bin, then path. When
// bin is itself named satelle that is its own directory. A release installed
// beside Satelle 1.x is named satelle-2 (scripts/install.sh) and shares its
// directory with the 1.x satelle, so that directory would put 1.x first: the
// session then gets runtime/bin under the control repository's .satelle,
// holding a satelle link to bin, and a session, hook or gate that runs plain
// satelle runs this driver's binary. If the link cannot be made, bin's own
// directory stands in (SATELLE_BIN still names bin).
func SessionPATH(control, bin, path string) string {
	dir := filepath.Dir(bin)
	if name := filepath.Base(bin); name != "satelle" && name != "satelle.exe" && control != "" && runtime.GOOS != "windows" {
		if link, err := satelleLink(filepath.Join(control, ".satelle", "runtime", "bin"), bin); err == nil {
			dir = link
		}
	}
	if path == "" {
		return dir
	}
	return dir + string(os.PathListSeparator) + path
}

// satelleLink makes dir/satelle a symbolic link to bin, replacing a link to
// anything else, and returns dir.
func satelleLink(dir, bin string) (string, error) {
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	link := filepath.Join(dir, "satelle")
	if got, err := os.Readlink(link); err == nil && got == bin {
		return dir, nil
	}
	tmp, err := os.MkdirTemp(dir, ".link-")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(tmp)
	if err := os.Symlink(bin, filepath.Join(tmp, "satelle")); err != nil {
		return "", err
	}
	if err := os.Rename(filepath.Join(tmp, "satelle"), link); err != nil {
		return "", err
	}
	return dir, nil
}
