package main

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"hash/crc32"
	"log"
	"maps"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"
)

//go:embed index.html
var page []byte
var numeric = regexp.MustCompile("^[1-9][0-9]{0,17}$")

type App struct {
	lastReport        *updateReport
	searchModes       []string
	local             localIndex
	scanning          bool
	scanError         string
	mu                sync.Mutex
	api               *API
	list              Playlist
	library           map[string]string
	marks             map[string]string
	aliases           aliases
	cache             map[int64]Record
	job               *Job
	last              time.Time
	status            string
	revision, version int64
	origin            string
	quit              chan struct{}
}

func save(path string, v any) error {
	data, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		return err
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".saving-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name())
	_, err = f.Write(data)
	e := f.Close()
	if err != nil {
		return err
	}
	if e != nil {
		return e
	}
	return os.Rename(f.Name(), path)
}
func read(path string, v any) error {
	b, e := os.ReadFile(path)
	if errors.Is(e, os.ErrNotExist) {
		return nil
	}
	if e != nil {
		return e
	}
	if json.Unmarshal(b, v) != nil {
		return fmt.Errorf("%s 的 JSON 格式错误", path)
	}
	return nil
}
func (a *App) saveRecord(r Record) error {
	if err := save(fmt.Sprintf("cache/%d.json", r.ID), r); err != nil {
		return err
	}
	a.revision++
	r.revision = a.revision
	a.cache[r.ID] = r
	return nil
}
func (a *App) selectList(p Playlist) error {
	if !numeric.MatchString(p.Raw) {
		return errors.New("歌单 ID 无效")
	}
	if err := save("playlists/"+p.Raw+".json", p); err != nil {
		return err
	}
	if err := save("current.json", p.Raw); err != nil {
		return err
	}
	a.list = p
	a.lastReport = nil
	a.library[p.Raw] = p.Name
	a.version++
	return nil
}
func manualMark(value string) bool { return value == "download" || value == "skip" || value == "wrong" }

func initApp() (*App, error) {
	a := &App{api: &API{}, library: map[string]string{}, cache: map[int64]Record{}, last: time.Now(), version: time.Now().UnixMilli(), quit: make(chan struct{})}
	for _, dir := range []string{"cache", "playlists", "views"} {
		if e := os.MkdirAll(dir, 0700); e != nil {
			return nil, e
		}
	}
	var current string
	var pairs [][2]string
	for path, v := range map[string]any{"search-modes.json": &a.searchModes, "song-marks.json": &a.marks, "local.json": &a.local, "aliases.json": &pairs, "settings.json": &a.api.searchSettings, "current.json": &current} {
		if err := read(path, v); err != nil {
			return nil, err
		}
	}
	a.api.defaults()
	if a.marks == nil {
		a.marks = map[string]string{}

		var feedback map[string]bool
		if err := read("feedback.json", &feedback); err != nil {
			return nil, err
		}
		// Only legacy flags with an unambiguous song-level meaning can be carried over.
		for key, on := range feedback {
			if id, ok := strings.CutPrefix(key, "ignore:"); ok && on && numeric.MatchString(id) {
				a.marks[id] = "skip"
			}
		}
	}
	maps.DeleteFunc(a.marks, func(_ string, value string) bool { return !manualMark(value) })
	files, _ := filepath.Glob("playlists/*.json")
	for _, path := range files {
		var p Playlist
		if read(path, &p) == nil && numeric.MatchString(p.Raw) {
			a.library[p.Raw] = p.Name
			if current == p.Raw {
				a.list = p
			}
		}
	}
	a.loadCache()
	a.aliases = aliases{}
	for _, pair := range pairs {
		a.aliases[pair] = true
	}
	return a, a.refreshAliases()
}

func (a *App) loadCache() {
	a.cache = map[int64]Record{}
	for _, dir := range []string{"cache", "mirror-cache"} {
		files, _ := filepath.Glob(dir + "/*.json")
		for _, path := range files {
			var r Record
			if read(path, &r) != nil || r.ID <= 0 {
				continue
			}
			if dir == "mirror-cache" {
				old := a.cache[r.ID]
				// A shared record already includes any legacy results. Never resurrect
				// old candidates after a later single-song refresh.
				if old.Sources != nil {
					continue
				}
				r = mergeLegacy(old, r)
			}
			a.revision++
			r.revision = a.revision
			a.cache[r.ID] = r
		}
	}
}

