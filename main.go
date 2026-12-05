package main

import (
	"embed"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"cmp"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"io/ioutil"
	"math/rand"
	"net"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"os/signal"
	"path"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"

	"github.com/briandowns/spinner"

	djvu "thumbnailer/go-djvu"
	libraw "thumbnailer/go-libraw"
	mobi "thumbnailer/go-mobi"
	mupdf "thumbnailer/go-mupdf"
	"thumbnailer/vips"
)

const (
	// file smaller than 10kb is served as is
	thumbMinSize = 10240

	// resize trigger
	resizeMinMpx = 14.7

	// raw: min. long side of an embedded preview to be shown in the lightbox, else the sensor data is decoded (half size);
	// low in favor of speed (older cameras embed previews of about 640 px)
	rawViewMinPx = 512
	// raw: min. long side of the half size decode (lightbox), else (small sensors) full size
	rawHalfMinPx = 1000

	// mupdf: max. concurrently open documents (each MuPDF context caches up to 256 MB), refer to openDoc()
	fzMaxDocs = 4

	// mupdf: render resolution (thumbnail range, image clip max., lightbox page) and lightbox image width
	fzThumbMinDpi = 36.0
	fzThumbMaxDpi = 300.0
	fzClipMaxDpi  = 1200.0
	fzViewDpi     = 144.0
	fzViewPx      = 1600.0

	// mupdf: min. page area fraction covered by an image to be considered an image page (cover) on pages with text
	fzImageMinFrac = 0.5

	// mupdf: a clipped image is trimmed if its content (non-white) covers less than this fraction
	fzTrimMaxFrac = 0.5

	// djvu: max. concurrently rendered documents, lightbox page box (pixels)
	djvuMaxDocs  = 4
	djvuViewW    = 1600
	djvuViewH    = 2400

	// djvu: max. per channel deviation for a page to be considered blank (refer to djvuBlank())
	djvuBlankTol = 4
)

var (
	//go:embed version.txt
	version string

	//go:embed static/*
	staticFS embed.FS

	cfg Config
	fzSem = make(chan struct{}, fzMaxDocs)
	djvuSem = make(chan struct{}, djvuMaxDocs)
	fileInfos []FileInfo
	pages     []Page
	dirInfos  = []DirInfo{}

	fileFormats = map[string]string{
		"avif": "img",
		"bmp" : "img",
		"gif" : "img",
		"heic": "img",
		"heif": "img",
		"hif" : "img",
		"ico" : "img",
		"j2k" : "img",
		"jfif": "img",
		"jp2" : "img",
		"jpe" : "img",
		"jpg" : "img",
		"jpeg": "img",
		"jxl" : "img",
		"png" : "img",
		"psd" : "img",
		"svg" : "img",
		"svgz": "img",
		"tga" : "img",
		"tif" : "img",
		"tiff": "img",
		"webp": "img",

		"azw" : "doc",
		"azw3": "doc",
		"azw4": "doc",
		"djv" : "doc",
		"djvu": "doc",
		"epub": "doc",
		"mobi": "doc",
		"pdb" : "doc",
		"pdf" : "doc",
		"prc" : "doc",

		"3fr" : "raw",
		"ari" : "raw",
		"arw" : "raw",
		"cap" : "raw",
		"cin" : "raw",
		"cr2" : "raw",
		"cr3" : "raw",
		"crw" : "raw",
		"dcr" : "raw",
		"dng" : "raw",
		"erf" : "raw",
		"fff" : "raw",
		"iiq" : "raw",
		"k25" : "raw",
		"kdc" : "raw",
		"mdc" : "raw",
		"mos" : "raw",
		"mrw" : "raw",
		"nef" : "raw",
		"nrw" : "raw",
		"orf" : "raw",
		"ori" : "raw",
		"pef" : "raw",
		"pxn" : "raw",
		"raf" : "raw",
		"raw" : "raw",
		"rw2" : "raw",
		"rwl" : "raw",
		"sr2" : "raw",
		"srf" : "raw",
		"srw" : "raw",
		"x3f" : "raw",
	}

	vipsJpegO = &vips.JpegsaveBufferOptions{ Q: 85, }

	// refer to resize trigger in imageHandler()
	Presets = map[string]Preset{
		"none": {enabled: false, width: 0},
		"hd"  : {enabled: true,  width: 1920},
		"4k"  : {enabled: true,  width: 3840},
	}
)

type Preset struct {
	enabled bool
	width   int
}

type Config struct {
	cd		bool
	fit		bool
	flat    bool
	ip      string
	lsd     bool
	open	bool
	port    uint
	ps      uint
	pstr    string
	resize  Preset
	sa      bool
	sd      bool
	sh      bool
	verbose bool
	version bool
	width   uint
}

type ContextData struct {
	Id int `json:"id"`
}

type FileInfo struct {
	isFile  bool
	ID      int
	cPage   int
	modTime	int64
	mpx     float64
	cType	string
	Path    string
	Name    string
}

// a page renders fileInfos[start:end]
type Page struct {
	start    int
	end      int
	cont     int  // index of the folder continued from the previous page (heading repeated), -1 if none
	contPrev bool // first thumbnail group continues from the previous page (lightbox navigation)
}

// folder index for the menu, refer to /dirs
type DirInfo struct {
	Id    int    `json:"id"`
	Path  string `json:"path"`
	Count int    `json:"count"`
	Page  int    `json:"page"`
}

type EpubItem struct {
	Href       string `xml:"href,attr"`
	ID         string `xml:"id,attr"`
	MediaType  string `xml:"media-type,attr"`
	Properties string `xml:"properties,attr"` // EPUB3, such as "cover-image"
}

type EpubManifest struct {
	Items []EpubItem `xml:"item"`
}

