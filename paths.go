package main

import (
	"bufio"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"time"
)

func configPath(root, file, key string) string {
	f, err := os.Open(filepath.Join(root, file))
	if err != nil {
		return ""
	}
	defer f.Close()
	s := bufio.NewScanner(io.LimitReader(f, 1<<20))
	for s.Scan() {
		k, v, ok := strings.Cut(strings.TrimPrefix(s.Text(), "\ufeff"), "=")
		if ok && strings.EqualFold(strings.TrimSpace(k), key) {
			v = strings.Trim(strings.TrimSpace(v), `"`)
			if v == "" || filepath.IsAbs(v) {
				return v
			}
			return filepath.Join(root, v)
		}
	}
	return ""
}

func isDir(path string) bool {
	d, e := os.Stat(path)
	return e == nil && d.IsDir()
}

func stableSongs(root string) string {
	entries, _ := os.ReadDir(root)
	var latest time.Time
	var path string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasPrefix(name, "osu!.") || !strings.HasSuffix(name, ".cfg") {
			continue
		}
		if info, e := entry.Info(); e == nil && info.ModTime().After(latest) {
			if v := configPath(root, name, "BeatmapDirectory"); v != "" {
				path, latest = v, info.ModTime()
			}
		}
	}
	if path != "" {
		return path
	}
	if songs := filepath.Join(root, "Songs"); isDir(songs) {
		return songs
	}
	return root
}

func detectFolders() folders {
	home, _ := os.UserHomeDir()
	var stable, lazer []string
	switch runtime.GOOS {
	case "windows":
		stable = []string{filepath.Join(os.Getenv("LOCALAPPDATA"), "osu!"), filepath.Join(os.Getenv("ProgramFiles(x86)"), "osu!")}
		lazer = []string{filepath.Join(os.Getenv("APPDATA"), "osu")}
	case "darwin":
		lazer = []string{filepath.Join(home, "Library/Application Support/osu")}
		stable = []string{"/Applications/osu!.app/Contents/Resources/drive_c/osu!", filepath.Join(home, "Applications/osu!.app/Contents/Resources/drive_c/osu!")}
	default:
		lazer = []string{filepath.Join(os.Getenv("XDG_DATA_HOME"), "osu"), filepath.Join(home, ".local/share/osu"), filepath.Join(home, ".var/app/sh.ppy.osu/data/osu")}
	}
	prefix := os.Getenv("WINEPREFIX")
	if prefix == "" {
		prefix = filepath.Join(home, ".wine")
	}
	if runtime.GOOS != "windows" {
		stable = append(stable, filepath.Join(prefix, "drive_c/users", os.Getenv("USER"), "AppData/Local/osu!"), filepath.Join(prefix, "drive_c/osu!"))
	}
	var out folders
	for _, p := range append(stable, filepath.Join(home, "osu!")) {
		if !filepath.IsAbs(p) || !isDir(p) {
			continue
		}
		if songs := stableSongs(p); songs != p && isDir(songs) {
			out.Stable = p
			break
		}
	}
	for _, p := range lazer {
		if !filepath.IsAbs(p) {
			continue
		}
		if moved := configPath(p, "storage.ini", "FullPath"); moved != "" {
			p = moved
		}
		if isDir(filepath.Join(p, "files")) {
			out.Lazer = p
			break
		}
	}
	return out
}
