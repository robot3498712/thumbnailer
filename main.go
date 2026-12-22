package main

import (
	"embed"
	"archive/zip"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"encoding/xml"
	"errors"
	"flag"
	"fmt"
	"html"
	"io"
	"io/ioutil"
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
	auth    bool
	cd		bool
	fit		bool
	file    string
	flat    bool
	hosts   string
	ip      string
	lsd     bool
	open	bool
	pass    *PassHash // config file only
	path    string
	port    uint
	ps      uint
	pstr    string
	sa      bool
	save    bool
	sd      bool
	setpass bool
	sh      bool
	verbose bool
	version bool
	width   uint
}

type ContextData struct {
	Gen string `json:"gen"`
	Id  int    `json:"id"`
}

// ImgReq is a requested image: the thumbnail width (thumbnails), the resize preset (lightbox)
type ImgReq struct {
	f      *FileInfo
	width  int
	resize Preset
}

type FileInfo struct {
	isFile  bool
	cPage   int
	modTime	int64
	mpx     float64
	cType	string
	Path    string
	Name    string
}

// folder index for the menu, refer to /dirs; the page depends on the view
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
	mod   int64 // mod time (unix), or modUnknown
}

// mod time not requested, and not available for free (refer to listDir, Index.loadDates)
const modUnknown = -1

// dirNode is a scanned folder: its media files and subfolders, each in name order
type dirNode struct {
	path  string
	files []dirFile
	dirs  []*dirNode
}

// scan progress: folders read, media files found
var scanned struct{ dirs, files atomic.Int64 }

