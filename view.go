package main

import (
	"cmp"
	crand "crypto/rand"
	"errors"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
)

// Index is the result of a scan: folders (each followed by its media files) in name order. It isn't changed
// afterwards, ids (positions) are valid as long as gen is; sorting and paging is up to its views.
type Index struct {
	gen       string // part of the urls, as ids of another scan (or run) are meaningless
	root      string
	recursive bool
	files     []FileInfo
	seed      uint64 // default shuffle

	mu    sync.Mutex
	dated bool // all mod times known
	views []*View
}

// ViewOpts are the settings a view depends on
type ViewOpts struct {
	sort string // refer to Settings
	seed uint64
	flat bool
	cd   bool
	ps   uint
}

// View is an order of an index' items (ids), split into pages
type View struct {
	opts  ViewOpts
	order []int32
	pages []Page
	dirs  []DirInfo
}

// a page renders order[start:end]
type Page struct {
	start int
	end   int
	cont  int // id of the folder continued from the previous page (heading repeated), -1 if none
}

// number of views kept per index (devices may use different settings)
const maxViews = 8

var (
	curIndex atomic.Pointer[Index]
	scanMu   sync.Mutex
)

func newIndex(root string, recursive, mtime bool) (*Index, error) {
	root, err := filepath.Abs(root) // also cleans it, the path may be from the config file
	if err != nil { return nil, err }
	if inf, err := os.Stat(root); err != nil || !inf.IsDir() {
		return nil, errors.New("invalid path (not a directory)")
	}
	scanned.dirs.Store(0)
	scanned.files.Store(0)

	tree := &dirNode{path: root}
	if err := tree.scan(make(chan struct{}, runtime.NumCPU()), recursive, mtime); err != nil {
		return nil, err
	}
	x := &Index{ gen: crand.Text()[:10], root: root, recursive: recursive, seed: rand.Uint64() }
	x.files = make([]FileInfo, 0, scanned.dirs.Load()+scanned.files.Load())
	x.flatten(tree)
	return x, nil
}

// flatten appends the tree (folders without media are skipped)
func (x *Index) flatten(n *dirNode) {
	if len(n.files) > 0 {
		x.files = append(x.files, FileInfo{Path: n.path})
		for _, f := range n.files {
			x.files = append(x.files, FileInfo{isFile: true, Path: filepath.Join(n.path, f.name), Name: f.name, cType: f.cType, modTime: f.mod})
		}
	}
	for _, d := range n.dirs {
		x.flatten(d)
	}
}

// rescan replaces the index x, unless that happened meanwhile
func rescan(x *Index, recursive bool) (*Index, error) {
	scanMu.Lock()
	defer scanMu.Unlock()
	if cur := curIndex.Load(); cur != x { return cur, nil }

	x.mu.Lock()
	dated := x.dated
	x.mu.Unlock()

	n, err := newIndex(x.root, recursive, dated)
	if err != nil { return nil, err }
	curIndex.Store(n)
	return n, nil
}

// indexFor returns the current index; subfolders are added once a client asks for them (started with -cd)
func indexFor(s Settings) (*Index, error) {
	x := curIndex.Load()
	for !x.recursive && !s.cd {
		var err error
		if x, err = rescan(x, true); err != nil { return nil, err }
	}
	return x, nil
}

// loadDates reads the mod times the scan didn't come across at no cost
func (x *Index) loadDates() {
	if x.dated { return }
	x.dated = true

	var next atomic.Int64
	var wg sync.WaitGroup
	for range 2 * runtime.NumCPU() {
		wg.Go(func() {
			for {
				i := int(next.Add(1)) - 1
				if i >= len(x.files) { return }
				f := &x.files[i]
				if !f.isFile || f.modTime != modUnknown { continue }
				f.modTime = 0
				if fi, err := os.Stat(f.Path); err == nil { f.modTime = fi.ModTime().Unix() }
			}
		})
	}
	wg.Wait()
}

