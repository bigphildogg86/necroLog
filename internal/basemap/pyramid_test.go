package basemap

import (
	"archive/zip"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

func TestOriginalPyramidBoundsAndWorldIsolation(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pyramid.zip")
	f, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(f)
	for name, body := range map[string]string{
		"pyramid.txt":   "VERSION=1\nbounds=32 64 1056 576\nimageSize=1024 512\n",
		"0/tile3x1.png": "original tile bytes",
		"1/tile0x0.png": "coarser tile bytes",
	} {
		file, err := w.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(file, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	if err := f.Close(); err != nil {
		t.Fatal(err)
	}
	p, err := Open(path, []string{"FirstLive"})
	if err != nil {
		t.Fatal(err)
	}
	defer p.Close()
	meta := p.ForWorld("FirstLive")
	if meta == nil || meta.MaxLevel != 1 || meta.TileSize != 256 || meta.Bounds.Left != 32 ||
		meta.HasLabels || len(p.Labels("FirstLive")) != 0 || p.ForWorld("servertest") != nil {
		t.Fatalf("incorrect basemap metadata %+v", meta)
	}
	tile, err := p.Tile("FirstLive", 0, 3, 1)
	if err != nil {
		t.Fatal(err)
	}
	body, err := io.ReadAll(tile)
	tile.Close()
	if err != nil || string(body) != "original tile bytes" {
		t.Fatalf("tile %q, err %v", body, err)
	}
	for _, query := range []struct {
		world       string
		level, x, y int
	}{{"servertest", 0, 3, 1}, {"FirstLive", 1, 2, 0}, {"FirstLive", 0, -1, 0}, {"FirstLive", 4, 0, 0}} {
		if _, err := p.Tile(query.world, query.level, query.x, query.y); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("unexpected tile access for %+v: %v", query, err)
		}
	}
}

func TestPyramidLabelsAreScopedToMatchingWorld(t *testing.T) {
	path := filepath.Join(t.TempDir(), "pyramid.zip")
	const labels = `[{"name":"Test Town","x":64,"y":64,"kind":"town"}]`
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	archive := zip.NewWriter(file)
	for name, body := range map[string]string{
		"pyramid.txt":   "VERSION=1\nbounds=0 0 256 256\nimageSize=256 256\n",
		"0/tile0x0.png": "tile",
		"labels.json":   labels,
	} {
		entry, err := archive.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(entry, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := archive.Close(); err != nil {
		t.Fatal(err)
	}
	if err := file.Close(); err != nil {
		t.Fatal(err)
	}
	pyramid, err := Open(path, []string{"FirstLive"})
	if err != nil {
		t.Fatal(err)
	}
	defer pyramid.Close()
	if !pyramid.ForWorld("FirstLive").HasLabels || string(pyramid.Labels("FirstLive")) != labels ||
		len(pyramid.Labels("servertest")) != 0 {
		t.Fatal("labels should only be available to worlds mapped to this basemap")
	}
}
