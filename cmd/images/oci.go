package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"maps"
	"slices"
	"time"
)

const (
	indexType    = "application/vnd.oci.image.index.v1+json"
	manifestType = "application/vnd.oci.image.manifest.v1+json"
	configType   = "application/vnd.oci.image.config.v1+json"
	layerType    = "application/vnd.oci.image.layer.v1.tar+gzip"
)

type settings struct {
	User         string              `json:",omitempty"`
	ExposedPorts map[string]struct{} `json:",omitempty"`
	Env          []string            `json:",omitempty"`
	Entrypoint   []string            `json:",omitempty"`
	Cmd          []string            `json:",omitempty"`
	WorkingDir   string              `json:",omitempty"`
	Labels       map[string]string   `json:",omitempty"`
}

type descriptor struct {
	MediaType   string            `json:"mediaType"`
	Digest      string            `json:"digest"`
	Size        int               `json:"size"`
	Annotations map[string]string `json:"annotations,omitempty"`
}

type layer struct {
	zipped []byte
	diff   string
}

type assembled struct {
	arch, variant string
	history       []json.RawMessage
	layers        []layer
}

func digest(data []byte) string { return fmt.Sprintf("sha256:%x", sha256.Sum256(data)) }

func (a *assembled) add(t *tree, says string, at time.Time) error {
	whole, err := t.layer()
	if err != nil {
		return err
	}
	var zipped bytes.Buffer
	out := gzip.NewWriter(&zipped)
	if _, err := out.Write(whole); err != nil {
		return err
	}
	if err := out.Close(); err != nil {
		return err
	}
	entry, err := json.Marshal(map[string]string{"created": at.UTC().Format(time.RFC3339), "created_by": says})
	if err != nil {
		return err
	}
	a.layers = append(slices.Clip(a.layers), layer{zipped.Bytes(), digest(whole)})
	a.history = append(slices.Clip(a.history), entry)
	return nil
}

func (a *assembled) archive(name, tag string, at time.Time, config settings) ([]byte, error) {
	files := map[string][]byte{"oci-layout": []byte(`{"imageLayoutVersion":"1.0.0"}`)}
	blob := func(kind string, data []byte) descriptor {
		d := descriptor{MediaType: kind, Digest: digest(data), Size: len(data)}
		files[blobPath(d.Digest)] = data
		return d
	}
	var diffs, paths []string
	var layers []descriptor
	for _, l := range a.layers {
		d := blob(layerType, l.zipped)
		layers, diffs, paths = append(layers, d), append(diffs, l.diff), append(paths, blobPath(d.Digest))
	}
	var failed error
	marshal := func(value any) []byte {
		data, err := json.Marshal(value)
		if err != nil {
			failed = err
		}
		return data
	}
	described := map[string]any{"architecture": a.arch, "os": "linux", "created": at.UTC().Format(time.RFC3339), "config": config,
		"history": a.history, "rootfs": map[string]any{"type": "layers", "diff_ids": diffs}}
	if a.variant != "" {
		described["variant"] = a.variant
	}
	kept := blob(configType, marshal(described))
	top := blob(manifestType, marshal(map[string]any{"schemaVersion": 2, "mediaType": manifestType, "config": kept, "layers": layers}))
	top.Annotations = map[string]string{"io.containerd.image.name": "docker.io/library/" + name + ":" + tag, "org.opencontainers.image.ref.name": tag}
	files["index.json"] = marshal(map[string]any{"schemaVersion": 2, "mediaType": indexType, "manifests": []descriptor{top}})
	files["manifest.json"] = marshal([]map[string]any{{"Config": blobPath(kept.Digest), "RepoTags": []string{name + ":" + tag}, "Layers": paths}})
	if failed != nil {
		return nil, failed
	}

	var whole bytes.Buffer
	out := tar.NewWriter(&whole)
	for _, folder := range []string{"blobs/", "blobs/sha256/"} {
		if err := out.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: folder, Mode: 0o755, ModTime: at}); err != nil {
			return nil, err
		}
	}
	for _, path := range slices.Sorted(maps.Keys(files)) {
		if err := out.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: path, Mode: 0o644, Size: int64(len(files[path])), ModTime: at}); err != nil {
			return nil, err
		}
		if _, err := out.Write(files[path]); err != nil {
			return nil, err
		}
	}
	err := out.Close()
	return whole.Bytes(), err
}

func blobPath(digest string) string { return "blobs/sha256/" + digest[len("sha256:"):] }
