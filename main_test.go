package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"slices"
	"strings"
	"sync/atomic"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPortable(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := save("settings.json", Credentials{ID: "123", Secret: "test"}); err != nil {
		t.Fatal(err)
	}
	var calls, auth atomic.Int32
	old := client
	defer func() { client = old }()
	client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		var data string
		switch r.URL.Path {
		case "/oauth/token":
			auth.Add(1)
			data = `{"access_token":"temporary","expires_in":3600}`
		case "/api/v2/beatmapsets/search":
			calls.Add(1)
			if r.Header.Get("Authorization") != "Bearer temporary" {
				t.Error("token")
			}
			mode := "osu"
			if r.URL.Query().Get("m") == "3" {
				mode = "mania"
			}
			data = fmt.Sprintf(`{"beatmapsets":[{"id":7,"title":"Song","artist":"Artist","status":"ranked","beatmaps":[{"mode":"%s","difficulty_rating":4.25}]}]}`, mode)
		case "/api/v3/playlist/detail":
			data = `{"playlist":{"name":"Test","trackCount":2,"trackIds":[{"id":2},{"id":1}]}}`
		case "/api/song/detail":
			data = `{"songs":[{"id":1,"name":"Song","artists":[{"name":"Artist"}]},{"id":2,"name":"Song","artists":[{"name":"Artist"}]}]}`
		default:
			t.Errorf("unexpected %s", r.URL.Path)
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	a, err := initApp()
	if err != nil {
		t.Fatal(err)
	}
	run := func(id string, scope []string) {
		ctx, cancel := context.WithCancel(context.Background())
		a.job = &Job{ctx: ctx, cancel: cancel, api: a.api, calls: map[string]*query{}}
		a.job.run(a, id, scope, true, 0)
	}
	run("123", []string{"osu"})
	if calls.Load() != 1 || len(a.cache) != 2 || a.list.Songs[0].ID != 2 {
		t.Fatal("initial", a.status)
	}
	run("456", []string{"osu"})
	if calls.Load() != 1 {
		t.Fatal("shared cache")
	}
	run("456", []string{"osu", "mania"})
	if calls.Load() != 2 || auth.Load() != 1 {
		t.Fatal("mode coverage")
	}
	a, err = initApp()
	if err != nil {
		t.Fatal(err)
	}
	if len(a.library) != 2 || a.list.Raw != "456" || len(a.cache[1].Sets[0].Maps) != 2 {
		t.Fatal("restore")
	}
	if data, e := os.ReadFile("settings.json"); e != nil || strings.Contains(string(data), "temporary") {
		t.Error("unexpected token persistence")
	}
}

func TestUpdateResume(t *testing.T) {
	t.Chdir(t.TempDir())
	if err := save("settings.json", Credentials{ID: "1", Secret: "test"}); err != nil {
		t.Fatal(err)
	}
	old := client
	defer func() { client = old }()
	calls := 0
	var a *App
	client = &http.Client{Transport: transport(func(r *http.Request) (*http.Response, error) {
		data := `{"access_token":"test","expires_in":3600}`
		switch r.URL.Path {
		case "/api/v3/playlist/detail":
			data = `{"playlist":{"trackCount":1,"trackIds":[{"id":7}]}}`
		case "/api/song/detail":
			data = `{"songs":[{"id":7,"name":"Test"}]}`
		case "/api/v2/beatmapsets/search":
			calls++
			if calls == 3 || calls == 4 {
				a.mu.Lock()
				if len(missing(a.cache[7], a.list.Scope, a.list.Since, a.api.Source)) != 5-calls {
					t.Error("wrong pending modes", calls)
				}
				a.mu.Unlock()
				if calls == 4 {
					a.job.cancel()
					return nil, context.Canceled
				}
			}
			if calls == 5 && r.URL.Query().Get("m") != "3" {
				t.Error("repeated osu")
			}

			if calls == 1 {
				return &http.Response{StatusCode: 400, Body: io.NopCloser(strings.NewReader("{}"))}, nil
			}
			data = `{"beatmapsets":[]}`
		}
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(data))}, nil
	})}
	a, _ = initApp()
	// A playlist saved by an older version may still have a pending refresh.
	p := Playlist{Since: 1, Raw: "1", Scope: []string{"osu"}, Songs: []Song{{ID: 7, Title: "Test"}}}
	if err := a.selectList(p); err != nil {
		t.Fatal(err)
	}
	if err := a.saveRecord(Record{ID: 7, Covered: p.Scope, Sets: []Set{{ID: 8, Artists: []string{"Camellia", "かめりあ"}, Maps: []Map{{Mode: "osu"}}}}}); err != nil {
		t.Fatal(err)
	}
	run := func(refresh bool) {
		ctx, cancel := context.WithCancel(context.Background())
		a.job = &Job{ctx: ctx, cancel: cancel, api: a.api, calls: map[string]*query{}}
		a.job.run(a, "1", p.Scope, refresh, 0)
	}
	run(true)
	if calls != 1 || len(a.cache[7].Sets) != 1 {
		t.Fatal("failed refresh lost cache")
	}
	a, _ = initApp()
	run(false)
	if calls != 2 || len(a.cache[7].Sets) != 0 {
		t.Fatal("skipped failed refresh", calls)
	}
	run(false)
	if calls != 2 {
		t.Fatal("repeated completed work")
	}
	if err := a.clearCache(); err != nil {
		t.Fatal(err)
	}
	p.Scope = []string{"osu", "mania"}
	run(true)
	a, _ = initApp()
	run(false)
	if calls != 5 {
		t.Fatal("interrupted refresh", calls)
	}
	if err := a.clearCache(); err != nil {
		t.Fatal(err)
	}
	a, err := initApp()
	if err != nil || len(a.cache) != 0 || !a.aliases[[2]string{"camellia", "かめりあ"}] {
		t.Fatal("lost alias", err)
	}
}

func TestSearchModeSettings(t *testing.T) {
	t.Chdir(t.TempDir())
	a, err := initApp()
	if err != nil {
		t.Fatal(err)
	}
	a.origin = "http://localhost"
	for _, tc := range []struct {
		body   string
		status int
	}{
		{`["osu","mania"]`, 200}, {`[]`, 400}, {`["mania","mania"]`, 400}, {`["unknown"]`, 400},
	} {
		req := httptest.NewRequest("PUT", a.origin+"/search-modes", strings.NewReader(tc.body))
		req.Header.Set("Origin", a.origin)
		w := httptest.NewRecorder()
		a.handle(w, req)
		if w.Code != tc.status {
			t.Errorf("%s: got %d", tc.body, w.Code)
		}
	}
	restored, err := initApp()
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(restored.searchModes, []string{"osu", "mania"}) {
		t.Fatalf("saved modes: %v", restored.searchModes)
	}
}
