package main

import (
	"archive/tar"
	"bytes"
	"errors"
	"fmt"
	"io"
	"maps"
	"path"
	"slices"
	"strings"
	"time"
)

type file struct {
	tar.Header
	data []byte
}

type owner struct{ uid, gid int }

type tree struct {
	files   map[string]file
	changed map[string]bool
}

func newTree() *tree { return &tree{files: map[string]file{}, changed: map[string]bool{}} }

func (t *tree) copied() *tree {
	return &tree{files: maps.Clone(t.files), changed: map[string]bool{}}
}

func untar(from io.Reader) (files []file, err error) {
	read := tar.NewReader(from)
	for {
		head, err := read.Next()
		if errors.Is(err, io.EOF) {
			return files, nil
		}
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(read)
		if err != nil {
			return nil, err
		}
		files = append(files, file{*head, data})
	}
}

func (t *tree) place(name string) string {
	at, left := "", strings.Split(strings.Trim(path.Clean("/"+name), "/"), "/")
	for followed := 0; len(left) > 0; {
		next := path.Join(at, left[0])
		left = left[1:]
		if f := t.files[next]; f.Typeflag == tar.TypeSymlink && len(left) > 0 && followed < 40 {
			to := f.Linkname
			if !path.IsAbs(to) {
				to = path.Join("/", at, to)
			}
			left = append(strings.Split(strings.Trim(path.Clean(to), "/"), "/"), left...)
			at = ""
			followed++
			continue
		}
		at = next
	}
	return at
}

func (t *tree) add(f file) {
	f.Name = t.place(f.Name)
	if held, ok := t.files[f.Name]; f.Name == "" || ok && f.Typeflag == tar.TypeDir && held.Typeflag != tar.TypeReg {
		return
	}
	if f.Typeflag == tar.TypeLink {
		f.Linkname = t.place(f.Linkname)
	}
	t.folder(path.Dir("/"+f.Name), 0o755, owner{}, f.ModTime)
	t.files[f.Name] = f
	t.changed[f.Name] = true
}

func (t *tree) remove(name string) {
	name = t.place(name)
	if held, ok := t.files[name]; ok && held.Typeflag != tar.TypeDir {
		delete(t.files, name)
		t.changed[name] = true
	}
}

func (t *tree) folder(name string, mode int64, by owner, at time.Time) {
	name = t.place(name)
	if _, ok := t.files[name]; ok || name == "" {
		return
	}
	t.folder(path.Dir("/"+name), 0o755, by, at)
	t.add(file{Header: tar.Header{Typeflag: tar.TypeDir, Name: name, Mode: mode, Uid: by.uid, Gid: by.gid, ModTime: at}})
}

func (t *tree) write(name string, data []byte, mode int64, by owner, at time.Time) {
	t.folder(path.Dir(path.Clean("/"+name)), 0o755, by, at)
	t.add(file{tar.Header{Typeflag: tar.TypeReg, Name: name, Mode: mode, Uid: by.uid, Gid: by.gid, ModTime: at}, data})
}

func (t *tree) link(name, to string, at time.Time) {
	t.add(file{Header: tar.Header{Typeflag: tar.TypeSymlink, Name: name, Linkname: to, Mode: 0o777, ModTime: at}})
}

func (t *tree) rewrite(name string, change func(text string) string, at time.Time) error {
	held, ok := t.files[t.place(name)]
	if !ok {
		return fmt.Errorf("the base holds no %s", name)
	}
	held.data, held.ModTime = []byte(change(string(held.data))), at
	t.add(held)
	return nil
}

func (t *tree) enter(a account, at time.Time) error {
	for name, line := range map[string]string{
		"/etc/passwd":  fmt.Sprintf("%s:x:%d:%d::%s:%s\n", a.Name, a.ID, a.ID, a.Home, a.Shell),
		"/etc/group":   fmt.Sprintf("%s:x:%d:\n", a.Name, a.ID),
		"/etc/shadow":  fmt.Sprintf("%s:!:%d:0:99999:7:::\n", a.Name, at.Unix()/86400),
		"/etc/gshadow": a.Name + ":!::\n",
		"/etc/subuid":  a.Name + ":100000:65536\n",
		"/etc/subgid":  a.Name + ":100000:65536\n",
	} {
		if err := t.rewrite(name, func(text string) string { return text + line }, at); err != nil {
			return err
		}
	}
	t.folder(path.Dir(path.Clean("/"+a.Home)), 0o755, owner{}, at)
	t.folder(a.Home, 0o755, owner{a.ID, a.ID}, at)
	for name, f := range maps.Clone(t.files) {
		if inner, ok := strings.CutPrefix(name, "etc/skel/"); ok {
			f.Name, f.Uid, f.Gid = path.Join(a.Home, inner), a.ID, a.ID
			t.add(f)
		}
	}
	return nil
}

func (t *tree) layer() ([]byte, error) {
	written := map[string]bool{}
	for name := range t.changed {
		written[name] = true
		for up := path.Dir(name); up != "."; up = path.Dir(up) {
			written[up] = true
		}
	}
	var whole bytes.Buffer
	out := tar.NewWriter(&whole)
	var links []string
	put := func(name string) error {
		f, ok := t.files[name]
		if !ok {
			return out.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: path.Join(path.Dir(name), ".wh."+path.Base(name))})
		}
		head := tar.Header{Typeflag: f.Typeflag, Name: f.Name, Linkname: f.Linkname, Size: int64(len(f.data)), Mode: f.Mode,
			Uid: f.Uid, Gid: f.Gid, ModTime: f.ModTime, Devmajor: f.Devmajor, Devminor: f.Devminor}
		if f.Typeflag == tar.TypeDir {
			head.Name += "/"
		}
		if err := out.WriteHeader(&head); err != nil {
			return err
		}
		_, err := out.Write(f.data)
		return err
	}
	for _, name := range slices.Sorted(maps.Keys(written)) {
		if t.files[name].Typeflag == tar.TypeLink {
			links = append(links, name)
			continue
		}
		if err := put(name); err != nil {
			return nil, err
		}
	}
	for _, name := range links {
		to := t.files[name].Linkname
		if _, ok := t.files[to]; !ok {
			return nil, fmt.Errorf("%s is linked to %s, which is not there", name, to)
		}
		if err := put(name); err != nil {
			return nil, err
		}
	}
	t.changed = map[string]bool{}
	err := out.Close()
	return whole.Bytes(), err
}
