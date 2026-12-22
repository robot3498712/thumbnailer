package main

import (
	"flag"
	"fmt"
	"net/http"
	"net/url"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// Settings are the options available in the web app. The defaults (command line, config file) apply unless a
// device has its own, kept in a cookie as query string: names as the flags, except for sort and seed.
type Settings struct {
	width  uint
	fit    bool
	preset string
	sort   string // name, or as the flags: sd, sa, sh
	seed   uint64 // shuffle order, 0: default
	flat   bool
	lsd    bool
	cd     bool
	ps     uint
}

const (
	minWidth = 16
	maxWidth = 4096
)

var (
	defaults   atomic.Pointer[Settings]
	defPath    atomic.Pointer[string] // default folder (absolute), nil if none
	defaultsMu sync.Mutex
)

func settingsCookie() string {
	return fmt.Sprintf("thumbnailer_set_%d", cfg.port) // cookies are shared across ports
}

func cfgSettings() *Settings {
	s := &Settings{ width: cfg.width, fit: cfg.fit, preset: strings.ToLower(cfg.pstr), sort: "name", flat: cfg.flat, lsd: cfg.lsd, cd: cfg.cd, ps: cfg.ps }
	switch {
	case cfg.sh: s.sort = "sh"
	case cfg.sd: s.sort = "sd"
	case cfg.sa: s.sort = "sa"
	}
	return s
}

// with returns s changed by the given values, invalid ones are ignored
func (s Settings) with(q url.Values) Settings {
	setBool := func(name string, p *bool) {
		if v, err := strconv.ParseBool(q.Get(name)); err == nil { *p = v }
	}
	if v, ok := parseWidth(q.Get("w")); ok { s.width = v }
	if v := q.Get("preset"); v != "" {
		if _, ok := Presets[v]; ok { s.preset = v }
	}
	switch v := q.Get("sort"); v {
	case "name", "sd", "sa", "sh": s.sort = v
	}
	if v, err := strconv.ParseUint(q.Get("seed"), 10, 64); err == nil { s.seed = v }
	if v, err := strconv.ParseUint(q.Get("ps"), 10, 31); err == nil { s.ps = uint(v) }
	setBool("fit", &s.fit)
	setBool("f", &s.flat)
	setBool("lsd", &s.lsd)
	setBool("cd", &s.cd)
	return s
}

func parseWidth(s string) (uint, bool) {
	v, err := strconv.ParseUint(s, 10, 32)
	return uint(v), err == nil && v >= minWidth && v <= maxWidth
}

func settingsOf(r *http.Request) Settings {
	s := *defaults.Load()
	if c, err := r.Cookie(settingsCookie()); err == nil {
		if q, err := url.ParseQuery(c.Value); err == nil { return s.with(q) }
	}
	return s
}

func (s Settings) view() ViewOpts {
	return ViewOpts{ sort: s.sort, seed: s.seed, flat: s.flat, cd: s.cd, ps: s.ps }
}

// flags returns the settings as flag values
func (s Settings) flags() map[string]string {
	return map[string]string{
		"w":      strconv.FormatUint(uint64(s.width), 10),
		"fit":    strconv.FormatBool(s.fit),
		"preset": s.preset,
		"sd":     strconv.FormatBool(s.sort == "sd"),
		"sa":     strconv.FormatBool(s.sort == "sa"),
		"sh":     strconv.FormatBool(s.sort == "sh"),
		"f":      strconv.FormatBool(s.flat),
		"lsd":    strconv.FormatBool(s.lsd),
		"cd":     strconv.FormatBool(s.cd),
		"ps":     strconv.FormatUint(uint64(s.ps), 10),
	}
}

func (s Settings) query() string {
	q := url.Values{ "sort": {s.sort} }
	for name, v := range s.flags() {
		if name != "sd" && name != "sa" && name != "sh" { q.Set(name, v) }
	}
	return q.Encode()
}

func setDefPath(path string) {
	if path == "" { return }
	if p, err := filepath.Abs(path); err == nil { defPath.Store(&p) }
}

func isDefPath(path string) bool {
	p := defPath.Load()
	if p == nil { return false }
	return *p == path || runtime.GOOS == "windows" && strings.EqualFold(*p, path)
}

// settingsHandler saves the posted settings as defaults: in effect at once, and in the config file;
// or (folder) just the current folder. Others can't be set, as they would become accessible.
func settingsHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, 4 << 10)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "Invalid request", http.StatusBadRequest)
		return
	}

	defaultsMu.Lock()
	defer defaultsMu.Unlock()

	s := *defaults.Load()
	root := ""
	opts := map[string]*string{}
	if r.PostForm.Get("folder") != "true" {
		s = s.with(r.PostForm)
		s.seed = 0
		for name, v := range s.flags() {
			opts[name] = nil
			if v != flag.Lookup(name).DefValue { opts[name] = &v }
		}
	} else {
		root = curIndex.Load().root
		if strings.ContainsAny(root, "\r\n") {
			http.Error(w, "Folder name not supported", http.StatusBadRequest)
			return
		}
		opts["path"] = &root
	}
	if cfg.file == "" {
		http.Error(w, "No config file", http.StatusInternalServerError)
		return
	}
	if err := updateConfig(cfg.file, opts); err != nil {
		fmt.Println("config:", err)
		http.Error(w, "Unable to write the config file", http.StatusInternalServerError)
		return
	}
	defaults.Store(&s)
	setDefPath(root)
	w.WriteHeader(http.StatusNoContent)
}

func rescanHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}
	x := curIndex.Load()
	if _, err := rescan(x, x.recursive); err != nil {
		http.Error(w, "Unable to index: "+err.Error(), http.StatusInternalServerError)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// stateHandler tells an open page whether its index is still the current one
func stateHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if r.URL.Query().Get("g") != curIndex.Load().gen {
		http.Error(w, "Outdated", http.StatusGone)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// fileOf looks up a file of the current index, otherwise responds with an error
func fileOf(w http.ResponseWriter, gen string, id int) *FileInfo {
	x := curIndex.Load()
	if gen != x.gen {
		http.Error(w, "Outdated", http.StatusGone)
		return nil
	}
	if id < 0 || id >= len(x.files) || !x.files[id].isFile {
		http.Error(w, "Not found", http.StatusNotFound)
		return nil
	}
	return &x.files[id]
}

// fileOfPath is fileOf for urls: <prefix><gen>/<id>
func fileOfPath(w http.ResponseWriter, r *http.Request, prefix string) *FileInfo {
	gen, s, _ := strings.Cut(strings.TrimPrefix(r.URL.Path, prefix), "/")
	id, err := strconv.Atoi(s)
	if err != nil { id = -1 }
	return fileOf(w, gen, id)
}
