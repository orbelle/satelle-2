package imagetest

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path"
	"strings"
	"testing"
)

type Image struct {
	Digest, Tag string
	Config      struct {
		User         string
		ExposedPorts map[string]struct{}
		Env          []string
		Entrypoint   []string
		Cmd          []string
		WorkingDir   string
		Labels       map[string]string
	}
	Files map[string]File
}

func untar(t testing.TB, from io.Reader) (files []File) {
	t.Helper()
	for read := tar.NewReader(from); ; {
		head, err := read.Next()
		if errors.Is(err, io.EOF) {
			return files
		}
		if err != nil {
			t.Fatal(err)
		}
		text, err := io.ReadAll(read)
		if err != nil {
			t.Fatal(err)
		}
		files = append(files, File{head.Typeflag, strings.TrimSuffix(head.Name, "/"), head.Linkname, head.Mode, head.Uid, head.Gid, string(text)})
	}
}

func Read(t testing.TB, archive string) (image Image) {
	t.Helper()
	whole, err := os.ReadFile(archive)
	if err != nil {
		t.Fatal(err)
	}
	held := map[string]string{}
	folders := map[string]bool{".": true}
	for _, f := range untar(t, bytes.NewReader(whole)) {
		if !folders[path.Dir(f.Name)] {
			t.Fatalf("%s holds %s and no entry for its folder before it, so only root could unpack it with skopeo", archive, f.Name)
		}
		if f.Kind == tar.TypeDir {
			folders[f.Name] = true
		}
		held[f.Name] = f.Text
		if named, ok := strings.CutPrefix(f.Name, "blobs/sha256/"); ok && named != sum([]byte(f.Text)) {
			t.Fatalf("%s holds the blob %s, whose sha256 is %s", archive, named, sum([]byte(f.Text)))
		}
	}
	read := func(name string, into any) {
		t.Helper()
		if err := json.Unmarshal([]byte(held[name]), into); err != nil {
			t.Fatalf("%s of %s: %v", name, archive, err)
		}
	}
	blob := func(digest string) string { return "blobs/sha256/" + strings.TrimPrefix(digest, "sha256:") }
	var layout struct{ ImageLayoutVersion string }
	read("oci-layout", &layout)
	var index struct{ Manifests []struct{ Digest string } }
	read("index.json", &index)
	var manifest struct {
		Config struct{ Digest string }
		Layers []struct{ Digest string }
	}
	var config struct {
		Config json.RawMessage
		Rootfs struct {
			DiffIDs []string `json:"diff_ids"`
		}
	}
	var docker []struct {
		Config           string
		RepoTags, Layers []string
	}
	read("manifest.json", &docker)
	if layout.ImageLayoutVersion != "1.0.0" || len(index.Manifests) != 1 || len(docker) != 1 || len(docker[0].RepoTags) != 1 {
		t.Fatalf("%s is no OCI archive of one image: %+v %+v %+v", archive, layout, index, docker)
	}
	image.Digest, image.Tag = index.Manifests[0].Digest, docker[0].RepoTags[0]
	read(blob(image.Digest), &manifest)
	read(blob(manifest.Config.Digest), &config)
	if err := json.Unmarshal(config.Config, &image.Config); err != nil {
		t.Fatal(err)
	}
	if len(config.Rootfs.DiffIDs) != len(manifest.Layers) || docker[0].Config != blob(manifest.Config.Digest) || len(docker[0].Layers) != len(manifest.Layers) {
		t.Fatalf("%s names different layers: %+v %+v %+v", archive, config.Rootfs, manifest, docker)
	}
	image.Files = map[string]File{}
	for i, l := range manifest.Layers {
		unzip, err := gzip.NewReader(strings.NewReader(held[blob(l.Digest)]))
		if err != nil {
			t.Fatal(err)
		}
		layer, err := io.ReadAll(unzip)
		if err != nil {
			t.Fatal(err)
		}
		if config.Rootfs.DiffIDs[i] != "sha256:"+sum(layer) || docker[0].Layers[i] != blob(l.Digest) {
			t.Fatalf("%s names the layer %d as %s and %s", archive, i, config.Rootfs.DiffIDs[i], docker[0].Layers[i])
		}
		for _, f := range untar(t, bytes.NewReader(layer)) {
			if gone, ok := strings.CutPrefix(path.Base(f.Name), ".wh."); ok {
				delete(image.Files, path.Join(path.Dir(f.Name), gone))
				continue
			}
			image.Files[f.Name] = f
		}
	}
	return image
}
