package main

import (
	"encoding/json"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLocalIndex(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	put := func(name, content string) {
		t.Helper()
		if err := os.MkdirAll(filepath.Dir(name), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(name, []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	const header = "\ufeffosu file format v14\r\n[General]\r\n[Metadata]\r\nBeatmapSetID: "
	put("stable/osu!.user.cfg", "BeatmapDirectory = \"Custom Songs\"")
	put("stable/Songs/ignored.osu", header+"777")
	put("stable/Custom Songs/set/easy.osu", header+"42")
	put("stable/Custom Songs/set/hard.osu", header+"42")
	put("stable/Custom Songs/offline.osu", header+"-1")
	put("lazer/storage.ini", "FullPath = "+filepath.Join(root, "moved"))
	put("moved/files/a/ab/ab"+strings.Repeat("a", 62), header+"81")
	put("moved/files/a/ab/ab"+strings.Repeat("b", 62), strings.Repeat("\x00", 100000))
	put("moved/files/a/ab/ab"+strings.Repeat("c", 62), header+"42")
	a, err := initApp()
	if err != nil {
		t.Fatal(err)
	}
	a.origin = "http://localhost"
	a.marks["123"] = "skip"
	a.cache[123] = Record{ID: 123}
	request := func(method string, f folders, want int) {
		t.Helper()
		body, _ := json.Marshal(f)
		r := httptest.NewRequest(method, a.origin+"/local", strings.NewReader(string(body)))
		r.Header.Set("Origin", a.origin)
		w := httptest.NewRecorder()
		a.handle(w, r)
		if w.Code != want {
			t.Fatalf("%d %s", w.Code, w.Body.String())
		}
	}
	paths := folders{filepath.Join(root, "stable"), filepath.Join(root, "lazer")}
	request("POST", paths, 200)
	if len(a.local.IDs) != 2 || !a.local.IDs[42] || !a.local.IDs[81] || a.cache[123].revision == 0 {
		t.Fatal(a.local)
	}
	request("POST", folders{paths.Stable, filepath.Join(root, "missing")}, 400)
	restored, err := initApp()
	if err != nil || len(restored.local.IDs) != 2 || restored.local.folders != paths || len(a.local.IDs) != 2 {
		t.Fatal(err)
	}
	request("POST", folders{Stable: paths.Stable}, 200)
	if len(a.local.IDs) != 1 || !a.local.IDs[42] {
		t.Fatal(a.local)
	}
	request("DELETE", folders{}, 200)
	if len(a.local.IDs) != 0 || len(a.marks) != 1 || a.marks["123"] != "skip" {
		t.Fatal(a.local, a.marks)
	}
}

func TestSongMarks(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := save("downloaded.json", []int64{1, 2}); err != nil {
		t.Fatal(err)
	}
	if err := save("feedback.json", map[string]bool{"ignore:3": true, "skip:1": true, "wrong:2:5": true}); err != nil {
		t.Fatal(err)
	}
	a, err := initApp()
	if err != nil {
		t.Fatal(err)
	}
	if len(a.marks) != 1 || a.marks["3"] != "skip" {
		t.Fatal(a.marks)
	}
	a.origin = "http://localhost"
	change := func(method, id, value string, want int) {
		t.Helper()
		body, _ := json.Marshal(value)
		r := httptest.NewRequest(method, a.origin+"/mark?id="+id, strings.NewReader(string(body)))
		r.Header.Set("Origin", a.origin)
		w := httptest.NewRecorder()
		a.handle(w, r)
		if w.Code != want {
			t.Fatalf("%s %d", id, w.Code)
		}
	}
	change("PUT", "1", "skip", 200)
	change("PUT", "1", "wrong", 200)
	change("PUT", "1", "bad", 400)
	change("PUT", "1:2", "download", 400)
	change("PUT", "4", "none", 400)
	change("PUT", "4", "download", 200)
	change("PUT", "2", "skip", 200)
	change("DELETE", "2", "", 200)
	if err := a.clearCache(); err != nil {
		t.Fatal(err)
	}
	b, err := initApp()
	if err != nil {
		t.Fatal(err)
	}
	if len(b.marks) != 3 || b.marks["4"] != "download" || b.marks["1"] != "wrong" || b.marks["3"] != "skip" {
		t.Fatal(b.marks)
	}
}

func TestLegacyDownloadOverride(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := save("song-marks.json", map[string]string{"1": "download", "2": "none", "3": "wrong"}); err != nil {
		t.Fatal(err)
	}
	a, err := initApp()
	if err != nil {
		t.Fatal(err)
	}
	if len(a.marks) != 2 || a.marks["1"] != "download" || a.marks["3"] != "wrong" {
		t.Fatal(a.marks)
	}
}

func TestDownloadModeSwitch(t *testing.T) {
	root := t.TempDir()
	t.Chdir(root)
	if err := os.WriteFile("sample.osu", []byte("osu file format v14\n[Metadata]\nBeatmapSetID:123\n"), 0600); err != nil {
		t.Fatal(err)
	}
	load := func() *App {
		a, err := initApp()
		if err != nil {
			t.Fatal(err)
		}
		a.origin = "http://localhost"
		return a
	}
	a := load()
	request := func(method, path string, body any, want int) {
		t.Helper()
		data, _ := json.Marshal(body)
		r := httptest.NewRequest(method, a.origin+path, strings.NewReader(string(data)))
		r.Header.Set("Origin", a.origin)
		w := httptest.NewRecorder()
		a.handle(w, r)
		if w.Code != want {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body.String())
		}
	}
	if a.local.automatic() {
		t.Fatal("fresh installation should be manual")
	}
	request("PUT", "/mark?id=7", "download", 200)
	request("POST", "/local", folders{Stable: root}, 200)
	a = load()
	if !a.local.automatic() || !a.local.IDs[123] {
		t.Fatal(a.local)
	}
	request("PUT", "/mark?id=8", "download", 400)
	request("PUT", "/mark?id=9", "wrong", 200)
	request("PUT", "/manual", nil, 200)
	a = load()
	if a.local.automatic() || a.local.Stable != root || !a.local.IDs[123] || a.marks["7"] != "download" || a.marks["9"] != "wrong" {
		t.Fatal(a.local, a.marks)
	}
	request("PUT", "/mark?id=8", "download", 200)
	request("POST", "/local", folders{Stable: filepath.Join(root, "missing")}, 400)
	if load().local.automatic() {
		t.Fatal("failed scan changed mode")
	}
	request("POST", "/local", a.local.folders, 200)
	if !load().local.automatic() {
		t.Fatal("automatic mode not restored")
	}
}
