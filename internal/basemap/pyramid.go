// Package basemap reads original, operator-provided game map tiles in place.
package basemap

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"strconv"
	"strings"
)

const tileSize = 256

type Bounds struct {
	Left   int `json:"left"`
	Top    int `json:"top"`
	Right  int `json:"right"`
	Bottom int `json:"bottom"`
}

type Metadata struct {
	Bounds    Bounds `json:"bounds"`
	MaxLevel  int    `json:"max_level"`
	TileSize  int    `json:"tile_size"`
	HasLabels bool  `json:"has_labels,omitempty"`
}

type Pyramid struct {
	archive *zip.ReadCloser
	meta    Metadata
	worlds  map[string]bool
	labels  json.RawMessage
}

func Open(path string, ids []string) (*Pyramid, error) {
	if path == "" {
		return nil, nil
	}
	if len(ids) == 0 {
		return nil, errors.New("PZ_BASEMAP_WORLDS must name the worlds that use this map")
	}
	archive, err := zip.OpenReader(path)
	if err != nil {
		return nil, err
	}
	meta, err := metadata(archive)
	if err != nil {
		archive.Close()
		return nil, err
	}
	labels, err := readLabels(archive)
	if err != nil {
		archive.Close()
		return nil, err
	}
	meta.HasLabels = len(labels) != 0
	worlds := make(map[string]bool, len(ids))
	for _, id := range ids {
		worlds[id] = true
	}
	return &Pyramid{archive: archive, meta: meta, worlds: worlds, labels: labels}, nil
}

func readLabels(archive *zip.ReadCloser) (json.RawMessage, error) {
	file, err := archive.Open("labels.json")
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	defer file.Close()
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(file, limit+1))
	if err != nil {
		return nil, err
	}
	if len(data) > limit || !json.Valid(data) || !strings.HasPrefix(strings.TrimSpace(string(data)), "[") {
		return nil, errors.New("invalid basemap labels.json")
	}
	return data, nil
}

func (p *Pyramid) Labels(world string) json.RawMessage {
	if p == nil || !p.worlds[world] {
		return nil
	}
	return p.labels
}

func metadata(archive *zip.ReadCloser) (Metadata, error) {
	file, err := archive.Open("pyramid.txt")
	if err != nil {
		return Metadata{}, err
	}
	defer file.Close()
	data, err := io.ReadAll(io.LimitReader(file, 2049))
	if err != nil {
		return Metadata{}, err
	}
	var meta Metadata
	var width, height int
	version := ""
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		key, value, _ := strings.Cut(strings.TrimSpace(line), "=")
		switch key {
		case "VERSION":
			version = value
		case "bounds":
			_, err = fmt.Sscan(value, &meta.Bounds.Left, &meta.Bounds.Top, &meta.Bounds.Right, &meta.Bounds.Bottom)
		case "imageSize":
			_, err = fmt.Sscan(value, &width, &height)
		}
		if err != nil {
			return Metadata{}, err
		}
	}
	if len(data) > 2048 || version != "1" || width <= 0 || height <= 0 ||
		width != meta.Bounds.Right-meta.Bounds.Left || height != meta.Bounds.Bottom-meta.Bounds.Top {
		return Metadata{}, errors.New("unsupported tile pyramid dimensions")
	}
	meta.TileSize = tileSize
	meta.MaxLevel = -1
	for _, tile := range archive.File {
		dir, name, _ := strings.Cut(tile.Name, "/")
		level, err := strconv.Atoi(dir)
		if err == nil && level >= 0 && level <= 12 && strings.HasPrefix(name, "tile") && strings.HasSuffix(name, ".png") {
			meta.MaxLevel = max(meta.MaxLevel, level)
		}
	}
	if meta.MaxLevel < 0 {
		return Metadata{}, errors.New("no PNG tiles in pyramid")
	}
	return meta, nil
}

func (p *Pyramid) Close() error { return p.archive.Close() }

func (p *Pyramid) ForWorld(world string) *Metadata {
	if p == nil || !p.worlds[world] {
		return nil
	}
	value := p.meta
	return &value
}

func (p *Pyramid) Tile(world string, level, x, y int) (fs.File, error) {
	meta := p.ForWorld(world)
	if meta == nil || level < 0 || level > meta.MaxLevel || x < 0 || y < 0 {
		return nil, fs.ErrNotExist
	}
	step := tileSize << level
	if x > (meta.Bounds.Right-meta.Bounds.Left-1)/step || y > (meta.Bounds.Bottom-meta.Bounds.Top-1)/step {
		return nil, fs.ErrNotExist
	}
	f, err := p.archive.Open(fmt.Sprintf("%d/tile%dx%d.png", level, x, y))
	if err != nil {
		return nil, err
	}
	info, err := f.Stat()
	if err != nil || !info.Mode().IsRegular() || info.Size() > 1<<20 {
		f.Close()
		return nil, fs.ErrNotExist
	}
	return f, nil
}