// scan lists the tree below n. Subfolders are scanned in parallel, bounded by sem (inline once all
// workers are busy); the tree keeps the order. Unreadable subfolders (typically "Access denied.") are skipped.
func (n *dirNode) scan(sem chan struct{}, recursive, mtime bool) error {
	dirs, files, err := listDir(n.path, mtime)
	if err != nil {
		return err
	}
	scanned.dirs.Add(1)
	scanned.files.Add(int64(len(files)))

	sortByName(files, func(f dirFile) string { return f.name })
	n.files = files

	if !recursive {
		return nil
	}
	sortByName(dirs, func(d string) string { return d })
	var wg sync.WaitGroup
	for _, d := range dirs {
		sub := &dirNode{path: filepath.Join(n.path, d)}
		n.dirs = append(n.dirs, sub)
		select {
		case sem <- struct{}{}:
			wg.Go(func() { sub.scan(sem, recursive, mtime); <-sem })
		default:
			sub.scan(sem, recursive, mtime)
		}
	}
	wg.Wait()
	return nil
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

func getVipsPdfImage(pdfPath string, q ImgReq) ([]byte, error) {
	var img *vips.Image

	opts := vips.DefaultPdfloadOptions()
	opts.Page = 0

	img, err := vips.NewPdfload(pdfPath, opts)
	if err != nil {
		return nil, err
	}
	defer img.Close()

	loadopts := &vips.ThumbnailImageOptions{ Height: 5000, }
	err = img.ThumbnailImage(q.width, loadopts)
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

func getMupdfDocImage(fp string, q ImgReq) ([]byte, error) {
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
	q.f.cPage = p

	// image pages are clipped to the image; render at about twice the thumbnail width
	// (in points; 72 dpi) leaving headroom for downscaling
	var clip mupdf.Rect
	dpi := fzThumbMaxDpi
	if isImage {
		clip = pi.Image
		dpi = docImageDpi(pi, 2*float64(q.width))
	} else if pi.W > 0 {
		dpi = min(max(2*float64(q.width)*72/pi.W, fzThumbMinDpi), fzThumbMaxDpi)
	}

	vi, err := docPageToVips(doc, p, dpi, clip)
	if err != nil {
		return nil, err
	}
	defer vi.Close()

	if err := vi.ThumbnailImage(q.width, &vips.ThumbnailImageOptions{ Height: 5000, }); err != nil {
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
// (then the second); the page is kept in q.f.cPage. As a thumbnail it is rendered at about
// twice the thumbnail width, leaving headroom for downscaling
func getDjvuImage(fp string, q ImgReq, maxW, maxH int, thumbnail bool) ([]byte, error) {
	djvuSem <- struct{}{}
	p := q.f.cPage
	buf, w, h, err := djvu.Render(fp, p, maxW, maxH)
	if err == nil && p == 0 && djvuBlank(buf) {
		if b, bw, bh, err := djvu.Render(fp, 1, maxW, maxH); err == nil {
			buf, w, h = b, bw, bh
			q.f.cPage = 1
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
		if err := vi.ThumbnailImage(q.width, &vips.ThumbnailImageOptions{ Height: 5000, }); err != nil {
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

func getRawImage(fp string, q ImgReq, thumbnail bool) ([]byte, error) {
	minPx, halfMinPx := rawViewMinPx, rawHalfMinPx
	if thumbnail {
		minPx, halfMinPx = q.width, q.width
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
	if thumbnail { q.f.mpx = float64(p.RawWidth * p.RawHeight) / 1000000.0 }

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
		err = img.ThumbnailImage(q.width, &vips.ThumbnailImageOptions{ Height: 5000, NoRotate: true })
	case q.resize.enabled && max(img.Width(), img.Height()) > q.resize.width:
		err = img.ThumbnailImage(q.resize.width, &vips.ThumbnailImageOptions{ Height: q.resize.width, NoRotate: true })
	case p.JPEG && !rotated:
		return p.Data, nil // as is
	}
	if err != nil {
		return nil, err
	}

	return img.JpegsaveBuffer(vipsJpegO)
}

func getVipsFromFile(fp string, q ImgReq, thumbnail bool, resize bool) ([]byte, string, error) {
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
	if q.f.cType == "raw" {
		orient, _ = _img.GetInt("orientation")
	}

	if thumbnail { q.f.mpx = float64(w * h) / 1000000.0 }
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
		w = q.width
	} else if resize {
		if (h > w) {
			w = int(float64(q.resize.width) / float64(h) * float64(w))
		} else {
			w = q.resize.width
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

func getVipsFromBuffer(buf []byte, q ImgReq, resize bool) ([]byte, error) {

	if len(buf) < thumbMinSize {
		return buf, nil
	}

	if resize {
		loadopts := &vips.ThumbnailBufferOptions{ Height: 5000, }
		img, err := vips.NewThumbnailBuffer(buf, q.width, loadopts)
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

func generateThumbnail(q ImgReq) ([]byte, string, error) {
	fp := q.f.Path
	ext := strings.ToLower(filepath.Ext(fp))

	var thumbnailBuf []byte
	var ct string = "image/jpeg"

	if q.f.cType == "raw" {
		if buf, err := getRawImage(fp, q, true); err == nil {
			return buf, ct, nil
		}
	}

	switch ext {
	case ".epub":
		buf, err := getEpubCoverImage(fp)
		if err != nil {
			thumbnailBuf, err = getMupdfDocImage(fp, q)
			if err != nil {
				return nil, ct, err
			}
			return thumbnailBuf, ct, nil
		}
		thumbnailBuf, err = getVipsFromBuffer(buf, q, true)
		if err != nil {
			return nil, ct, err
		}

	case ".mobi", ".azw3", ".azw", ".azw4", ".pdb", ".prc":
		buf, err := getMobiCoverImage(fp)
		if err != nil {
			thumbnailBuf, err = getMupdfDocImage(fp, q)
			if err != nil {
				return nil, ct, err
			} 
			return thumbnailBuf, ct, nil
		}
		thumbnailBuf, err = getVipsFromBuffer(buf, q, true)
		if err != nil {
			return nil, ct, err
		}

	case ".pdf":
		var err error
		thumbnailBuf, err = getVipsPdfImage(fp, q)
		if err != nil {
			return nil, ct, err
		}

	case ".djvu", ".djv":
		var err error
		thumbnailBuf, err = getDjvuImage(fp, q, 2*q.width, 0, true)
		if err != nil {
			return nil, ct, err
		}

	default:
		var err error
		thumbnailBuf, ct, err = getVipsFromFile(fp, q, true, false)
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

	f := fileOf(w, data.Gen, data.Id)
	if f == nil { return }

	err = openWithDefaultApp(f.Path)
	if err != nil {
		http.Error(w, "Error opening file: "+err.Error(), http.StatusBadRequest)
		return
	}

	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(http.StatusOK)
	w.Write([]byte(`{"status": "success"}`))
}

func imageHandler(w http.ResponseWriter, r *http.Request) {
	f := fileOfPath(w, r, "/image/")
	if f == nil { return }
	fp := f.Path

	preset, ok := Presets[r.URL.Query().Get("preset")]
	if !ok { preset = Presets[defaults.Load().preset] }
	q := ImgReq{ f: f, resize: preset }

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
		opts.Page = q.f.cPage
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
		imgBuf, err = getDjvuImage(fp, q, djvuViewW, djvuViewH, false)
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
		p := q.f.cPage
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
		if q.f.cType == "raw" {
			if imgBuf, err = getRawImage(fp, q, false); err == nil {
				break
			}
			imgBuf, retry = nil, true // sensor data
		}
		if q.resize.enabled || retry {
			if q.f.mpx > resizeMinMpx {
				imgBuf, _, err = getVipsFromFile(fp, q, false, true)
			} else if retry {
				imgBuf, _, err = getVipsFromFile(fp, q, false, false)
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
	f := fileOfPath(w, r, "/thumbnail/")
	if f == nil { return }

	width, ok := parseWidth(r.URL.Query().Get("w"))
	if !ok { width = defaults.Load().width }

	buf, ct, err := generateThumbnail(ImgReq{ f: f, width: int(width) })
	if err != nil {
		http.Error(w, "Unable to generate thumbnail: "+err.Error(), http.StatusInternalServerError)
		return
	}

	w.Header().Set("Content-Type", ct)
	w.Header().Set("Cache-Control", "private, max-age=86400, immutable") // urls change with every scan (gen)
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
	flag.BoolVar(&cfg.auth, "auth", true, "require login, if a password is set (-setpass)")
	flag.StringVar(&cfg.file, "c", configPath(), "config file")
	flag.BoolVar(&cfg.cd, "cd", false, "current directory only (no recursion)")
	flag.BoolVar(&cfg.fit, "fit", true, "fit within viewport (vertical crop)")
	flag.BoolVar(&cfg.flat, "f", false, "flatten directory tree")
	flag.StringVar(&cfg.hosts, "hosts", "", "additional host names to accept, comma separated; * for any")
	flag.StringVar(&cfg.ip, "i", "localhost", "bind ip, or comma separated list; empty string \"\" for all")
	flag.BoolVar(&cfg.lsd, "lsd", true, "list all directories (including empty)")
	flag.BoolVar(&cfg.open, "o", false, "open webbrowser")
	flag.UintVar(&cfg.port, "p", 8989, "bind port")
	flag.UintVar(&cfg.ps, "ps", 1000, "items per page (0: single page)")
	flag.StringVar(&cfg.pstr, "preset", "none", "resize preset: none, hd, 4k")
	flag.BoolVar(&cfg.sa, "sa", false, "sort files by mod time asc")
	flag.BoolVar(&cfg.save, "save", false, "save the given flags and path as defaults (config file); exits if no path is given")
	flag.BoolVar(&cfg.sd, "sd", false, "sort files by mod time desc")
	flag.BoolVar(&cfg.setpass, "setpass", false, "set or remove the login password (saved as hash in the config file) and exit")
	flag.BoolVar(&cfg.sh, "sh", false, "shuffle files")
	flag.BoolVar(&cfg.version, "v", false, "print version")
	flag.BoolVar(&cfg.verbose, "vv", false, "debug print version")
	flag.UintVar(&cfg.width, "w", 250, "thumbnail width in pixels")
	flag.Parse()
	// flags may follow the path
	dir := ""
	for flag.NArg() > 0 {
		dir = flag.Arg(0)
		flag.CommandLine.Parse(flag.Args()[1:])
	}

	if cfg.setpass {
		if err := setPassword(cfg.file); err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		os.Exit(0)
	}

	var given []string
	if !cfg.version && !cfg.verbose {
		explicit := map[string]bool{}
		flag.Visit(func(f *flag.Flag) {
			explicit[f.Name] = true
			given = append(given, f.Name)
		})
		if cfg.save { delete(explicit, "c") } // may not exist yet
		if err := loadConfig(cfg.file, explicit); err != nil {
			fmt.Println("config:", err)
			os.Exit(1)
		}
		// asked for: don't run unprotected
		if cfg.auth && explicit["auth"] && cfg.pass == nil {
			fmt.Println("-auth: no password set, refer to -setpass")
			os.Exit(1)
		}
	}

	if _, ok := Presets[strings.ToLower(cfg.pstr)]; !ok {
		fmt.Printf("unknown preset: %s\n", cfg.pstr)
		flag.Usage()
		os.Exit(2)
	}
	defaults.Store(cfgSettings())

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

	if dir != "" {
		p, err := filepath.Abs(dir)
		if err != nil {
			fmt.Println(err)
			os.Exit(1)
		}
		dir = p
	}
	if cfg.save {
		if err := saveDefaults(cfg.file, given, dir); err != nil {
			fmt.Println("-save:", err)
			os.Exit(1)
		}
		if dir == "" { os.Exit(0) }
		cfg.path = dir
	}
	setDefPath(cfg.path)
	if dir == "" { dir = cfg.path }
	if dir == "" {
		fmt.Println("Not enough arguments. Provide a search path.")
		os.Exit(1)
	}

	ips := splitList(cfg.ip)
	if len(ips) == 0 { ips = []string{"0.0.0.0"} }
	// bind before indexing; an address may be unavailable (such as a vpn that is down), one suffices
	var lns []net.Listener
	var urls []string
	for _, ip := range ips {
		addr := net.JoinHostPort(strings.Trim(ip, "[]"), strconv.Itoa(int(cfg.port)))
		ln, err := net.Listen("tcp", addr)
		if err != nil {
			fmt.Println(err)
			continue
		}
		lns = append(lns, ln)
		urls = append(urls, "http://" + addr)
	}
	if len(lns) == 0 { os.Exit(1) }

	// spin while indexing
	   d := make(chan struct{})
	errc := make(chan error, 1)
	start := time.Now()

	go func() {
		defer close(d)
		x, err := newIndex(dir, !cfg.cd, cfg.sa || cfg.sd)
		if err == nil { curIndex.Store(x) }
		errc <- err
	}()

	spin(d)
	if err := <-errc; err != nil {
		fmt.Println(err)
		os.Exit(1)
	}
	fmt.Printf("\r\033[KIndexed %s (%.1f s)\n", scanProgress(), time.Since(start).Seconds())

	http.Handle("/static/", http.FileServer(http.FS(staticFS)))

	http.HandleFunc("/thumbnail/", thumbnailHandler)
	http.HandleFunc("/image/", imageHandler)
	http.HandleFunc("/context/", contextHandler)
	http.HandleFunc("/settings", settingsHandler)
	http.HandleFunc("/rescan", rescanHandler)
	http.HandleFunc("/state", stateHandler)

	http.HandleFunc("/dirs", func(w http.ResponseWriter, r *http.Request) {
		s := settingsOf(r)
		x, err := indexFor(s)
		if err != nil {
			http.Error(w, "Unable to index: "+err.Error(), http.StatusInternalServerError)
			return
		}
		if r.URL.Query().Get("g") != x.gen {
			http.Error(w, "Outdated", http.StatusGone)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		w.Header().Set("Cache-Control", "no-store")
		json.NewEncoder(w).Encode(x.view(s.view()).dirs)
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
		s := settingsOf(r)
		x, err := indexFor(s)
		if err != nil {
			http.Error(w, "Unable to index: "+err.Error(), http.StatusInternalServerError)
			return
		}
		view := x.view(s.view())
		pages := view.pages
		lsd := s.lsd && !s.flat

		k := 1
		if v, err := strconv.Atoi(r.URL.Query().Get("page")); err == nil { k = v }
		if v, err := strconv.Atoi(r.URL.Query().Get("at")); err == nil { k = view.pageOf(v) }
		k = max(1, min(k, len(pages)))
		pg := pages[k-1]

		// the first / last thumbnail group continues on the adjacent page (lightbox navigation);
		// without folder headings, consecutive groups render as one
		contPrev := k > 1 && (pg.cont >= 0 || !lsd)
		contNext := k < len(pages) && (pages[k].cont >= 0 || !lsd)

		cssHidden := ""
		if !lsd || len(view.dirs) < 2 { cssHidden = " hidden" }

		w.Header().Set("Content-Type", "text/html")
		folderHidden := ""
		if isDefPath(x.root) { folderHidden = " hidden" }

		w.Header().Set("Cache-Control", "no-cache") // depends on the settings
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
`, s.width)

		fmt.Fprintf(w, `
</head>
<body data-gen="%s" data-root="%s" data-set="%s" data-cookie="%s" data-page="%d" data-cont-prev="%t" data-cont-next="%t">
<button type="button" class="menu-btn%s" id="menuBtn" title="Folders (m)" aria-expanded="false" aria-controls="menuPanel">&#9776;</button>
<div class="menu-overlay" id="menuOverlay"></div>
<nav class="menu-panel" id="menuPanel" aria-label="Folders">
	<input type="search" id="menuFilter" placeholder="filter" autocomplete="off" spellcheck="false" />
	<ul id="menuList"></ul>
</nav>
<button type="button" class="menu-btn" id="setBtn" title="Settings (s)" aria-expanded="false" aria-controls="setPanel">&#9881;&#xFE0E;</button>
<form class="set-panel" id="setPanel" aria-label="Settings" autocomplete="off" hidden>
	<div class="set-title">Settings</div>
	<div class="set-body">
		<h2>Thumbnails</h2>
		<section>
			<label class="set-wide">Width <output id="setWidth"></output><input type="range" name="w" min="50" max="600" step="25" /></label>
			<label>Crop tall images <input type="checkbox" name="fit" /></label>
		</section>
		<h2>Order</h2>
		<section>
			<div class="set-row">Sort <button type="button" id="setShuffle" hidden>&#8635; Shuffle again</button><div class="set-seg" role="radiogroup" aria-label="Sort"><label><input type="radio" name="sort" value="name" />Name</label><label><input type="radio" name="sort" value="sd" />Newest</label><label><input type="radio" name="sort" value="sa" />Oldest</label><label><input type="radio" name="sort" value="sh" />Shuffle</label></div></div>
			<label>Items per page <input type="number" name="ps" min="0" step="100" title="0: single page" /></label>
		</section>
		<h2>Folders</h2>
		<section>
			<label>Show folder names <input type="checkbox" name="lsd" /></label>
			<label>Flatten into one list <input type="checkbox" name="f" /></label>
			<label>Ignore subfolders <input type="checkbox" name="cd" /></label>
		</section>
		<h2>Lightbox</h2>
		<section>
			<div>Image size <div class="set-seg" role="radiogroup" aria-label="Image size"><label><input type="radio" name="preset" value="none" />Original</label><label><input type="radio" name="preset" value="hd" />HD</label><label><input type="radio" name="preset" value="4k" />4K</label></div></div>
		</section>
		<div class="set-actions">
			<button type="button" id="setSave" title="For the next start, and all devices without own settings">Save settings as default</button>
			<button type="button" id="setFolder" title="%s"%s>Make this the default folder</button>
			<button type="button" id="setReset" title="Back to the defaults">Reset</button>
			<button type="button" id="setRescan" title="Look for new files">Rescan</button>
			<output id="setStatus" role="status"></output>
		</div>
	</div>
</form>
<div id="lightbox">
	<div id="lightboxClose">&#x2716;</div>
	<img id="lightboxImage" src="" />
</div>
<div id="btn-top"><a href="#" class="btn-top"></a></div>
<div id="btn-mode"><a href="javascript:void(0)"></a></div>
%s
`, x.gen, html.EscapeString(x.root), html.EscapeString(s.query()), settingsCookie(), k, contPrev, contNext, cssHidden, html.EscapeString(x.root), folderHidden, pager(k, len(pages)))

		first := true
		var last bool

		// folder continued from the previous page
		if pg.cont >= 0 && lsd {
			fmt.Fprintf(w, `<ul class="stretch"><li><div class="dir-container cont" data-dir="%d"><span>%s</span></div></li>`, pg.cont, html.EscapeString(x.files[pg.cont].Path))
			first = false
		}

		for _, id := range view.order[pg.start:pg.end] {
			itm := &x.files[id]
			if itm.isFile {
				if first {
					fmt.Fprint(w, `<ul class="flex">`)
					first = false
				} else if last != itm.isFile {
					fmt.Fprint(w, `</ul><ul class="flex">`)
				}
				last = itm.isFile

				if lsd {
					fmt.Fprintf(w, `<li tabindex="0"><img title="%s" data-id="%d" data-ct="%s" /><span class="name" hidden="until-found">%s</span></li>`, html.EscapeString(itm.Name), id, itm.cType, html.EscapeString(itm.Name))
				} else {
					fmt.Fprintf(w, `<li tabindex="0"><img title="%s" data-id="%d" data-ct="%s" /><span class="name" hidden="until-found">%s</span></li>`, html.EscapeString(itm.Path), id, itm.cType, html.EscapeString(itm.Name))
				}
			} else if lsd {
				if first {
					fmt.Fprint(w, `<ul class="stretch">`)
					first = false
				} else if last != itm.isFile {
					fmt.Fprint(w, `</ul><ul class="stretch">`)
				}
				last = itm.isFile

				fmt.Fprintf(w, `<li><div class="dir-container" id="%d" data-dir="%d"><span>%s</span></div></li>`, id, id, html.EscapeString(itm.Path))
			}
		}
		fmt.Fprint(w, `</ul></body></html>`)
	})

	c := make(chan os.Signal)
	signal.Notify(c, os.Interrupt, syscall.SIGTERM)
	go func() {
		if cfg.open {
			time.Sleep(250 * time.Millisecond)
			open(urls[0])
		}
		<-c
		os.Exit(0)
	}()

	var handler http.Handler = http.DefaultServeMux
	info := ""
	if cfg.auth && cfg.pass != nil {
		handler = newAuth(handler, cfg.pass, cfg.port)
		info = " (login required)"
	}
	// reject actions (POST) triggered by other websites
	handler = http.NewCrossOriginProtection().Handler(handler)
	handler = hostGuard(handler, append(splitList(cfg.hosts), ips...))

	fmt.Printf("Server running on %s%s\nCtrl+c to exit\n", strings.Join(urls, ", "), info)
	errs := make(chan error)
	for _, ln := range lns {
		go func() { errs <- http.Serve(ln, handler) }()
	}
	fmt.Println(<-errs)
	os.Exit(1)
}