type EpubMetadata struct {
	Meta []struct {
		Name    string `xml:"name,attr"`
		Content string `xml:"content,attr"`
	} `xml:"meta"`
}

type EpubOPF struct {
	Metadata EpubMetadata `xml:"metadata"`
	Manifest EpubManifest `xml:"manifest"`
}

type EpubOPFSimple struct {
	XMLName  xml.Name `xml:"package"`
	Manifest EpubManifest `xml:"manifest"`
}

func normExt(path string) string {
	ext := strings.ToLower(filepath.Ext(path))
	if len(ext) > 0 && ext[0] == '.' {
		return ext[1:]
	}
	return ext
}

// dirFile is a media file as listed by listDir (refer to walk_windows.go, walk_other.go)
type dirFile struct {
	name  string
	cType string
	mod   int64 // mod time (unix), if requested
}

// dirNode is a scanned folder: its media files and subfolders, each in display order
type dirNode struct {
	path  string
	files []dirFile
	dirs  []*dirNode
}

// scan progress: folders read, media files found
var scanned struct{ dirs, files atomic.Int64 }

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

// sortByDate sorts by mod time if configured (-sd, -sa); stable, equal times keep their order (by name)
func sortByDate[T any](s []T, mod func(T) int64) {
	if cfg.sd || cfg.sa {
		slices.SortStableFunc(s, func(a, b T) int {
			if cfg.sd {
				return cmp.Compare(mod(b), mod(a))
			}
			return cmp.Compare(mod(a), mod(b))
		})
	}
}

// scan lists the tree below n. Subfolders are scanned in parallel, bounded by sem (inline once all
// workers are busy); the tree keeps the order. Unreadable subfolders (typically "Access denied.") are skipped.
func (n *dirNode) scan(sem chan struct{}) error {
	dirs, files, err := listDir(n.path, cfg.sa || cfg.sd)
	if err != nil {
		return err
	}
	scanned.dirs.Add(1)
	scanned.files.Add(int64(len(files)))

	if !cfg.flat {
		if cfg.sh {
			rand.Shuffle(len(files), func(i, j int) { files[i], files[j] = files[j], files[i] })
		} else {
			sortByName(files, func(f dirFile) string { return f.name })
			sortByDate(files, func(f dirFile) int64 { return f.mod })
		}
	}
	n.files = files

	if cfg.cd {
		return nil
	}
	sortByName(dirs, func(d string) string { return d })
	var wg sync.WaitGroup
	for _, d := range dirs {
		sub := &dirNode{path: filepath.Join(n.path, d)}
		n.dirs = append(n.dirs, sub)
		select {
		case sem <- struct{}{}:
			wg.Go(func() { sub.scan(sem); <-sem })
		default:
			sub.scan(sem)
		}
	}
	wg.Wait()
	return nil
}

// flatten appends the tree to fileInfos (folders without media are skipped), returns the folder count
func (n *dirNode) flatten() (dcnt uint) {
	if len(n.files) > 0 {
		dcnt++
		fileInfos = append(fileInfos, FileInfo{ID: len(fileInfos), Path: n.path})
		for _, f := range n.files {
			fileInfos = append(fileInfos, FileInfo{ID: len(fileInfos), isFile: true, Path: filepath.Join(n.path, f.name), Name: f.name, cType: f.cType, modTime: f.mod})
		}
	}
	for _, d := range n.dirs {
		dcnt += d.flatten()
	}
	return dcnt
}

func walkDir(root string, d chan struct{}) (uint, error) {
	defer close(d)

	if inf, err := os.Stat(root); err != nil || !inf.IsDir() {
		return 0, errors.New("invalid path (not a directory)")
	}
	tree := &dirNode{path: root}
	if err := tree.scan(make(chan struct{}, runtime.NumCPU())); err != nil {
		return 0, err
	}
	dcnt := tree.flatten()

	if cfg.flat {
		if cfg.sh {
			rand.Shuffle(len(fileInfos), func(i, j int) { fileInfos[i], fileInfos[j] = fileInfos[j], fileInfos[i] })
		} else {
			sortByName(fileInfos, func(f FileInfo) string { return f.Path })
			sortByDate(fileInfos, func(f FileInfo) int64 { return f.modTime })
		}
		for i := range fileInfos {
			fileInfos[i].ID = i
		}
	}

	return dcnt, nil
}

// splits fileInfos into pages of up to size files (0: single page); a folder starts a new page unless it fits
// onto the current one, a folder larger than a page is split (its heading repeated on the following pages)
func paginate(size int) {
	cur := Page{cont: -1}
	n, dir := 0, -1

	brk := func(i int, cont int) {
		cur.end = i
		pages = append(pages, cur)
		// without folder headings, consecutive thumbnail groups render as one
		cur = Page{start: i, cont: cont, contPrev: cont >= 0 || cfg.flat || !cfg.lsd}
		n = 0
	}

	for i, itm := range fileInfos {
		if !itm.isFile {
			if cfg.flat { continue }

			g := 0
			for j := i + 1; j < len(fileInfos) && fileInfos[j].isFile; j++ { g++ }
			if size > 0 && n > 0 && n+g > size {
				brk(i, -1)
			}
			dir = i
			dirInfos = append(dirInfos, DirInfo{Id: itm.ID, Path: itm.Path, Count: g, Page: len(pages) + 1})
			continue
		}
		if size > 0 && n == size {
			c := -1
			if !cfg.flat { c = dir }
			brk(i, c)
		}
		n++
	}
	cur.end = len(fileInfos)
	pages = append(pages, cur)
}

