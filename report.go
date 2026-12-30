package main

import (
	"slices"
	"time"
)

// Reports describe one playlist run. IDs let the UI display results in playlist order.
type updateReport struct {
	Added  []int64 `json:"added"`
	Found  []int64 `json:"found"`
	Failed []int64 `json:"failed"`
	Reused int     `json:"reused"`
}

func (a *App) hasMatch(song Song, scope []string) bool {
	for _, set := range a.cache[song.ID].Sets {
		if slices.ContainsFunc(set.Maps, func(m Map) bool { return slices.Contains(scope, m.Mode) }) && a.aliases.matchInfo(song, set).Similarity > 0 {
			return true
		}
	}
	return false
}

func (a *App) previousMatches(p Playlist) map[int64]bool {
	hits := make(map[int64]bool, len(p.Songs))
	for _, song := range p.Songs {
		hits[song.ID] = a.hasMatch(song, p.Scope)
	}
	return hits
}

func (a *App) report(before, failed map[int64]bool, reused int) *updateReport {
	report := &updateReport{Reused: reused}
	for _, song := range a.list.Songs {
		matched, existed := before[song.ID]
		if !existed {
			report.Added = append(report.Added, song.ID)
		}
		if failed[song.ID] {
			report.Failed = append(report.Failed, song.ID)
		}
		if !matched && a.hasMatch(song, a.list.Scope) {
			report.Found = append(report.Found, song.ID)
		}
	}
	return report
}

func (j *Job) togglePause() {
	if j.paused {
		if !j.started.IsZero() {
			j.started = j.started.Add(time.Since(j.pausedAt))
		}
	} else {
		j.pausedAt = time.Now()
	}
	j.paused = !j.paused
}

func (j *Job) progress(out map[string]any) {
	out["workTotal"] = j.total
	out["workDone"] = j.processed
	if j.paused || time.Now().Before(j.until) || j.processed < 2 || j.processed >= j.total {
		return
	}
	elapsed := time.Since(j.started)
	if elapsed >= time.Second {
		out["eta"] = max(1, int(elapsed.Seconds()*float64(j.total-j.processed)/float64(j.processed)))
	}
}