func (x *Index) view(o ViewOpts) *View {
	if o.sort != "sh" {
		o.seed = 0
	} else if o.seed == 0 {
		o.seed = x.seed
	}
	if !x.recursive { o.cd = false }

	x.mu.Lock()
	defer x.mu.Unlock()
	for _, v := range x.views {
		if v.opts == o { return v }
	}

	v := &View{ opts: o }
	v.build(x)
	v.paginate(x.files, int(o.ps))

	if len(x.views) == maxViews { x.views = slices.Delete(x.views, 0, 1) }
	x.views = append(x.views, v)
	return v
}

// build sets the order: files are sorted within their folder, or altogether (flat, without the folders)
func (v *View) build(x *Index) {
	o := v.opts
	if o.sort == "sd" || o.sort == "sa" { x.loadDates() }

	rnd := rand.New(rand.NewPCG(o.seed, 0))
	arrange := func(ids []int32) {
		switch o.sort {
		case "sh":
			rnd.Shuffle(len(ids), func(i, j int) { ids[i], ids[j] = ids[j], ids[i] })
		case "sd", "sa":
			sortByDate(ids, x.files, o.sort == "sd")
		}
	}

	v.order = make([]int32, 0, len(x.files))
	for i := 0; i < len(x.files); {
		if o.cd && x.files[i].Path != x.root { break } // the root folder comes first, if it has files

		if !o.flat { v.order = append(v.order, int32(i)) }
		start := len(v.order)
		for i++; i < len(x.files) && x.files[i].isFile; i++ { v.order = append(v.order, int32(i)) }
		if !o.flat { arrange(v.order[start:]) }
	}
	if o.flat {
		if o.sort != "sh" { sortByName(v.order, func(id int32) string { return x.files[id].Path }) }
		arrange(v.order)
	}
}

// splits the order into pages of up to size files (0: single page); a folder starts a new page unless it fits
// onto the current one, a folder larger than a page is split (its heading repeated on the following pages)
func (v *View) paginate(files []FileInfo, size int) {
	v.dirs = []DirInfo{}
	cur := Page{cont: -1}
	n, dir := 0, -1

	brk := func(i int, cont int) {
		cur.end = i
		v.pages = append(v.pages, cur)
		cur = Page{start: i, cont: cont}
		n = 0
	}

	for i, id := range v.order {
		if !files[id].isFile {
			g := 0
			for j := i + 1; j < len(v.order) && files[v.order[j]].isFile; j++ { g++ }
			if size > 0 && n > 0 && n+g > size {
				brk(i, -1)
			}
			dir = int(id)
			v.dirs = append(v.dirs, DirInfo{Id: dir, Path: files[id].Path, Count: g, Page: len(v.pages) + 1})
			continue
		}
		if size > 0 && n == size { brk(i, dir) }
		n++
	}
	cur.end = len(v.order)
	v.pages = append(v.pages, cur)
}

// pageOf returns the page (from 1) of an item, 1 if it isn't part of the view
func (v *View) pageOf(id int) int {
	i := slices.Index(v.order, int32(id))
	for k, p := range v.pages {
		if i >= p.start && i < p.end { return k + 1 }
	}
	return 1
}

// sortByName sorts case-insensitively, lower-casing each name once
func sortByName[T any](s []T, name func(T) string) {
	type keyed struct {
		key string
		v   T
	}
	k := make([]keyed, len(s))
	for i, v := range s {
		k[i] = keyed{strings.ToLower(name(v)), v}
	}
	slices.SortFunc(k, func(a, b keyed) int { return strings.Compare(a.key, b.key) })
	for i := range k {
		s[i] = k[i].v
	}
}

// sortByDate sorts by mod time; equal times keep their order (by name), via their position: faster than a stable sort
func sortByDate(ids []int32, files []FileInfo, desc bool) {
	type keyed struct {
		mod     int64
		pos, id int32
	}
	k := make([]keyed, len(ids))
	for i, id := range ids {
		k[i] = keyed{files[id].modTime, int32(i), id}
		if desc { k[i].mod = -k[i].mod }
	}
	slices.SortFunc(k, func(a, b keyed) int {
		if c := cmp.Compare(a.mod, b.mod); c != 0 { return c }
		return cmp.Compare(a.pos, b.pos)
	})
	for i := range k {
		ids[i] = k[i].id
	}
}