func getEpubCoverImage(fp string) ([]byte, error) {
	var coverImageHref string

	var opf  EpubOPF
	var opfs EpubOPFSimple

	var opfFile        *zip.File
	var coverImageFile *zip.File

	hepubf, err := os.Open(fp)
	if err != nil {
		return nil, err
	}
	defer hepubf.Close()

	fileInfo, err := hepubf.Stat()
	if err != nil {
		return nil, err
	}
	zipReader, err := zip.NewReader(hepubf, fileInfo.Size())
	if err != nil {
		return nil, err
	}

	for _, f := range zipReader.File {
		ext := filepath.Ext(f.Name)
		if ext == ".opf" {
			opfFile = f
			break
		}
	}

	if opfFile == nil {
		return nil, errors.New("no opf")
	}

	hopf, err := opfFile.Open()
	if err != nil {
		return nil, err
	}
	defer hopf.Close()

	bval, _ := ioutil.ReadAll(hopf)

	// stripping <?xml..?> is required to Unmarshal properly
	cleanXML := string(bval)
	if strings.HasPrefix(cleanXML, "<?") {
		cleanXML = strings.SplitN(cleanXML, "?>", 2)[1]
		bval = []byte(cleanXML)
	}

	err = xml.Unmarshal(bval, &opf)
	if err != nil {
		xml.Unmarshal(bval, &opfs)
		opf = EpubOPF{
			Manifest: opfs.Manifest,
			Metadata: EpubMetadata{},
		}
	}

	for _, item := range opf.Manifest.Items { // prio 0: EPUB3 manifest property
		if slices.Contains(strings.Fields(item.Properties), "cover-image") && strings.HasPrefix(item.MediaType, "image") {
			coverImageHref, _ = url.QueryUnescape(item.Href)
			break
		}
	}

	if coverImageHref == "" && len(opf.Metadata.Meta) > 0 { // prio 1: EPUB2 metadata ref
		for _, meta := range opf.Metadata.Meta {
			if meta.Name == "cover" {
				coverImageHref = meta.Content
				break
			}
		}

		found := false
		for _, item := range opf.Manifest.Items {
			if coverImageHref != "" && item.ID == coverImageHref && strings.HasPrefix(item.MediaType, "image") {
				coverImageHref, _ = url.QueryUnescape(item.Href)
				found = true
				break
			}
		}
		if !found {
			coverImageHref = ""
		}
	}

	if coverImageHref == "" { // prio 2: naming convention
		for _, item := range opf.Manifest.Items {
			if !strings.HasPrefix(item.MediaType, "image") { continue }
			if strings.Contains(strings.ToLower(item.ID), "cover") || strings.Contains(strings.ToLower(item.Href), "cover") {
				coverImageHref, _ = url.QueryUnescape(item.Href)
				break
			}
		}
	}

	if coverImageHref == "" { // prio 3: first image item
		for _, item := range opf.Manifest.Items {
			if strings.HasPrefix(item.MediaType, "image") {
				coverImageHref, _ = url.QueryUnescape(item.Href)
				break
			}
		}
	}

	if coverImageHref != "" {
		// hrefs are relative to the opf: exact match first, substring match as a fallback
		coverPath := path.Join(path.Dir(opfFile.Name), coverImageHref)
		for _, f := range zipReader.File {
			if f.Name == coverPath {
				coverImageFile = f
				break
			}
		}
		if coverImageFile == nil {
			for _, f := range zipReader.File {
				if strings.Contains(f.Name, coverImageHref) {
					coverImageFile = f
					break
				}
			}
		}
	}

	if coverImageFile == nil {
		return nil, errors.New("404")
	}

	hcif, err := coverImageFile.Open()
	if err != nil {
		return nil, err
	}
	defer hcif.Close()

	imgBuf, err := ioutil.ReadAll(hcif)
	if err != nil {
		return nil, err
	}

	return imgBuf, nil
}

func getVipsPdfImage(pdfPath string, id int) ([]byte, error) {
	var img *vips.Image

	opts := vips.DefaultPdfloadOptions()
	opts.Page = 0

	img, err := vips.NewPdfload(pdfPath, opts)
	if err != nil {
		return nil, err
	}
	defer img.Close()

	loadopts := &vips.ThumbnailImageOptions{ Height: 5000, }
	err = img.ThumbnailImage(int(cfg.width), loadopts)
	if err != nil {
		return nil, err
	}

	thumbnailBuf, err := img.JpegsaveBuffer(vipsJpegO)
	if err != nil {
		return nil, err
	}

	return thumbnailBuf, nil
}

// openDoc opens a document (MuPDF) within the concurrency limit; call the returned release when done.
// Each document owns a separate MuPDF context with locking, distinct documents are safe to use concurrently;
// a single document must not be shared across goroutines.
func openDoc(fp string) (*mupdf.Doc, func(), error) {
	fzSem <- struct{}{}
	doc, err := mupdf.Open(fp)
	if err != nil {
		<-fzSem
		return nil, nil, err
	}
	return doc, func() {
		doc.Close()
		<-fzSem
	}, nil
}

// docImagePage inspects page p, ok if the page is an image page (such as a cover): an image on a page
// without text (regardless of the image's layout size), or an image covering most of a page with text
func docImagePage(doc *mupdf.Doc, p int) (mupdf.PageInfo, bool, error) {
	pi, err := doc.PageInfo(p)
	if err != nil {
		return pi, false, err
	}
	return pi, !pi.Image.Empty() && (!pi.HasText || pi.ImageFrac >= fzImageMinFrac), nil
}

// docImageDpi returns the render resolution for an image clip of the given width (points) targeting
// targetPx pixels, but no more than the image's native resolution
func docImageDpi(pi mupdf.PageInfo, targetPx float64) float64 {
	dpi := targetPx * 72 / pi.Image.Dx()
	if pi.ImageDpi > 0 {
		dpi = min(dpi, pi.ImageDpi)
	}
	return min(max(dpi, fzThumbMinDpi), fzClipMaxDpi)
}

