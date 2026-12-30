package main

import (
	"bufio"
	"context"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

type folders struct {
	Stable string `json:"stable"`
	Lazer  string `json:"lazer"`
}

func (idx localIndex) automatic() bool {
	return !idx.Disabled && idx.folders != (folders{})
}

type localIndex struct {
	Disabled bool `json:"disabled,omitempty"`
	folders
	IDs map[int]bool `json:"ids"`
}

func beatmapSetID(r io.Reader) (int, error) {
	// Reject binary lazer blobs before scanning lines (some have no newlines).
	reader := bufio.NewReader(io.LimitReader(r, 256<<10))
	header, _ := reader.Peek(24)
	if !strings.HasPrefix(strings.TrimPrefix(string(header), "\ufeff"), "osu file format v") {
		return 0, nil
	}
	s := bufio.NewScanner(reader)
	if !s.Scan() {
		return 0, s.Err()
	}
	metadata := false
	for s.Scan() {
		line := strings.TrimSpace(s.Text())
		if strings.HasPrefix(line, "[") {
			if metadata {
				break
			}
			metadata = line == "[Metadata]"
		}
		if metadata {
			key, value, ok := strings.Cut(line, ":")
			if ok && strings.TrimSpace(key) == "BeatmapSetID" {
				id, e := strconv.ParseInt(strings.TrimSpace(value), 10, 32)
				if e == nil && id > 0 {
					return int(id), nil
				}
				break
			}
		}
	}
	return 0, s.Err()
}

func (idx *localIndex) scan(ctx context.Context, path string, lazer bool) error {
	if path == "" {
		return nil
	}
	if !filepath.IsAbs(path) {
		return errors.New("请输入绝对路径")
	}
	name := "Songs"
	if lazer {
		name = "files"
	}
	if !lazer {
		path = stableSongs(path)
	} else {
		if moved := configPath(path, "storage.ini", "FullPath"); moved != "" {
			path = moved
		}
		if !strings.EqualFold(filepath.Base(path), "files") {
			path = filepath.Join(path, "files")
		}
	}
	path, e := filepath.EvalSymlinks(path)
	if e != nil || !isDir(path) {
		return errors.New("无法打开目录，请检查路径")
	}
	found := false
	err := filepath.WalkDir(path, func(file string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if !d.Type().IsRegular() {
			return nil
		}
		if lazer {
			if len(d.Name()) != 64 {
				return nil
			}
			if _, err := hex.DecodeString(d.Name()); err != nil {
				return nil
			}
		} else if !strings.EqualFold(filepath.Ext(file), ".osu") {
			return nil
		}
		found = true
		f, err := os.Open(file)
		if err != nil {
			return err
		}
		id, err := beatmapSetID(f)
		f.Close()
		if id > 0 {
			idx.IDs[id] = true
		}
		return err
	})
	if err != nil {
		return errors.New("读取谱面失败，请检查目录权限或稍后重试")
	}
	if !found {
		return errors.New("未发现谱面文件，请检查 " + name + " 目录。空库可直接清除索引")
	}
	return nil
}

func (a *App) syncLocal(w http.ResponseWriter, r *http.Request, dec *json.Decoder) {
	var paths folders
	if r.Method == "POST" && (dec.Decode(&paths) != nil || paths.Stable == "" && paths.Lazer == "") {
		http.Error(w, "请至少填写一个目录", 400)
		return
	}
	a.mu.Lock()
	if a.scanning {
		a.mu.Unlock()
		http.Error(w, "正在扫描，请稍后重试", 409)
		return
	}
	a.scanning = true
	a.mu.Unlock()
	count, err := a.updateLocal(r.Context(), paths)
	if err != nil {
		http.Error(w, err.Error(), 400)
		return
	}
	json.NewEncoder(w).Encode(count)
}

// The caller reserves the scan slot before starting a background or manual scan.
func (a *App) updateLocal(ctx context.Context, paths folders) (count int, err error) {
	defer func() {
		a.mu.Lock()
		defer a.mu.Unlock()
		a.scanning = false
		a.last = time.Now()
		a.scanError = ""
		if err != nil {
			a.scanError = err.Error() + "，已保留原索引"
		}
	}()
	idx := localIndex{folders: paths, IDs: map[int]bool{}}
	for _, source := range []struct {
		path  string
		lazer bool
	}{{idx.Stable, false}, {idx.Lazer, true}} {
		if err := idx.scan(ctx, source.path, source.lazer); err != nil {
			return 0, err
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if err := a.saveLocal(idx); err != nil {
		return 0, err
	}
	return len(idx.IDs), nil
}

// Caller holds a.mu. Refresh candidates when the source of download status changes.
func (a *App) saveLocal(idx localIndex) error {
	if save("local.json", idx) != nil {
		return errors.New("保存本地索引失败")
	}
	a.local = idx
	a.revision++
	for id, rec := range a.cache {
		rec.revision = a.revision
		a.cache[id] = rec
	}
	return nil
}
