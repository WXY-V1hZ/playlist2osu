package main

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"
)

func TestMirrorSearch(t *testing.T) {
	old := client
	defer func() { client = old }()
	code := 200
	data := `[{"SetID":42,"Title":"Test","Artist":"Artist","Creator":"Mapper","RankedStatus":4,"ChildrenBeatmaps":[{"Mode":0,"Playcount":17},{"Mode":3,"TotalLength":123,"DifficultyRating":4.5,"Playcount":5}]}]`
	client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "osu.direct" || r.URL.Path != "/api/search" || r.URL.Query().Get("q") != "Test Artist" || r.URL.Query().Get("mode") != "3" || r.Method != "GET" || r.Header.Get("Authorization") != "" || strings.Contains(r.URL.String(), "private") {
			t.Errorf("unexpected mirror request: %s", r.URL)
		}
		return &http.Response{StatusCode: code, Header: http.Header{"Retry-After": {"12"}}, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	api := &API{searchSettings: searchSettings{Source: sourceMirror, Credentials: Credentials{ID: "9", Secret: "private"}}, token: "private", expires: time.Now().Add(time.Hour)}
	search := func() ([]Set, error) { return api.search(context.Background(), "Test Artist", "mania") }
	sets, err := search()
	if err != nil || len(sets) != 1 {
		t.Fatal(sets, err)
	}
	s := sets[0]
	if s.ID != 42 || s.Creator != "Mapper" || s.Status != "loved" || s.Plays != 22 || len(s.Maps) != 1 || s.Maps[0] != (Map{"mania", 123, 4.5}) {
		t.Fatal(s)
	}
	data = "[]"
	if sets, err = search(); err != nil || len(sets) != 0 {
		t.Fatal(sets, err)
	}
	data = "null"
	if _, err = search(); err == nil {
		t.Fatal("unexpected response treated as no matches")
	}
	code = 429
	if _, err = search(); err != (remoteError{429, 12 * time.Second}) {
		t.Fatal(err)
	}
}

func TestSearchSourceSwitch(t *testing.T) {
	t.Chdir(t.TempDir())
	load := func() *App {
		a, err := initApp()
		if err != nil {
			t.Fatal(err)
		}
		a.origin = "http://localhost"
		return a
	}
	a := load()
	change := func(method, path, value string, want int) {
		t.Helper()
		body, _ := json.Marshal(value)
		r := httptest.NewRequest(method, a.origin+path, strings.NewReader(string(body)))
		r.Header.Set("Origin", a.origin)
		w := httptest.NewRecorder()
		a.handle(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: %d", path, value, w.Code)
		}
	}
	if a.api.Source != sourceMirror {
		t.Fatal("new install requires credentials")
	}
	change("PUT", "/source", "official", 401)
	change("PUT", "/source", "invalid", 400)
	if err := a.saveRecord(Record{ID: 7}); err != nil {
		t.Fatal(err)
	}
	if err := save("settings.json", Credentials{ID: "123", Secret: "private"}); err != nil {
		t.Fatal(err)
	}
	a = load()
	if a.api.Source != sourceOfficial || a.cache[7].ID != 7 {
		t.Fatal("legacy config or mirror cache")
	}
	if err := a.saveRecord(Record{ID: 8}); err != nil {
		t.Fatal(err)
	}
	a.job = &Job{}
	change("PUT", "/source", "mirror", 409)
	a.job = nil
	change("PUT", "/source", "mirror", 200)
	a = load()
	if a.api.Source != sourceMirror || a.api.Secret != "private" || len(a.cache) != 2 || a.cache[7].ID != 7 {
		t.Fatal("mirror restore")
	}
	change("PUT", "/source", "official", 200)
	if len(a.cache) != 2 || a.cache[8].ID != 8 {
		t.Fatal("official cache lost")
	}
	change("DELETE", "/cache", "", 200)
	change("DELETE", "/settings", "", 200)
	a = load()
	if a.api.Secret != "" || a.api.Source != sourceMirror || len(a.cache) != 0 {
		t.Fatal("clear settings/cache")
	}
}

func TestAnonymousJob(t *testing.T) {
	t.Chdir(t.TempDir())
	a, err := initApp()
	if err != nil {
		t.Fatal(err)
	}
	old := client
	defer func() { client = old }()
	client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		if r.URL.Host != "osu.direct" || r.URL.Query().Get("q") != "Title Artist" {
			t.Errorf("unexpected query %s", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`[{"SetID":7,"Title":"Title","Artist":"Artist","ChildrenBeatmaps":[{"Mode":0}]}]`))}, nil
	})}
	a.list = Playlist{Raw: "1", Scope: modes, Songs: []Song{{ID: 1, Title: "Title", Artists: []string{"Artist"}}}}
	a.origin = "http://localhost"
	req := httptest.NewRequest("POST", a.origin+"/start?id=1", strings.NewReader(`{"scope":["osu","taiko","fruits","mania"]}`))
	req.Header.Set("Origin", a.origin)
	w := httptest.NewRecorder()
	a.handle(w, req)
	if w.Code != 200 {
		t.Fatal(w.Code)
	}
	deadline := time.Now().Add(3 * time.Second)
	for {
		a.mu.Lock()
		done := a.job == nil
		a.mu.Unlock()
		if done {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("job timed out")
		}
		time.Sleep(time.Millisecond)
	}
	if len(a.cache[1].Sets) != 1 || a.cache[1].Sets[0].ID != 7 {
		t.Fatal(a.status)
	}
}