// docPageToVips renders page p at dpi into a vips image (RGB), limited to clip (points) unless empty;
// a clipped image mostly made up of white padding (such as a small cover on a white canvas) is trimmed
func docPageToVips(doc *mupdf.Doc, p int, dpi float64, clip mupdf.Rect) (*vips.Image, error) {
	buf, w, h, err := doc.Render(p, dpi, clip)
	if err != nil {
		return nil, err
	}
	vi, err := vips.NewImageFromMemory(buf, w, h, 3)
	if err != nil {
		return nil, err
	}

	if !clip.Empty() {
		left, top, tw, th, err := vi.FindTrim(nil)
		if err == nil && tw > 0 && th > 0 && float64(tw*th) < fzTrimMaxFrac*float64(w*h) {
			if err := vi.ExtractArea(left, top, tw, th); err != nil {
				vi.Close()
				return nil, err
			}
		}
	}
	return vi, nil
}

func getMupdfDocImage(fp string, id int) ([]byte, error) {
	doc, release, err := openDoc(fp)
	if err != nil {
		return nil, err
	}
	defer release()

	// following a very basic approach assuming cover representation within the first 2 pages:
	// the first image page wins, otherwise the first non-blank page is used as is (such as a textual title page)
	// pages are loaded individually, only laying out their chapter (instead of the entire document)
	var pi mupdf.PageInfo
	p, isImage, hasText := 0, false, false
	for i := 0; i < 2; i++ {
		info, ok, err := docImagePage(doc, i)
		if err != nil {
			if i == 0 {
				return nil, err
			}
			break
		}
		if ok {
			p, pi, isImage = i, info, true
			break
		}
		if !hasText && (info.HasText || i == 0) { // blank first page is replaced by a textual one
			p, pi, hasText = i, info, info.HasText
		}
	}
	fileInfos[id].cPage = p

	// image pages are clipped to the image; render at about twice the thumbnail width
	// (in points; 72 dpi) leaving headroom for downscaling
	var clip mupdf.Rect
	dpi := fzThumbMaxDpi
	if isImage {
		clip = pi.Image
		dpi = docImageDpi(pi, 2*float64(cfg.width))
	} else if pi.W > 0 {
		dpi = min(max(2*float64(cfg.width)*72/pi.W, fzThumbMinDpi), fzThumbMaxDpi)
	}

	vi, err := docPageToVips(doc, p, dpi, clip)
	if err != nil {
		return nil, err
	}
	defer vi.Close()

	if err := vi.ThumbnailImage(int(cfg.width), &vips.ThumbnailImageOptions{ Height: 5000, }); err != nil {
		return nil, err
	}

	return vi.JpegsaveBuffer(vipsJpegO)
}

// djvuBlank reports whether a packed RGB render is a single flat colour (such as a placeholder page);
// scans carry noise, hence only (nearly) exact matches count
func djvuBlank(buf []byte) bool {
	if len(buf) < 3 {
		return true
	}
	for i := 3; i < len(buf); i++ {
		if d := int(buf[i]) - int(buf[i%3]); d > djvuBlankTol || d < -djvuBlankTol {
			return false
		}
	}
	return true
}

// getDjvuImage renders the cover page fit within maxW x maxH pixels: the first page, unless blank
// (then the second); the page is kept in fileInfos[id].cPage. As a thumbnail it is rendered at about
// twice the thumbnail width, leaving headroom for downscaling
func getDjvuImage(fp string, id int, maxW, maxH int, thumbnail bool) ([]byte, error) {
	djvuSem <- struct{}{}
	p := fileInfos[id].cPage
	buf, w, h, err := djvu.Render(fp, p, maxW, maxH)
	if err == nil && p == 0 && djvuBlank(buf) {
		if b, bw, bh, err := djvu.Render(fp, 1, maxW, maxH); err == nil {
			buf, w, h = b, bw, bh
			fileInfos[id].cPage = 1
		}
	}
	<-djvuSem
	if err != nil {
		return nil, err
	}

	vi, err := vips.NewImageFromMemory(buf, w, h, 3)
	if err != nil {
		return nil, err
	}
	defer vi.Close()

	if thumbnail {
		if err := vi.ThumbnailImage(int(cfg.width), &vips.ThumbnailImageOptions{ Height: 5000, }); err != nil {
			return nil, err
		}
	}

	return vi.JpegsaveBuffer(vipsJpegO)
}

func getMobiCoverImage(fp string) ([]byte, error) {
	m, err := mobi.Open(fp)
	if err != nil {
		return nil, err
	}
	defer m.Close()

	buf, _, err := m.Cover()
	if err != nil {
		return nil, err
	}

	return buf, nil
}

// getRawImage returns a camera raw file as jpeg (upright), scaled to the thumbnail width,
// or for the lightbox fit within the resize preset (a cap only): its embedded preview if large enough,
// else the sensor data decoded by LibRaw, at half size unless that falls short of the min. size;
// on error the caller falls back to libvips (dcrawload: slow, dark)
var errRawPreview = errors.New("raw: embedded preview too small")