func (a *App) refreshAliases() error {
	names := maps.Clone(a.aliases)
	for _, r := range a.cache {
		names.learn(r.Sets)
	}
	if len(names) == len(a.aliases) {
		return nil
	}
	if err := save("aliases.json", slices.Collect(maps.Keys(names))); err != nil {
		return err
	}
	a.aliases = names
	a.version++
	return nil
}

func (a *App) clearCache() error {
	if err := a.refreshAliases(); err != nil {
		return err
	}
	a.version++
	defer a.loadCache()
	a.lastReport = nil
	for _, dir := range []string{"cache", "mirror-cache"} {
		files, _ := filepath.Glob(dir + "/*.json")
		for _, path := range files {
			if !numeric.MatchString(strings.TrimSuffix(filepath.Base(path), ".json")) {
				continue
			}
			if err := os.Remove(path); err != nil && !os.IsNotExist(err) {
				return err
			}
		}
	}
	a.status = "已清除匹配缓存"
	return nil
}

func (a *App) state(r *http.Request) any {
	q := r.URL.Query()
	v, _ := strconv.ParseInt(q.Get("v"), 10, 64)
	since, _ := strconv.ParseInt(q.Get("since"), 10, 64)
	out := map[string]any{"configured": a.api.Secret != "", "version": a.version, "revision": a.revision, "status": a.status, "busy": a.job != nil, "library": a.library, "marks": a.marks}
	out["source"] = a.api.Source
	out["folders"] = a.local.folders
	out["scanning"] = a.scanning
	out["scanError"] = a.scanError
	out["searchModes"] = a.searchModes
	out["automatic"] = a.local.automatic()
	out["localCount"] = len(a.local.IDs)
	if v != a.version {
		since = 0
		out["list"] = a.list
		var view json.RawMessage
		if a.list.Raw != "" && read("views/"+a.list.Raw+".json", &view) == nil {
			out["view"] = view
		}
	}
	type update struct {
		ID       int64       `json:"id"`
		Complete bool        `json:"complete"`
		Searched bool        `json:"searched"`
		Sets     []candidate `json:"sets"`
	}
	var records []update
	if since < a.revision {
		for _, s := range a.list.Songs {
			if rec, ok := a.cache[s.ID]; ok && rec.revision > since {
				u := update{
					ID:       s.ID,
					Complete: len(a.pendingModes(s.ID, a.list)) == 0,
					Searched: len(missing(rec, a.list.Scope, a.list.Since, "")) == 0,
				}
				for _, set := range rec.Sets {
					c := a.aliases.matchInfo(s, set)
					c.Installed = a.local.automatic() && a.local.IDs[set.ID]
					if c.Similarity > 0 {
						u.Sets = append(u.Sets, c)
					}
				}
				records = append(records, u)
			}
		}
	}
	out["records"] = records
	out["report"] = a.lastReport
	if j := a.job; j != nil {
		j.progress(out)
		out["paused"] = j.paused
		if j.paused {
			out["status"] = "已暂停"
		} else if wait := time.Until(j.until); wait > 0 {
			out["status"] = fmt.Sprintf("%s · %d 秒后自动重试", j.reason, int(wait.Seconds())+1)
		}
	}
	return out
}
func validModes(scope []string) bool {
	if len(scope) == 0 || len(scope) > len(modes) {
		return false
	}
	for i, m := range scope {
		if !slices.Contains(modes, m) || slices.Contains(scope[:i], m) {
			return false
		}
	}
	return true
}