func TestSharedCacheRetriesOnlyMisses(t *testing.T) {
	t.Chdir(t.TempDir())
	a, err := initApp()
	if err != nil {
		t.Fatal(err)
	}
	songs := []Song{{ID: 1, Title: "Found", Artists: []string{"Artist"}}, {ID: 2, Title: "Missing", Artists: []string{"Artist"}}}
	if err := a.selectList(Playlist{Raw: "1", Scope: modes, Songs: songs}); err != nil {
		t.Fatal(err)
	}
	hit := Set{ID: 21, Titles: []string{"Found"}, Artists: []string{"Artist"}, Maps: []Map{{Mode: "osu"}}}
	for _, r := range []Record{{ID: 1, Covered: modes, Sets: []Set{hit}}, {ID: 2, Covered: modes}} {
		if err := a.saveRecord(r); err != nil {
			t.Fatal(err)
		}
	}
	old := client
	defer func() { client = old }()
	calls := 0
	client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		calls++
		if r.URL.Host != "osu.direct" || r.URL.Query().Get("q") != "Missing Artist" {
			t.Errorf("unexpected search: %v", r.URL)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`[{"SetID":22,"Title":"Missing","Artist":"Artist","ChildrenBeatmaps":[{"Mode":3}]}]`))}, nil
	})}
	run := func() {
		ctx, cancel := context.WithCancel(context.Background())
		a.job = &Job{ctx: ctx, cancel: cancel, api: a.api, calls: map[string]*query{}}
		a.job.run(a, "1", modes, false, 0)
	}
	run()
	if calls != 1 || len(a.cache[2].Sets) != 1 || a.cache[1].Sets[0].ID != 21 {
		t.Fatal(calls, a.cache)
	}
	if err := save("settings.json", Credentials{ID: "123", Secret: "test"}); err != nil {
		t.Fatal(err)
	}
	a, err = initApp()
	if err != nil {
		t.Fatal(err)
	}
	run()
	if calls != 1 || a.cache[2].Sets[0].ID != 22 {
		t.Fatal("hit not shared after restart")
	}
}