func getRawImage(fp string, id int, thumbnail bool) ([]byte, error) {
	minPx, halfMinPx := rawViewMinPx, rawHalfMinPx
	if thumbnail {
		minPx, halfMinPx = int(cfg.width), int(cfg.width)
	}

	p, err := libraw.GetPreview(fp)
	if err == nil && max(p.Width, p.Height) < min(minPx, max(p.RawWidth, p.RawHeight)) {
		err = errRawPreview
	}
	if err != nil { // sensor data
		half := p == nil || max(p.RawWidth, p.RawHeight) / 2 >= halfMinPx // size unknown without a preview
		if p, err = libraw.Decode(fp, half); err != nil {
			return nil, err
		}
	}
	if thumbnail { fileInfos[id].mpx = float64(p.RawWidth * p.RawHeight) / 1000000.0 }

	var img *vips.Image
	if p.JPEG {
		img, err = vips.NewImageFromBuffer(p.Data, nil)
	} else {
		img, err = vips.NewImageFromMemory(p.Data, p.Width, p.Height, p.Bands)
	}
	if err != nil {
		return nil, err
	}
	defer img.Close()

	// upright: an orientation tag of the jpeg itself takes precedence over the camera's
	rotated := true
	if o, _ := img.GetInt("orientation"); o > 1 {
		err = img.Autorot(nil)
	} else if a, ok := map[int]vips.Angle{3: vips.AngleD180, 5: vips.AngleD270, 6: vips.AngleD90}[p.Flip]; ok {
		err = img.Rot(a)
	} else {
		rotated = false
	}
	if err != nil {
		return nil, err
	}

	switch {
	case thumbnail:
		err = img.ThumbnailImage(int(cfg.width), &vips.ThumbnailImageOptions{ Height: 5000, NoRotate: true })
	case cfg.resize.enabled && max(img.Width(), img.Height()) > cfg.resize.width:
		err = img.ThumbnailImage(cfg.resize.width, &vips.ThumbnailImageOptions{ Height: cfg.resize.width, NoRotate: true })
	case p.JPEG && !rotated:
		return p.Data, nil // as is
	}
	if err != nil {
		return nil, err
	}

	return img.JpegsaveBuffer(vipsJpegO)
}

func getVipsFromFile(fp string, id int, thumbnail bool, resize bool) ([]byte, string, error) {
	// peek
	_img, err := vips.NewImageFromFile(fp, nil)
	if err != nil {
		return nil, "", err
	}

	w := _img.Width()
	h := _img.Height()
	f := _img.Format()

	// raw (dcrawload): the camera orientation is only tagged, neither applied on load nor by thumbnail
	orient := 0
	if fileInfos[id].cType == "raw" {
		orient, _ = _img.GetInt("orientation")
	}

	if thumbnail { fileInfos[id].mpx = float64(w * h) / 1000000.0 }
	_img.Close()

	if f == "svg" {
		buf, _ := os.ReadFile(fp)
		if bytes.HasPrefix(buf, []byte{0x1f, 0x8b}) { // svgz: served decompressed
			zr, err := gzip.NewReader(bytes.NewReader(buf))
			if err != nil {
				return nil, "", err
			}
			if buf, err = io.ReadAll(zr); err != nil {
				return nil, "", err
			}
		}
		return buf, "image/svg+xml", nil
	}

	fi, _ := os.Stat(fp)
	if fi.Size() < thumbMinSize {
		// magick: not displayed by browsers (psd, tga), except bmp
		isComplex := (f == "jxl" || f == "jp2k" || f == "tiff" || f == "heif" ||
			(f == "magick" && strings.ToLower(filepath.Ext(fp)) != ".bmp"))
		if !isComplex {
			buf, err := os.ReadFile(fp)
			return buf, "", err
		}
	}

	if thumbnail {
		w = int(cfg.width)
	} else if resize {
		if (h > w) {
			w = int(float64(cfg.resize.width) / float64(h) * float64(w))
		} else {
			w = cfg.resize.width
		}
	} else { // retry (without resize)
		w = 0
	}

	var img *vips.Image

	if w > 0 {
		loadopts := &vips.ThumbnailOptions{ Height: 5000 }
		if orient > 1 {
			loadopts.NoRotate = true
			if orient >= 5 && thumbnail { // axes swapped by the rotation below: fit the height
				w, loadopts.Height = 5000, w
			}
		}
		img, err = vips.NewThumbnail(fp, w, loadopts)
	} else {
		// sequential | https://www.libvips.org/API/8.17/enum.Access.html
		loadopts := &vips.LoadOptions{ Access: 1 }
		img, err = vips.NewImageFromFile(fp, loadopts)
	}

	if err != nil {
		return nil, "", err
	}
	defer img.Close()

	if orient > 1 {
		if err = img.Autorot(nil); err != nil {
			return nil, "", err
		}
	}

	thumbnailBuf, err := img.JpegsaveBuffer(vipsJpegO)
	if err != nil {
		return nil, "", err
	}

	return thumbnailBuf, "", nil
}

func getVipsFromBuffer(buf []byte, resize bool) ([]byte, error) {

	if len(buf) < thumbMinSize {
		return buf, nil
	}

	if resize {
		loadopts := &vips.ThumbnailBufferOptions{ Height: 5000, }
		img, err := vips.NewThumbnailBuffer(buf, int(cfg.width), loadopts)
		if err != nil {
			return nil, err
		}
		defer img.Close()

		thumbnailBuf, err := img.JpegsaveBuffer(vipsJpegO)
		if err != nil {
			return nil, err
		}

		return thumbnailBuf, nil
	}

	img, err := vips.NewImageFromBuffer(buf, nil)
	if err != nil {
		return nil, err
	}
	defer img.Close()

	thumbnailBuf, err := img.JpegsaveBuffer(vipsJpegO)
	if err != nil {
		return nil, err
	}

	return thumbnailBuf, nil
}

