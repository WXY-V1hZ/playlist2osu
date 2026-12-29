package main

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"os"
	"strings"
	"sync/atomic"
	"testing"
)

type transport func(*http.Request) (*http.Response, error)

func (f transport) RoundTrip(r *http.Request) (*http.Response, error) { return f(r) }

func TestPortable(t *testing.T) {
	t.Chdir(t.TempDir())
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
		a.job.run(a, id, scope, true, false, 0)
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
	if _, err = os.Stat("settings.json"); !os.IsNotExist(err) {
		t.Error("unexpected token persistence")
	}
}

func TestEmptyMatch(t *testing.T) {
	r := Record{Covered: modes, Sets: []Set{}}
	if len(missing(r, modes)) > 0 {
		t.Fatal("repeat negative result")
	}
	if matchInfo(Song{Title: "Hello", Artists: []string{"Artist"}}, Set{Titles: []string{"Hello World"}, Artists: []string{"Other"}}).Similarity != 0 {
		t.Fatal("wrong artist")
	}
}

func TestMatchInfo(t *testing.T) {
	song := Song{Title: "Hello", Artists: []string{"Artist"}}
	for title, want := range map[string]float64{"ＨＥＬＬＯ": 1, "Hello (TV)": .91, "Hello World": .68} {
		c := matchInfo(song, Set{Titles: []string{"Hello World", title}, Artists: []string{"Artist feat. Guest"}})
		if c.Similarity != want || !c.ArtistMatch {
			t.Errorf("%s: %+v", title, c)
		}
	}
}
