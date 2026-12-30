package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"
)

type Song struct {
	Titles  []string `json:"titleAliases,omitempty"`
	Aliases []string `json:"artistAliases,omitempty"`
	ID      int64    `json:"id"`
	Title   string   `json:"title"`
	Artists []string `json:"artists"`
	Seconds float64  `json:"seconds"`
}
type Playlist struct {
	Since int64    `json:"since,omitempty"`
	Raw   string   `json:"raw"`
	Name  string   `json:"name"`
	Total int      `json:"total"`
	Songs []Song   `json:"songs"`
	Scope []string `json:"scope"`
}
type Map struct {
	Mode    string  `json:"mode"`
	Seconds int     `json:"seconds"`
	Stars   float64 `json:"stars"`
}
type Set struct {
	ID      int      `json:"id"`
	Titles  []string `json:"titles"`
	Artists []string `json:"artists"`
	Creator string   `json:"creator"`
	Status  string   `json:"status"`
	Plays   int64    `json:"plays"`
	Maps    []Map    `json:"maps"`
}

var modes = []string{"osu", "taiko", "fruits", "mania"}
var client = &http.Client{Timeout: 15 * time.Second}

type remoteError struct {
	code  int
	retry time.Duration
}

func (e remoteError) Error() string { return fmt.Sprintf("接口返回 %d", e.code) }
func request(ctx context.Context, endpoint, token string, body []byte, out any) error {
	method := "GET"
	if body != nil {
		method = "POST"
	}
	req, err := http.NewRequestWithContext(ctx, method, endpoint, bytes.NewReader(body))
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/json")
	if body != nil {
		req.Header.Set("Content-Type", "application/json")
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	res, err := client.Do(req)
	if err != nil {
		return fmt.Errorf("无法连接 %s，请检查网络", req.URL.Host)
	}
	defer res.Body.Close()
	if res.StatusCode != 200 {
		h := res.Header.Get("Retry-After")
		n, _ := strconv.Atoi(h)
		delay := time.Duration(n) * time.Second
		if t, e := http.ParseTime(h); e == nil {
			delay = time.Until(t)
		}
		return remoteError{res.StatusCode, delay}
	}
	if json.NewDecoder(io.LimitReader(res.Body, 32<<20)).Decode(out) != nil {
		return fmt.Errorf("%s 响应格式异常", req.URL.Host)
	}
	return nil
}
func fetchList(ctx context.Context, id string) (Playlist, error) {
	const base = "https://music.163.com/api/"
	var result struct {
		Playlist struct {
			Name       string
			TrackCount int
			TrackIds   []struct{ ID int64 }
		}
	}
	var p Playlist
	if err := request(ctx, base+"v3/playlist/detail?id="+id+"&n=1000", "", nil, &result); err != nil {
		return p, err
	}
	meta := result.Playlist
	p.Name = meta.Name
	p.Total = meta.TrackCount
	p.Raw = id
	ids := []string{}
	tracks := map[int64]Song{}
	for _, t := range meta.TrackIds {
		ids = append(ids, strconv.FormatInt(t.ID, 10))
	}
	for i := 0; i < len(ids); i += 100 {
		var data struct {
			Songs []struct {
				ID                int64
				Name              string
				Duration          float64
				Alias, TransNames []string
				Artists           []struct {
					Name  string
					Alias []string
				}
			}
		}
		if err := request(ctx, base+"song/detail?ids=["+strings.Join(ids[i:min(i+100, len(ids))], ",")+"]", "", nil, &data); err != nil {
			return p, err
		}
		if len(data.Songs) == 0 {
			return p, fmt.Errorf("网易云未返回歌曲详情，请稍后重试")
		}
		for _, t := range data.Songs {
			song := Song{ID: t.ID, Title: t.Name, Seconds: t.Duration / 1000, Titles: append(t.Alias, t.TransNames...)}
			for _, a := range t.Artists {
				song.Artists = append(song.Artists, a.Name)
				song.Aliases = append(song.Aliases, a.Alias...)
			}
			tracks[t.ID] = song
		}
	}
	for _, t := range meta.TrackIds {
		if song, ok := tracks[t.ID]; ok {
			p.Songs = append(p.Songs, song)
			delete(tracks, t.ID)
		}
	}
	if len(p.Songs) == 0 {
		return p, fmt.Errorf("未读取到歌曲，请检查歌单是否公开")
	}
	return p, nil
}

type Credentials struct {
	ID     string `json:"id"`
	Secret string `json:"secret"`
}
type API struct {
	searchSettings
	mu      sync.Mutex
	token   string
	expires time.Time
}

func (a *API) access(ctx context.Context) (string, error) {
	a.mu.Lock()
	defer a.mu.Unlock()
	if time.Now().Before(a.expires) {
		return a.token, nil
	}
	id, _ := strconv.ParseInt(a.ID, 10, 64)
	body, _ := json.Marshal(map[string]any{"client_id": id, "client_secret": a.Secret, "grant_type": "client_credentials", "scope": "public"})
	var data struct {
		Token string `json:"access_token"`
		TTL   int    `json:"expires_in"`
	}
	if err := request(ctx, "https://osu.ppy.sh/oauth/token", "", body, &data); err != nil {
		return "", err
	}
	if data.Token == "" {
		return "", remoteError{401, 0}
	}
	a.token = data.Token
	a.expires = time.Now().Add(time.Duration(data.TTL-60) * time.Second)
	return a.token, nil
}
func (a *API) search(ctx context.Context, q, mode string) ([]Set, error) {
	if a.Source == sourceMirror {
		return mirrorSearch(ctx, q, mode)
	}
	params := url.Values{"s": {"any"}, "q": {q}}
	for i, m := range modes {
		if m == mode {
			params.Set("m", strconv.Itoa(i))
		}
	}
	var data struct {
		Sets []struct {
			ID                             int
			Title, Artist, Creator, Status string
			TitleU                         string `json:"title_unicode"`
			ArtistU                        string `json:"artist_unicode"`
			Plays                          int64  `json:"play_count"`
			Beatmaps                       []struct {
				Mode    string
				Convert bool
				Seconds int     `json:"total_length"`
				Stars   float64 `json:"difficulty_rating"`
			}
		} `json:"beatmapsets"`
	}
	for i := 0; i < 2; i++ {
		token, err := a.access(ctx)
		if err != nil {
			return nil, err
		}
		err = request(ctx, "https://osu.ppy.sh/api/v2/beatmapsets/search?"+params.Encode(), token, nil, &data)
		if e, ok := err.(remoteError); ok && e.code == 401 && i == 0 {
			a.mu.Lock()
			if a.token == token {
				a.expires = time.Time{}
			}
			a.mu.Unlock()
			continue
		}
		if err != nil {
			return nil, err
		}
		break
	}
	if data.Sets == nil {
		return nil, fmt.Errorf("搜索响应异常")
	}
	sets := []Set{}
	for _, s := range data.Sets {
		set := Set{s.ID, []string{s.Title, s.TitleU}, []string{s.Artist, s.ArtistU}, s.Creator, s.Status, s.Plays, nil}
		for _, b := range s.Beatmaps {
			if !b.Convert && (mode == "" || mode == b.Mode) {
				set.Maps = append(set.Maps, Map{b.Mode, b.Seconds, b.Stars})
			}
		}
		if len(set.Maps) > 0 {
			sets = append(sets, set)
		}
	}
	return sets, nil
}