func TestLegacyCacheMerge(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := os.Mkdir("mirror-cache", 0700); err != nil {
		t.Fatal(err)
	}
	a, err := initApp()
	if err != nil {
		t.Fatal(err)
	}
	if err := a.saveRecord(Record{ID: 1, Covered: []string{"osu"}, Sets: []Set{{ID: 9, Maps: []Map{{Mode: "osu", Stars: 3}}}}}); err != nil {
		t.Fatal(err)
	}
	legacy := Record{ID: 1, Covered: modes, Sets: []Set{{ID: 9, Maps: []Map{{Mode: "osu", Stars: 4}, {Mode: "mania"}, {Mode: "mania"}}}, {ID: 10, Maps: []Map{{Mode: "osu"}}}}}
	if err := save("mirror-cache/1.json", legacy); err != nil {
		t.Fatal(err)
	}
	a.loadCache()
	r := a.cache[1]
	if len(r.Sets) != 2 || len(r.Sets[0].Maps) != 3 || r.Sets[0].Maps[0].Stars != 3 || len(missing(r, modes, 0, sourceOfficial)) > 0 {
		t.Fatal(r)
	}
	scope := []string{"taiko"}
	if len(missing(r, scope, 0, sourceMirror)) != 0 || len(missing(r, scope, 0, sourceOfficial)) != 1 {
		t.Fatal("misses should be source-specific")
	}
	r.Sets = nil
	r.Sources["osu"] = sourceOfficial
	if err := a.saveRecord(r); err != nil {
		t.Fatal(err)
	}
	a.loadCache()
	if len(a.cache[1].Sets) != 0 {
		t.Fatal("stale results resurrected after recheck")
	}
}

func TestRejectedHitAfterSwitch(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := save("settings.json", Credentials{ID: "123", Secret: "test"}); err != nil {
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
	songs := []Song{{ID: 1, Title: "Rejected", Artists: []string{"Artist"}}, {ID: 2, Title: "Accepted", Artists: []string{"Artist"}}}
	if err := a.selectList(Playlist{Raw: "1", Scope: modes, Songs: songs}); err != nil {
		t.Fatal(err)
	}
	for _, song := range songs {
		hit := Set{ID: int(song.ID), Titles: []string{song.Title}, Artists: song.Artists, Maps: []Map{{Mode: "osu"}}}
		if err := a.saveRecord(Record{ID: song.ID, Covered: modes, Sets: []Set{hit}}); err != nil {
			t.Fatal(err)
		}
	}
	change := func(method, path, value string) {
		t.Helper()
		r := httptest.NewRequest(method, a.origin+path, strings.NewReader(value))
		r.Header.Set("Origin", a.origin)
		w := httptest.NewRecorder()
		a.handle(w, r)
		if w.Code != 200 {
			t.Fatal(path, w.Code)
		}
	}
	change("PUT", "/source", `"mirror"`)
	if len(a.pendingModes(1, a.list)) != 0 {
		t.Fatal("ordinary hit scheduled")
	}
	change("PUT", "/mark?id=1", `"wrong"`)
	if len(a.pendingModes(1, a.list)) != 1 {
		t.Fatal("rejected hit not scheduled")
	}
	change("DELETE", "/mark?id=1", "")
	if len(a.pendingModes(1, a.list)) != 0 {
		t.Fatal("unmarked hit still scheduled")
	}
	change("PUT", "/mark?id=1", `"wrong"`)
	// The cached hit originally came from official, but was rejected on mirror.
	change("PUT", "/source", `"official"`)
	a = load()
	if len(a.pendingModes(1, a.list)) != 1 || len(a.pendingModes(2, a.list)) != 0 {
		t.Fatal("wrong pending set after restart")
	}
	old := client
	defer func() { client = old }()
	calls := 0
	client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		data := `{"access_token":"token","expires_in":3600}`
		if r.URL.Path != "/oauth/token" {
			calls++
			if !strings.Contains(r.URL.Query().Get("q"), "Rejected") {
				t.Errorf("unexpected search %s", r.URL)
			}
			data = `{"beatmapsets":[{"id":42,"title":"Rejected","artist":"Artist","beatmaps":[{"mode":"osu"}]}]}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	for range 2 {
		ctx, cancel := context.WithCancel(context.Background())
		a.job = &Job{ctx: ctx, cancel: cancel, api: a.api, calls: map[string]*query{}}
		a.job.run(a, "1", modes, false, 0)
	}
	change("PUT", "/source", `"official"`)
	a = load()
	if calls != 1 || len(a.pendingModes(1, a.list)) != 0 || a.marks["1"] != "wrong" || len(a.cache[1].Sets) != 1 || a.cache[1].Sets[0].ID != 42 {
		t.Fatal(calls, a.cache[1])
	}
	change("PUT", "/source", `"mirror"`)
	if len(a.pendingModes(1, a.list)) != 1 {
		t.Fatal("second switch skipped rejected song")
	}
}
