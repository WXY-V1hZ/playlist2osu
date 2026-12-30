package main

import (
	"context"
	"fmt"
	"maps"
	"math"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode"
)

type Record struct {
	Checked  map[string]int64 `json:"checked,omitempty"`
	ID       int64            `json:"id"`
	Covered  []string         `json:"covered"`
	Sets     []Set            `json:"sets"`
	revision int64
}
type Job struct {
	ctx                    context.Context
	cancel                 context.CancelFunc
	api                    *API
	paused                 bool
	until                  time.Time
	streak, failed, reused int
	reason                 string
	aliases                aliases
	calls                  map[string]*query
}
type query struct {
	ready chan struct{}
	sets  []Set
	err   error
}

func clean(s string) string {
	return strings.Map(func(r rune) rune {
		if r >= 0xff01 && r <= 0xff5e {
			r -= 0xfee0
		}
		if unicode.IsLetter(r) || unicode.IsNumber(r) {
			return unicode.ToLower(r)
		}
		return -1
	}, s)
}
func base(s string) string {
	if i := strings.IndexAny(s, "(（【["); i > 0 && strings.TrimSpace(s[:i]) != "" {
		return strings.TrimSpace(s[:i])
	}
	return s
}

// Match metadata is computed for the current playlist, never persisted in the shared cache.
type candidate struct {
	Set
	Similarity float64 `json:"similarity"`
}

// Only link names explicitly paired in osu! metadata, never unrelated co-artists.
type aliases map[[2]string]bool

func (a aliases) learn(sets []Set) {
	for _, s := range sets {
		if len(s.Artists) != 2 {
			continue
		}
		x, y := clean(s.Artists[0]), clean(s.Artists[1])
		if x != "" && y != "" && x != y {
			a[[2]string{x, y}] = true
			a[[2]string{y, x}] = true
		}
	}
}

var credits = regexp.MustCompile(`(?i)\s+(?:feat\.?|ft\.?|vs\.?|&|x)\s+|[,、]`)

func (a aliases) artist(song Song, set Set) bool {
	for _, name := range slices.Concat(song.Artists, song.Aliases) {
		x := clean(base(name))
		if x == "" {
			continue
		}
		for _, v := range set.Artists {
			for _, part := range append(credits.Split(v, -1), v) {
				y := clean(base(part))
				if x == y || a[[2]string{x, y}] {
					return true
				}
			}
		}
	}
	return false
}

func titleScore(x, y string) float64 {
	if x == "" || y == "" {
		return 0
	}
	if strings.EqualFold(x, y) {
		return 1
	}
	u, v := clean(x), clean(y)
	if u == "" || len([]rune(u)) < 2 {
		return 0
	}
	if u == v {
		return 1
	}
	if root := clean(base(x)); root != "" && root == clean(base(y)) {
		for _, version := range []string{"remix", "cover", "nightcore"} {
			if strings.Contains(u, version) != strings.Contains(v, version) {
				return 0
			}
		}
		return .91
	}
	// Allow one changed character in a long name, never a shared prefix alone.
	l, r := []rune(u), []rune(v)
	if len(l) >= 8 && len(l) == len(r) {
		diff := 0
		for i := range l {
			if l[i] != r[i] {
				diff++
			}
		}
		if diff == 1 && !strings.ContainsAny(u+v, "0123456789") {
			return .82
		}
	}
	return 0
}

func (a aliases) matchInfo(song Song, set Set) candidate {
	c := candidate{Set: set}
	for _, x := range append([]string{song.Title}, song.Titles...) {
		for _, y := range set.Titles {
			c.Similarity = max(c.Similarity, titleScore(x, y))
		}
	}
	if c.Similarity == 0 || !a.artist(song, set) {
		c.Similarity = 0
		return c
	}
	if song.Seconds > 0 && len(set.Maps) > 0 && !slices.ContainsFunc(set.Maps, func(m Map) bool { return m.Seconds == 0 || math.Abs(float64(m.Seconds)-song.Seconds) < 15 }) {
		if c.Similarity < .9 {
			c.Similarity = 0
		} else {
			c.Similarity *= .95
		}
	}
	return c
}

func missing(r Record, scope []string, since int64) []string {
	var todo []string
	for _, m := range scope {
		if !slices.Contains(r.Covered, m) || r.Checked[m] < since {
			todo = append(todo, m)
		}
	}
	if len(todo) == 4 {
		return []string{""}
	}
	return todo
}
func (j *Job) wait(a *App) error {
	for {
		a.mu.Lock()
		pause, delay := j.paused, time.Until(j.until)
		a.mu.Unlock()
		if !pause && delay <= 0 {
			return j.ctx.Err()
		}
		select {
		case <-j.ctx.Done():
			return j.ctx.Err()
		case <-time.After(150 * time.Millisecond):
		}
	}
}