func generateThumbnail(id int) ([]byte, string, error) {
	fp := fileInfos[id].Path
	ext := strings.ToLower(filepath.Ext(fp))

	var thumbnailBuf []byte
	var ct string = "image/jpeg"

	if fileInfos[id].cType == "raw" {
		if buf, err := getRawImage(fp, id, true); err == nil {
			return buf, ct, nil
		}
	}

	switch ext {
	case ".epub":
		buf, err := getEpubCoverImage(fp)
		if err != nil {
			thumbnailBuf, err = getMupdfDocImage(fp, id)
			if err != nil {
				return nil, ct, err
			}
			return thumbnailBuf, ct, nil
		}
		thumbnailBuf, err = getVipsFromBuffer(buf, true)
		if err != nil {
			return nil, ct, err
		}

	case ".mobi", ".azw3", ".azw", ".azw4", ".pdb", ".prc":
		buf, err := getMobiCoverImage(fp)
		if err != nil {
			thumbnailBuf, err = getMupdfDocImage(fp, id)
			if err != nil {
				return nil, ct, err
			} 
			return thumbnailBuf, ct, nil
		}
		thumbnailBuf, err = getVipsFromBuffer(buf, true)
		if err != nil {
			return nil, ct, err
		}

	case ".pdf":
		var err error
		thumbnailBuf, err = getVipsPdfImage(fp, id)
		if err != nil {
			return nil, ct, err
		}

	case ".djvu", ".djv":
		var err error
		thumbnailBuf, err = getDjvuImage(fp, id, 2*int(cfg.width), 0, true)
		if err != nil {
			return nil, ct, err
		}

	default:
		var err error
		thumbnailBuf, ct, err = getVipsFromFile(fp, id, true, false)
		if err != nil {
			return nil, ct, err
		}
	}

	return thumbnailBuf, ct, nil
}

func open(url string) error {
	var cmd string
	var args []string

	switch runtime.GOOS {
	case "windows":
		cmd = "cmd"
		args = []string{"/c", "start"}
	case "darwin":
		cmd = "open"
	default: // "linux", "*bsd"
		cmd = "xdg-open"
	}
	args = append(args, url)
	return exec.Command(cmd, args...).Start()
}

func openWithDefaultApp(path string) error {
	var cmd *exec.Cmd

	switch runtime.GOOS {
	case "windows":
		cmd = exec.Command("rundll32.exe", "url.dll,FileProtocolHandler", path)
	case "darwin":
		cmd = exec.Command("open", path)
	case "linux", "freebsd", "openbsd", "netbsd":
		cmd = exec.Command("xdg-open", path)
	default:
		return fmt.Errorf("unsupported platform: %s", runtime.GOOS)
	}

	return cmd.Start()
}

