package main

import (
	"slices"
	"testing"
	"time"
)

func TestUpdateReport(t *testing.T) {
	song := func(id int64) Song { return Song{ID: id, Title: "Title", Artists: []string{"Artist"}} }
	hit := Record{Sets: []Set{{ID: 1, Artists: []string{"Artist"}, Titles: []string{"Title"}, Maps: []Map{{Mode: "osu"}}}}}
	a := App{cache: map[int64]Record{1: hit, 4: hit}}
	old := Playlist{Scope: modes, Songs: []Song{song(1), song(2), song(3)}}
	before := a.previousMatches(old)
	a.list = Playlist{Scope: modes, Songs: []Song{song(1), song(2), song(4), song(5), song(6)}}
	a.cache[2] = hit
	r := a.report(before, map[int64]bool{5: true}, 2)
	if !slices.Equal(r.Added, []int64{4, 5, 6}) || !slices.Equal(r.Found, []int64{2, 4}) || !slices.Equal(r.Failed, []int64{5}) || r.Reused != 2 {
		t.Fatal(r)
	}
	r = a.report(a.previousMatches(a.list), nil, 5)
	if len(r.Added)+len(r.Found)+len(r.Failed) != 0 {
		t.Fatal(r)
	}
}

func TestProgressExcludesPauseAndCache(t *testing.T) {
	now := time.Now()
	j := Job{total: 6, processed: 2, reused: 80, started: now.Add(-64 * time.Second), paused: true, pausedAt: now.Add(-time.Minute)}
	state := map[string]any{}
	j.progress(state)
	if state["eta"] != nil {
		t.Fatal(state)
	}
	j.togglePause()
	j.progress(state)
	eta, ok := state["eta"].(int)
	if state["workDone"] != 2 || state["workTotal"] != 6 || !ok || eta < 7 || eta > 9 {
		t.Fatal(state)
	}
	j.until = time.Now().Add(time.Minute)
	state = map[string]any{}
	j.progress(state)
	if state["eta"] != nil {
		t.Fatal(state)
	}
}
