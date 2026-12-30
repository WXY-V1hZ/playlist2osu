package main

import (
	"context"
	"fmt"
	"net/url"
	"slices"
	"strconv"
)

const (
	sourceMirror   = "mirror"
	sourceOfficial = "official"
)

type searchSettings struct {
	Credentials
	Source          string `json:"source"`
	SourceChangedAt int64  `json:"sourceChangedAt,omitempty"`
}

func (s *searchSettings) defaults() {
	if s.Secret == "" || s.ID == "" {
		s.Source = sourceMirror
	} else if s.Source != sourceMirror {
		s.Source = sourceOfficial
	}
}

var mirrorStatuses = map[int]string{-2: "graveyard", -1: "wip", 0: "pending", 1: "ranked", 2: "approved", 3: "qualified", 4: "loved"}

// osu.direct uses the Cheesegull schema. Never pass OAuth credentials to the mirror.
func mirrorSearch(ctx context.Context, q, mode string) ([]Set, error) {
	params := url.Values{"q": {q}, "amount": {"50"}}
	if i := slices.Index(modes, mode); i >= 0 {
		params.Set("mode", strconv.Itoa(i))
	}
	var results []struct {
		SetID                  int
		Title, Artist, Creator string
		RankedStatus           int
		ChildrenBeatmaps       []struct {
			Mode, TotalLength int
			Playcount         int64
			DifficultyRating  float64
		}
	}
	if err := request(ctx, "https://osu.direct/api/search?"+params.Encode(), "", nil, &results); err != nil {
		return nil, err
	}
	if results == nil {
		return nil, fmt.Errorf("镜像搜索响应异常")
	}
	sets := make([]Set, 0, len(results))
	for _, row := range results {
		if row.SetID <= 0 || row.Title == "" || row.ChildrenBeatmaps == nil {
			return nil, fmt.Errorf("镜像谱面信息不完整")
		}
		s := Set{ID: row.SetID, Titles: []string{row.Title}, Artists: []string{row.Artist}, Creator: row.Creator, Status: mirrorStatuses[row.RankedStatus]}
		for _, b := range row.ChildrenBeatmaps {
			if b.Mode < 0 || b.Mode >= len(modes) {
				continue
			}
			s.Plays += b.Playcount
			if mode == "" || modes[b.Mode] == mode {
				s.Maps = append(s.Maps, Map{Mode: modes[b.Mode], Seconds: b.TotalLength, Stars: b.DifficultyRating})
			}
		}
		if len(s.Maps) > 0 {
			sets = append(sets, s)
		}
	}
	return sets, nil
}