func contextHandler(w http.ResponseWriter, r *http.Request) {
	if r.Method != http.MethodPost {
		http.Error(w, "Invalid request method", http.StatusMethodNotAllowed)
		return
	}

	var data ContextData
	err := json.NewDecoder(r.Body).Decode(&data)
	if err != nil {
		http.Error(w, "Invalid JSON", http.StatusBadRequest)
		return
	}

	err = openWithDefaultApp(fileInfos[data.Id].Path)
	if err != nil {
		http.Error(w, "Error opening file: "+err.Error(), http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"status": "success"}`))
}

func imageHandler(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/image/"))
	fp := fileInfos[id].Path

	// the default mode is trusting the file extension and serving the image as is
	// if the browser detects a load error then a single retry is attempted
	// ex. heic file.png won't be working per default
	var imgBuf []byte
	var err error
	var retry bool
	var jump bool

	if r.URL.Query().Get("retry") != "" {
		retry = true
	}

_init:
	// mupdf retry, such as no image (textual only) in epub, via case redirect
	ext := ".__fz__"
	if !jump {
		ext = strings.ToLower(filepath.Ext(fp))
	}

	switch ext {
	case ".epub":
		imgBuf, err = getEpubCoverImage(fp)
		if err != nil { // fz retry
			jump = true
			goto _init
		}

	case ".mobi", ".azw3", ".azw", ".azw4", ".pdb", ".prc":
		imgBuf, err = getMobiCoverImage(fp)
		if err != nil { // fz retry
			jump = true
			goto _init
		}

	case ".pdf":
		var vi *vips.Image

		opts := vips.DefaultPdfloadOptions()
		opts.Page = fileInfos[id].cPage
		opts.Dpi = 144

		vi, err := vips.NewPdfload(fp, opts)
		if err != nil {
			http.Error(w, "Unable to open document: "+err.Error(), http.StatusInternalServerError)
			return
		}
		defer vi.Close()

		imgBuf, err = vi.JpegsaveBuffer(vipsJpegO)
		if err != nil {
			http.Error(w, "Unable to extract image: "+err.Error(), http.StatusInternalServerError)
			return
		}

	case ".djvu", ".djv":
		imgBuf, err = getDjvuImage(fp, id, djvuViewW, djvuViewH, false)
		if err != nil {
			http.Error(w, "Unable to extract image: "+err.Error(), http.StatusInternalServerError)
			return
		}

	case ".__fz__":
		doc, release, err := openDoc(fp)
		if err != nil {
			http.Error(w, "Unable to open document: "+err.Error(), http.StatusInternalServerError)
			return
		}
		defer release()

		// image pages are clipped to the image, rendered up to its native resolution
		p := fileInfos[id].cPage
		dpi, clip := fzViewDpi, mupdf.Rect{}
		if pi, ok, err := docImagePage(doc, p); err == nil && ok {
			clip = pi.Image
			dpi = docImageDpi(pi, fzViewPx)
		}

		vi, err := docPageToVips(doc, p, dpi, clip)
		if err != nil {
			http.Error(w, "Unable to extract image: "+err.Error(), http.StatusInternalServerError)
			return
		}
		defer vi.Close()

		imgBuf, err = vi.JpegsaveBuffer(vipsJpegO)
		if err != nil {
			http.Error(w, "Unable to extract image: "+err.Error(), http.StatusInternalServerError)
			return
		}

	default: // image
		if fileInfos[id].cType == "raw" {
			if imgBuf, err = getRawImage(fp, id, false); err == nil {
				break
			}
			imgBuf, retry = nil, true // sensor data
		}
		if cfg.resize.enabled || retry {
			if fileInfos[id].mpx > resizeMinMpx {
				imgBuf, _, err = getVipsFromFile(fp, id, false, true)
			} else if retry {
				imgBuf, _, err = getVipsFromFile(fp, id, false, false)
			} else {
				goto _switch
			}
			if err != nil {
				http.Error(w, "Unable to serve image: "+err.Error(), http.StatusInternalServerError)
				return
			}
		}
	}

_switch:
	// content type is determined by the browser, but we set it anyway
	switch ext {
	case ".png":
		w.Header().Set("Content-Type", "image/png")
	case ".gif":
		w.Header().Set("Content-Type", "image/gif")
	case ".bmp":
		w.Header().Set("Content-Type", "image/bmp")
	case ".webp":
		w.Header().Set("Content-Type", "image/webp")
	case ".avif":
		w.Header().Set("Content-Type", "image/avif")
	case ".svg", ".svgz":
		w.Header().Set("Content-Type", "image/svg+xml")
	case ".tif", ".tiff":
		w.Header().Set("Content-Type", "image/tiff")
	default:
		w.Header().Set("Content-Type", "image/jpeg")
	}

	if imgBuf != nil {
		w.Write(imgBuf)
	} else {
		w.Header().Set("Cache-Control", "no-cache, no-store, must-revalidate")
		w.Header().Set("Pragma", "no-cache")
		w.Header().Set("Expires", "0")
		http.ServeFile(w, r, fp)
	}
}

func thumbnailHandler(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.Atoi(strings.TrimPrefix(r.URL.Path, "/thumbnail/"))

	buf, ct, err := generateThumbnail(id)
	if err != nil {
		http.Error(w, "Unable to generate thumbnail: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", ct)
	w.Write(buf)
}

// thousands formats n with thousands separators
func thousands(n int64) string {
	s := strconv.FormatInt(n, 10)
	for i := len(s) - 3; i > 0; i -= 3 {
		s = s[:i] + "," + s[i:]
	}
	return s
}

func scanProgress() string {
	return fmt.Sprintf("%s files in %s folders", thousands(scanned.files.Load()), thousands(scanned.dirs.Load()))
}

// spin shows the indexing progress until d is closed
func spin(d <-chan struct{}) {
	s := spinner.New(spinner.CharSets[14], 100*time.Millisecond)
	s.PreUpdate = func(s *spinner.Spinner) { s.Suffix = " Indexing " + scanProgress() }

	// cursor tuning
	fmt.Print("\033[?25l")
	defer func() {
		fmt.Print("\033[?25h")
		s.Stop()
	}()

	s.Start()
	<-d
}

func main() {
	if len(os.Args) < 2 {
		fmt.Println("Not enough arguments. Provide a search path.")
		os.Exit(1)
	}

	flag.BoolVar(&cfg.cd, "cd", false, "current directory only (no recursion)")
	flag.BoolVar(&cfg.fit, "fit", true, "fit within viewport (vertical crop)")
	flag.BoolVar(&cfg.flat, "f", false, "flatten directory tree")
	flag.StringVar(&cfg.ip, "i", "localhost", "bind ip; empty string \"\" for all")
	flag.BoolVar(&cfg.lsd, "lsd", true, "list all directories (including empty)")
	flag.BoolVar(&cfg.open, "o", false, "open webbrowser")
	flag.UintVar(&cfg.port, "p", 8989, "bind port")
	flag.UintVar(&cfg.ps, "ps", 1000, "items per page (0: single page)")
	flag.StringVar(&cfg.pstr, "preset", "none", "resize preset: none, hd, 4k")
	flag.BoolVar(&cfg.sa, "sa", false, "sort files by mod time asc")
	flag.BoolVar(&cfg.sd, "sd", false, "sort files by mod time desc")
	flag.BoolVar(&cfg.sh, "sh", false, "shuffle files")
	flag.BoolVar(&cfg.version, "v", false, "print version")
	flag.BoolVar(&cfg.verbose, "vv", false, "debug print version")
	flag.UintVar(&cfg.width, "w", 250, "thumbnail width in pixels")
	flag.Parse()

	p, ok := Presets[strings.ToLower(cfg.pstr)]
	if !ok {
		fmt.Printf("unknown preset: %s\n", cfg.pstr)
		flag.Usage()
		os.Exit(2)
	}
	cfg.resize = p

	// vips init
	vips.Startup(&vips.Config{})
	defer vips.Shutdown()

	if cfg.version {
		fmt.Println(version)
		os.Exit(0)
	}
	if cfg.verbose {
		fmt.Printf("thumbnailer: %v\n", version)
		fmt.Println("libvips:", vips.Version)
		fmt.Println("libmobi:", mobi.Version())
		fmt.Println("LibRaw:", libraw.Version())
		fmt.Println("MuPDF:", mupdf.Version())
		fmt.Println("DjVuLibre:", djvu.Version())
		os.Exit(0)
	}

	if cfg.ip == "" { cfg.ip = "0.0.0.0" }
	addr := fmt.Sprintf("%s:%d", cfg.ip, cfg.port)
	// bind before indexing
	ln, err := net.Listen("tcp", addr)
	if err != nil {
		fmt.Print(err)
		os.Exit(1)
	}

	if cfg.flat { cfg.lsd = false }

	// spin while indexing
	   d := make(chan struct{})
	 res := make(chan uint)
	errc := make(chan error, 1)
	var dcnt uint
	start := time.Now()

	go func() {
		p, err := filepath.Abs(os.Args[len(os.Args)-1])
		if err != nil {
			errc <- err
			return
		}
		dcnt, err := walkDir(p, d)
		if err != nil {
			errc <- err
			return
		}
		res <- dcnt
	}()

	spin(d)
	select {
		case dcnt = <-res:
			fmt.Printf("\r\033[KIndexed %s (%.1f s)\n", scanProgress(), time.Since(start).Seconds())
		case err := <-errc:
			fmt.Println(err)
			os.Exit(1)
	}

	cssHidden := ""
	if !cfg.lsd || dcnt < 2 { cssHidden = " hidden" }

	paginate(int(cfg.ps))

	http.Handle("/static/", http.FileServer(http.FS(staticFS)))

	http.HandleFunc("/thumbnail/", thumbnailHandler)
	http.HandleFunc("/image/", imageHandler)
	http.HandleFunc("/context/", contextHandler)

	http.HandleFunc("/dirs", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(dirInfos)
	})

	// first, previous, position, next, last
	pager := func(k, n int) string {
		if n < 2 { return "" }
		link := func(p int, s, title string) string {
			if p < 1 || p > n || p == k {
				return fmt.Sprintf(`<span class="off">%s</span>`, s)
			}
			return fmt.Sprintf(`<a href="?page=%d" title="%s">%s</a>`, p, title, s)
		}
		return fmt.Sprintf(`<nav class="pager">%s%s<span class="pos">%d / %d</span>%s%s</nav>`,
			link(1, "&laquo;", "first"), link(k-1, "&lsaquo;", "previous"), k, n, link(k+1, "&rsaquo;", "next"), link(n, "&raquo;", "last"))
	}

	http.HandleFunc("/", func(w http.ResponseWriter, r *http.Request) {
		k := 1
		if v, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil { k = v }
		k = max(1, min(k, len(pages)))
		pg := pages[k-1]
		contNext := k < len(pages) && pages[k].contPrev

		w.Header().Set("Content-Type", "text/html")
		fmt.Fprintf(w, `<!doctype html>
<html>
<head>
<meta charset="utf-8" />
<meta name="viewport" content="width=device-width, initial-scale=1.0">
<title>thumbnailer</title>
<link rel="icon" type="image/x-icon" href="/static/favicon.ico">
<link rel="stylesheet" href="/static/style.css">
<script src="/static/script.js" defer></script>
<style>:root { --tile-w: %dpx; }</style>
`, cfg.width)

		fmt.Fprintf(w, `
</head>
<body data-width="%d" data-fit="%t" data-page="%d" data-cont-prev="%t" data-cont-next="%t">
<button type="button" class="menu-btn%s" id="menuBtn" title="Folders (m)" aria-expanded="false" aria-controls="menuPanel">&#9776;</button>
<div class="menu-overlay" id="menuOverlay"></div>
<nav class="menu-panel" id="menuPanel" aria-label="Folders">
	<input type="search" id="menuFilter" placeholder="filter" autocomplete="off" spellcheck="false" />
	<ul id="menuList"></ul>
</nav>
<div id="lightbox">
	<div id="lightboxClose">&#x2716;</div>
	<img id="lightboxImage" src="" />
</div>
<div id="btn-top"><a href="#" class="btn-top"></a></div>
<div id="btn-mode"><a href="javascript:void(0)"></a></div>
%s
`, cfg.width, cfg.fit, k, pg.contPrev, contNext, cssHidden, pager(k, len(pages)))

		first := true
		var last bool

		// folder continued from the previous page
		if pg.cont >= 0 && cfg.lsd {
			fmt.Fprintf(w, `<ul class="stretch"><li><div class="dir-container cont" data-dir="%d"><span>%s</span></div></li>`, fileInfos[pg.cont].ID, html.EscapeString(fileInfos[pg.cont].Path))
			first = false
		}

		for _, itm := range fileInfos[pg.start:pg.end] {
			if itm.isFile {
				if first {
					fmt.Fprint(w, `<ul class="flex">`)
					first = false
				} else if last != itm.isFile {
					fmt.Fprint(w, `</ul><ul class="flex">`)
				}
				last = itm.isFile

				if cfg.lsd {
					fmt.Fprintf(w, `<li tabindex="0"><img title="%s" data-id="%d" data-ct="%s" /><span class="name" hidden="until-found">%s</span></li>`, html.EscapeString(itm.Name), itm.ID, itm.cType, html.EscapeString(itm.Name))
				} else {
					fmt.Fprintf(w, `<li tabindex="0"><img title="%s" data-id="%d" data-ct="%s" /><span class="name" hidden="until-found">%s</span></li>`, html.EscapeString(itm.Path), itm.ID, itm.cType, html.EscapeString(itm.Name))
				}
			} else if cfg.lsd {
				if first {
					fmt.Fprint(w, `<ul class="stretch">`)
					first = false
				} else if last != itm.isFile {
					fmt.Fprint(w, `</ul><ul class="stretch">`)
				}
				last = itm.isFile

				fmt.Fprintf(w, `<li><div class="dir-container" id="%d" data-dir="%d"><span>%s</span></div></li>`, itm.ID, itm.ID, html.EscapeString(itm.Path))
			}
		}
		fmt.Fprint(w, `</ul></body></html>`)
	})

	c := make(chan os.Signal)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	go func() {
		if cfg.open {
			time.Sleep(250 * time.Millisecond)
			open(fmt.Sprintf("http://%s", addr))
		}
		<-c
		os.Exit(0)
	}()

	fmt.Printf("Server running on http://%s\nCtrl+c to exit\n", addr)
	http.Serve(ln, nil)
}