// Share simultaneous queries and successful responses within one job.
func (j *Job) search(a *App, q, mode string) ([]Set, error) {
	key := mode + ":" + q
	a.mu.Lock()
	if c := j.calls[key]; c != nil {
		a.mu.Unlock()
		<-c.ready
		return c.sets, c.err
	}
	c := &query{ready: make(chan struct{})}
	j.calls[key] = c
	a.mu.Unlock()
	defer close(c.ready)
	for attempt := 0; ; attempt++ {
		if c.err = j.wait(a); c.err != nil {
			break
		}
		c.sets, c.err = j.api.search(j.ctx, q, mode)
		a.mu.Lock()
		if c.err == nil {
			j.streak = 0
			a.mu.Unlock()
			break
		}
		if j.ctx.Err() != nil {
			a.mu.Unlock()
			break
		}
		e, _ := c.err.(remoteError)
		j.reason = c.err.Error()
		if e.code == 401 || e.code == 403 {
			a.status = "授权失败，请检查 API 设置"
			j.cancel()
			a.mu.Unlock()
			break
		}
		limited := e.code == 429
		if e.code >= 400 && e.code < 500 && !limited && e.code != 408 {
			a.mu.Unlock()
			break
		}
		j.streak++
		if j.streak >= 15 || limited && attempt >= 5 {
			a.status = j.reason + " 持续异常，请稍后继续"
			j.cancel()
			a.mu.Unlock()
			break
		}
		delay := time.Second << attempt
		if limited {
			j.reason = "接口限流"
			delay *= 2
		}
		until := time.Now().Add(max(e.retry, min(delay, 60*time.Second)))
		if until.After(j.until) {
			j.until = until
		}
		a.mu.Unlock()
		if !limited && attempt >= 3 {
			break
		}
	}
	if c.err != nil {
		a.mu.Lock()
		delete(j.calls, key)
		a.mu.Unlock()
	}
	return c.sets, c.err
}
func (j *Job) match(a *App, song Song, mode string) error {
	title := base(song.Title)
	var sets []Set
	var queries []string
	if len(song.Artists) > 0 {
		artist := base(song.Artists[0])
		queries = append(queries, fmt.Sprintf("title=%q artist=%q", title, artist), title+" "+artist)
		if len(song.Aliases) > 0 && song.Aliases[0] != "" {
			queries = append(queries, title+" "+song.Aliases[0])
		}
	}
	if len(song.Titles) > 0 {
		queries = append(queries, song.Titles[0])
	}
	if len(song.Artists) != 1 {
		queries = append(queries, title)
	}
	names := maps.Clone(j.aliases)
	for _, q := range queries {
		found, err := j.search(a, q, mode)
		if err != nil {
			return err
		}
		names.learn(found)
		for _, set := range found {
			if names.matchInfo(song, set).Similarity > 0 {
				sets = append(sets, set)
			}
		}
		if len(sets) > 0 {
			break
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	if j.ctx.Err() != nil {
		return j.ctx.Err()
	}
	old := a.cache[song.ID]
	r := Record{ID: song.ID, Sets: []Set{}, Covered: modes}
	if mode != "" {
		r.Covered = []string{mode}
		for _, m := range old.Covered {
			if m != mode {
				r.Covered = append(r.Covered, m)
			}
		}
	}
	for _, set := range old.Sets {
		set.Maps = slices.DeleteFunc(slices.Clone(set.Maps), func(b Map) bool { return mode == "" || b.Mode == mode })
		if len(set.Maps) > 0 {
			r.Sets = append(r.Sets, set)
		}
	}
	for _, set := range sets {
		k := slices.IndexFunc(r.Sets, func(s Set) bool { return s.ID == set.ID })
		if k < 0 {
			r.Sets = append(r.Sets, set)
		} else {
			set.Maps = append(set.Maps, r.Sets[k].Maps...)
			r.Sets[k] = set
		}
	}
	r.Checked = maps.Clone(old.Checked)
	if r.Checked == nil {
		r.Checked = map[string]int64{}
	}
	for _, m := range r.Covered {
		if mode == "" || m == mode {
			r.Checked[m] = time.Now().UnixMicro()
		}
	}
	if err := a.saveRecord(r); err != nil {
		a.status = "缓存写入失败，请检查 data 目录"
		j.cancel()
		return err
	}
	return nil
}

func (j *Job) run(a *App, id string, scope []string, refresh, full bool, one int64) {
	defer func() {
		a.mu.Lock()
		if a.refreshAliases() != nil {
			a.status = "别名保存失败"
		}
		a.job = nil
		a.last = time.Now()
		a.mu.Unlock()
		j.cancel()
	}()
	if refresh {
		p, err := fetchList(j.ctx, id)
		a.mu.Lock()
		if j.ctx.Err() != nil {
			a.mu.Unlock()
			return
		}
		if err != nil {
			a.status = err.Error()
			a.mu.Unlock()
			return
		}
		if full {
			p.Since = time.Now().UnixMicro()
		} else if id == a.list.Raw && slices.Equal(a.list.Scope, scope) {
			p.Since = a.list.Since
		}
		p.Scope = scope
		if err := a.selectList(p); err != nil {
			a.status = err.Error()
			a.mu.Unlock()
			return
		}
		a.mu.Unlock()
	}
	a.mu.Lock()
	j.aliases = a.aliases
	p := a.list
	type work struct {
		song Song
		todo []string
	}
	queue := make(chan work, len(p.Songs))
	for _, song := range p.Songs {
		if one != 0 && one != song.ID {
			continue
		}
		r := a.cache[song.ID]
		if one != 0 {
			r = Record{}
		}
		todo := missing(r, p.Scope, p.Since)
		if len(todo) > 0 {
			queue <- work{song, todo}
		} else {
			j.reused++
		}
	}
	close(queue)
	a.status = "匹配中"
	if full {
		a.status = "全量重查中"
	}
	a.mu.Unlock()
	var wg sync.WaitGroup
	for range 3 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for w := range queue {
				if j.ctx.Err() != nil {
					return
				}
				for _, mode := range w.todo {
					if err := j.match(a, w.song, mode); err != nil {
						a.mu.Lock()
						j.failed++
						a.mu.Unlock()
						break
					}
				}
			}
		}()
	}
	wg.Wait()
	a.mu.Lock()
	defer a.mu.Unlock()
	if j.ctx.Err() == nil {
		a.status = fmt.Sprintf("复用 %d 首 · 本次匹配完成", j.reused)
		if j.failed > 0 {
			a.status = fmt.Sprintf("%d 首失败（%s），可继续匹配", j.failed, j.reason)
		}
	}
}