func (a *App) handle(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("X-Frame-Options", "DENY")
	if "http://"+r.Host != a.origin || r.Header.Get("Sec-Fetch-Site") == "cross-site" || r.Method != "GET" && r.Header.Get("Origin") != a.origin {
		w.WriteHeader(403)
		return
	}
	if r.URL.Path == "/" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Write(page)
		return
	}
	w.Header().Set("Content-Type", "application/json")
	r.Body = http.MaxBytesReader(w, r.Body, 65536)
	dec := json.NewDecoder(r.Body)
	if r.URL.Path == "/detect" && r.Method == "GET" {
		json.NewEncoder(w).Encode(detectFolders())
		return
	}
	if r.URL.Path == "/local" && (r.Method == "POST" || r.Method == "DELETE") {
		a.syncLocal(w, r, dec)
		return
	}
	var candidate *API
	if r.Method == "POST" && r.URL.Path == "/settings" {
		candidate = &API{}
		if dec.Decode(&candidate.Credentials) != nil || !numeric.MatchString(candidate.ID) || candidate.Secret == "" {
			w.WriteHeader(400)
			return
		}
		candidate.Source = sourceOfficial
		if _, err := candidate.search(r.Context(), "YOASOBI", ""); err != nil {
			if e, ok := err.(remoteError); ok {
				w.WriteHeader(e.code)
			} else {
				w.WriteHeader(502)
			}
			return
		}
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	a.last = time.Now()
	id := r.URL.Query().Get("id")
	var err error
	var result any = true
	switch r.Method + " " + r.URL.Path {
	case "POST /settings", "DELETE /settings", "PUT /source":
		if a.job != nil {
			w.WriteHeader(409)
			return
		}
		if r.Method == "PUT" {
			var source string
			if dec.Decode(&source) != nil || (source != sourceOfficial && source != sourceMirror) {
				w.WriteHeader(400)
				return
			}
			if source == sourceOfficial && a.api.Secret == "" {
				w.WriteHeader(401)
				return
			}
			candidate = &API{searchSettings: searchSettings{Credentials: a.api.Credentials, Source: source}}
		} else if candidate == nil {
			candidate = &API{searchSettings: searchSettings{Source: sourceMirror}}
		}
		changed := a.api.Source != candidate.Source
		candidate.SourceChangedAt = a.api.SourceChangedAt
		if changed {
			candidate.SourceChangedAt = time.Now().UnixMicro()
		}
		if err = save("settings.json", candidate.searchSettings); err == nil {
			a.api = candidate
			if changed {
				a.version++
				a.status = ""
				if a.list.Raw != "" {
					a.status = "搜索源已切换，更新时重试未找到和匹配错误的歌曲"
				}
			}
		}
	case "GET /state":
		result = a.state(r)
	case "PUT /view":
		var view json.RawMessage
		if !numeric.MatchString(id) || a.library[id] == "" || dec.Decode(&view) != nil {
			w.WriteHeader(400)
			return
		}
		err = save("views/"+id+".json", view)
	case "PUT /manual":
		if a.scanning {
			w.WriteHeader(409)
			return
		}
		idx := a.local
		idx.Disabled = true
		err = a.saveLocal(idx)
		if err == nil {
			a.scanError = ""
		}
	case "PUT /mark", "DELETE /mark":
		if !numeric.MatchString(id) {
			w.WriteHeader(400)
			return
		}
		next := maps.Clone(a.marks)
		if r.Method == "DELETE" {
			if next[id] == "download" && a.local.automatic() {
				w.WriteHeader(409)
				return
			}
			delete(next, id)
		} else {
			var value string
			if dec.Decode(&value) != nil || !manualMark(value) || (a.local.automatic() && value == "download") {
				w.WriteHeader(400)
				return
			}
			next[id] = value
		}
		if err = save("song-marks.json", next); err == nil {
			a.marks = next
			// Mark edits can change pending work even when cached sets are unchanged.
			songID, _ := strconv.ParseInt(id, 10, 64)
			if rec, ok := a.cache[songID]; ok {
				a.revision++
				rec.revision = a.revision
				a.cache[songID] = rec
			}
		}
	case "POST /open", "DELETE /playlist":
		if a.job != nil || !numeric.MatchString(id) || a.library[id] == "" {
			w.WriteHeader(409)
			return
		}
		if r.Method == "DELETE" {
			if err = os.Remove("playlists/" + id + ".json"); err == nil {
				delete(a.library, id)
				os.Remove("views/" + id + ".json")
				if a.list.Raw == id {
					a.list = Playlist{}
					a.lastReport = nil
					a.version++
					os.Remove("current.json")
				}
			}
		} else {
			var p Playlist
			if err = read("playlists/"+id+".json", &p); err == nil {
				err = a.selectList(p)
			}
		}
		a.status = ""
	case "DELETE /cache":
		if a.job != nil {
			w.WriteHeader(409)
			return
		}
		err = a.clearCache()
	case "PUT /search-modes":
		var scope []string
		if dec.Decode(&scope) != nil || !validModes(scope) {
			w.WriteHeader(400)
			return
		}
		if err = save("search-modes.json", scope); err == nil {
			a.searchModes = scope
		}
	case "POST /start":
		var opt struct {
			Scope   []string
			Refresh bool
			One     int64
		}
		if a.job != nil {
			w.WriteHeader(409)
			return
		}
		if a.api.Source == sourceOfficial && a.api.Secret == "" {
			w.WriteHeader(401)
			return
		}
		if !numeric.MatchString(id) || dec.Decode(&opt) != nil || !opt.Refresh && id != a.list.Raw || !validModes(opt.Scope) {
			w.WriteHeader(400)
			return
		}
		ctx, cancel := context.WithCancel(context.Background())
		a.job = &Job{ctx: ctx, cancel: cancel, api: a.api, calls: map[string]*query{}}
		a.status = "匹配中"
		if opt.Refresh {
			a.status = "正在读取歌单"
		}
		go a.job.run(a, id, opt.Scope, opt.Refresh, opt.One)
	case "POST /pause":
		if a.job != nil {
			a.job.togglePause()
		}
	case "POST /stop":
		if a.job != nil {
			a.status = "已停止"
			a.job.cancel()
		}
	case "POST /quit":
		select {
		case <-a.quit:
		default:
			close(a.quit)
		}
	default:
		w.WriteHeader(404)
		return
	}
	if err != nil {
		http.Error(w, err.Error(), 500)
		return
	}
	json.NewEncoder(w).Encode(result)
}

func openBrowser(url string) {
	fmt.Println(url)
	if os.Getenv("BROWSER") == "none" {
		return
	}
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	case "darwin":
		cmd = exec.Command("open", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	go func() {
		if cmd.Run() != nil {
			fmt.Println("请手动打开", url)
		}
	}()
}
func main() {
	exe, err := os.Executable()
	if err != nil {
		log.Fatal(err)
	}
	dir := filepath.Join(filepath.Dir(exe), "data")
	if err = os.MkdirAll(dir, 0700); err != nil {
		log.Fatal(err)
	}
	if err = os.Chdir(dir); err != nil {
		log.Fatal(err)
	}
	if len(os.Args) > 1 && os.Args[1] == "--check" {
		var api API
		if err := read("settings.json", &api.searchSettings); err != nil {
			log.Fatal(err)
		}
		api.defaults()
		sets, err := api.search(context.Background(), "YOASOBI", "")
		if err != nil {
			log.Fatal(err)
		}
		fmt.Println(api.Source, "搜索成功，返回谱面集数量", len(sets))
		return
	}
	// Lock one instance per portable directory using a loopback listener.
	var saved int
	if err = read("port.json", &saved); err != nil {
		log.Fatal(err)
	}
	var ln net.Listener
	if saved > 0 {
		addr := "127.0.0.1:" + strconv.Itoa(saved)
		ln, err = net.Listen("tcp4", addr)
		if err != nil {
			probe := http.Client{Timeout: time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
			if res, e := probe.Head("http://" + addr + "/"); e == nil {
				res.Body.Close()
				if res.Header.Get("X-Playlist-Instance") == instanceID(dir) {
					openBrowser("http://" + addr)
					return
				}
			}
		}
	}
	if ln == nil {
		ln, err = net.Listen("tcp4", "127.0.0.1:0")
		if err != nil {
			log.Fatal(err)
		}
	}
	defer ln.Close()
	if err = save("port.json", ln.Addr().(*net.TCPAddr).Port); err != nil {
		log.Fatal(err)
	}
	a, err := initApp()
	if err != nil {
		log.Fatal(err)
	}
	a.origin = "http://" + ln.Addr().String()
	if paths := a.local.folders; a.local.automatic() {
		a.scanning = true
		go a.updateLocal(context.Background(), paths)
	}
	srv := http.Server{Handler: http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("X-Playlist-Instance", instanceID(dir))
		a.handle(w, r)
	}), ReadTimeout: 10 * time.Second, ReadHeaderTimeout: 5 * time.Second}
	go func() {
		if e := srv.Serve(ln); e != nil && e != http.ErrServerClosed {
			log.Fatal(e)
		}
	}()
	openBrowser(a.origin)
	ticker := time.NewTicker(10 * time.Second)
loop:
	for {
		select {
		case <-a.quit:
			break loop
		case <-ticker.C:
			a.mu.Lock()
			idle := !a.scanning && a.job == nil && time.Since(a.last) > 2*time.Minute
			a.mu.Unlock()
			if idle {
				break loop
			}
		}
	}
	a.mu.Lock()
	if a.job != nil {
		a.job.cancel()
	}
	a.mu.Unlock()
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	srv.Shutdown(ctx)
}
func instanceID(dir string) string { return fmt.Sprintf("%x", crc32.ChecksumIEEE([]byte(dir))) }
