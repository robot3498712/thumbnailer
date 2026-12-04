// Package gomupdf is a minimal MuPDF binding for cover/page extraction of (reflowable) documents.
//
// Unlike go-fitz, pages are loaded without counting the document's pages first, which for reflowable
// formats (epub, mobi) requires a layout of the entire document; loading a page only lays out its chapter.
//
// Headers and static libraries are vendored from a trimmed MuPDF build (refer to build-mupdf.sh, BUILDING.md).
package gomupdf

/*
#cgo CFLAGS: -I${SRCDIR}/vendor/mupdf/include
#cgo windows,amd64 LDFLAGS: -L${SRCDIR}/vendor/mupdf/lib/windows_amd64 -lmupdf -lmupdf-third -lm
#cgo linux,amd64 LDFLAGS: -L${SRCDIR}/vendor/mupdf/lib/linux_amd64 -lmupdf -lm
#cgo linux,arm64 LDFLAGS: -L${SRCDIR}/vendor/mupdf/lib/linux_arm64 -lmupdf -lm

#include <stdlib.h>
#include <string.h>
#include <mupdf/fitz.h>

// locking: one mutex set per context, plus a process-wide freetype lock (freetype state is shared across contexts)

#if defined(_WIN32)
#include <windows.h>
typedef SRWLOCK mutex_t;
static SRWLOCK freetype_mutex = SRWLOCK_INIT;
static void mutex_lock(mutex_t *m) { AcquireSRWLockExclusive(m); }
static void mutex_unlock(mutex_t *m) { ReleaseSRWLockExclusive(m); }
static int mutex_init(mutex_t *m) { InitializeSRWLock(m); return 1; }
static void mutex_destroy(mutex_t *m) { (void)m; }
#else
#include <pthread.h>
typedef pthread_mutex_t mutex_t;
static pthread_mutex_t freetype_mutex = PTHREAD_MUTEX_INITIALIZER;
static void mutex_lock(mutex_t *m) { pthread_mutex_lock(m); }
static void mutex_unlock(mutex_t *m) { pthread_mutex_unlock(m); }
static int mutex_init(mutex_t *m) { return pthread_mutex_init(m, NULL) == 0; }
static void mutex_destroy(mutex_t *m) { pthread_mutex_destroy(m); }
#endif

static void lock_cb(void *user, int lock) {
	if (lock == FZ_LOCK_FREETYPE) mutex_lock(&freetype_mutex);
	else mutex_lock(&((mutex_t *)user)[lock]);
}

static void unlock_cb(void *user, int lock) {
	if (lock == FZ_LOCK_FREETYPE) mutex_unlock(&freetype_mutex);
	else mutex_unlock(&((mutex_t *)user)[lock]);
}

static void free_locks(void *user) {
	mutex_t *m = user;
	if (!m) return;
	for (int i = 0; i < FZ_LOCK_MAX; i++) mutex_destroy(&m[i]);
	free(m);
}

static void quiet_cb(void *user, const char *message) { (void)user; (void)message; }

static const char *mupdf_version(void) { return FZ_VERSION; }

// new_context returns a context with locking, NULL on failure; *locks must be released via free_locks()
static fz_context *new_context(void **locks) {
	mutex_t *m = calloc(FZ_LOCK_MAX, sizeof(mutex_t));
	if (!m) return NULL;
	for (int i = 0; i < FZ_LOCK_MAX; i++) {
		if (!mutex_init(&m[i])) {
			while (i > 0) mutex_destroy(&m[--i]);
			free(m);
			return NULL;
		}
	}
	fz_locks_context lc = { m, lock_cb, unlock_cb };
	fz_context *ctx = fz_new_context(NULL, &lc, FZ_STORE_DEFAULT);
	if (!ctx) {
		free_locks(m);
		return NULL;
	}
	fz_set_warning_callback(ctx, quiet_cb, NULL);
	fz_set_error_callback(ctx, quiet_cb, NULL);
	*locks = m;
	return ctx;
}

// open_doc returns 0 on success, -1 on failure, -2 if a password is required
static int open_doc(fz_context *ctx, const char *path, fz_document **out) {
	fz_document *volatile doc = NULL;
	fz_try(ctx) {
		fz_register_document_handlers(ctx);
		doc = fz_open_document(ctx, path);
	}
	fz_catch(ctx) {
		return -1;
	}
	*out = doc;
	if (fz_needs_password(ctx, doc)) return -2;
	return 0;
}

typedef struct {
	float w, h;                     // page size (points)
	float ix0, iy0, ix1, iy1;       // largest image bbox (points, page space)
	float ifrac;                    // largest image area / page area
	float idpi;                     // largest image native resolution
	int has_text;                   // page contains non-whitespace text
} page_info_t;

// page_info loads a page (laying out its chapter only) and inspects its content; 0 on success
static int page_info(fz_context *ctx, fz_document *doc, int n, page_info_t *pi) {
	fz_page *volatile page = NULL;
	fz_stext_page *volatile text = NULL;
	fz_device *volatile dev = NULL;
	int ret = 0;

	memset(pi, 0, sizeof(*pi));


	fz_try(ctx) {
		page = fz_load_page(ctx, doc, n);
		fz_rect b = fz_bound_page(ctx, page);
		pi->w = b.x1 - b.x0;
		pi->h = b.y1 - b.y0;
		double parea = (double)pi->w * pi->h;

		fz_stext_options opts = { 0 };
		opts.flags = FZ_STEXT_PRESERVE_IMAGES;
		text = fz_new_stext_page(ctx, b);
		dev = fz_new_stext_device(ctx, text, &opts);
		fz_run_page(ctx, page, dev, fz_identity, NULL);
		fz_close_device(ctx, dev);

		double barea = 0;
		for (fz_stext_block *blk = text->first_block; blk; blk = blk->next) {
			if (blk->type == FZ_STEXT_BLOCK_TEXT) {
				for (fz_stext_line *ln = blk->u.t.first_line; ln && !pi->has_text; ln = ln->next)
					for (fz_stext_char *ch = ln->first_char; ch; ch = ch->next)
						if (ch->c > 32 && ch->c != 0xA0) { pi->has_text = 1; break; }
				continue;
			}
			if (blk->type != FZ_STEXT_BLOCK_IMAGE) continue;

			fz_rect r = fz_intersect_rect(blk->bbox, b);
			double bw = r.x1 - r.x0, bh = r.y1 - r.y0;
			if (bw <= 0 || bh <= 0 || bw * bh <= barea) continue;

			fz_image *img = blk->u.i.image;
			barea = bw * bh;
			pi->ix0 = r.x0; pi->iy0 = r.y0; pi->ix1 = r.x1; pi->iy1 = r.y1;
			pi->idpi = fz_max(img->w * 72.0 / (blk->bbox.x1 - blk->bbox.x0), img->h * 72.0 / (blk->bbox.y1 - blk->bbox.y0));
		}
		pi->ifrac = parea > 0 ? barea / parea : 0;
	}
	fz_always(ctx) {
		fz_drop_device(ctx, dev);
		fz_drop_stext_page(ctx, text);
		fz_drop_page(ctx, page);
	}
	fz_catch(ctx) {
		ret = -1;
	}
	return ret;
}

// render draws a page (or a clip of it, given in points; empty clip for the full page) at dpi into an RGB pixmap
static fz_pixmap *render(fz_context *ctx, fz_document *doc, int n, float dpi, float x0, float y0, float x1, float y1) {
	fz_page *volatile page = NULL;
	fz_pixmap *volatile pix = NULL;
	fz_device *volatile dev = NULL;


	fz_try(ctx) {
		page = fz_load_page(ctx, doc, n);
		fz_rect r = fz_bound_page(ctx, page);
		if (x1 > x0 && y1 > y0) r = fz_intersect_rect(r, fz_make_rect(x0, y0, x1, y1));

		fz_matrix ctm = fz_scale(dpi / 72.0f, dpi / 72.0f);
		fz_irect bbox = fz_round_rect(fz_transform_rect(r, ctm));

		pix = fz_new_pixmap_with_bbox(ctx, fz_device_rgb(ctx), bbox, NULL, 0);
		fz_clear_pixmap_with_value(ctx, pix, 0xff);

		dev = fz_new_draw_device(ctx, ctm, pix);
		fz_run_page(ctx, page, dev, fz_identity, NULL);
		fz_close_device(ctx, dev);
	}
	fz_always(ctx) {
		fz_drop_device(ctx, dev);
		fz_drop_page(ctx, page);
	}
	fz_catch(ctx) {
		fz_drop_pixmap(ctx, pix);
		return NULL;
	}
	return pix;
}
*/
import "C"

import (
	"errors"
	"unsafe"
)

var (
	ErrContext  = errors.New("mupdf: cannot create context")
	ErrOpen     = errors.New("mupdf: cannot open document")
	ErrPassword = errors.New("mupdf: document needs password")
	ErrPage     = errors.New("mupdf: cannot load page")
	ErrRender   = errors.New("mupdf: cannot render page")
)

// Rect in points (1/72 inch), page space
type Rect struct {
	X0, Y0, X1, Y1 float64
}

func (r Rect) Empty() bool {
	return r.X1 <= r.X0 || r.Y1 <= r.Y0
}

func (r Rect) Dx() float64 {
	return r.X1 - r.X0
}

type PageInfo struct {
	W, H      float64 // page size (points)
	Image     Rect    // largest image on the page (empty if none)
	ImageFrac float64 // area fraction of the page covered by the largest image
	ImageDpi  float64 // native resolution of the largest image
	HasText   bool
}

// Doc is a document with its own MuPDF context; it must not be shared across goroutines.
// Distinct documents may be used concurrently.
type Doc struct {
	ctx   *C.fz_context
	doc   *C.fz_document
	locks unsafe.Pointer
}

func Open(path string) (*Doc, error) {
	d := &Doc{}
	d.ctx = C.new_context(&d.locks)
	if d.ctx == nil {
		return nil, ErrContext
	}

	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))

	switch C.open_doc(d.ctx, cpath, &d.doc) {
	case 0:
		return d, nil
	case -2:
		d.Close()
		return nil, ErrPassword
	default:
		d.Close()
		return nil, ErrOpen
	}
}

// Close releases the document and its context; safe to call more than once
func (d *Doc) Close() {
	if d == nil || d.ctx == nil {
		return
	}
	if d.doc != nil {
		C.fz_drop_document(d.ctx, d.doc)
		d.doc = nil
	}
	C.fz_drop_context(d.ctx)
	d.ctx = nil
	C.free_locks(d.locks)
	d.locks = nil
}

// PageInfo inspects page n (0-based); only the chapter containing the page is laid out
func (d *Doc) PageInfo(n int) (PageInfo, error) {
	var pi C.page_info_t
	if C.page_info(d.ctx, d.doc, C.int(n), &pi) != 0 {
		return PageInfo{}, ErrPage
	}
	return PageInfo{
		W:         float64(pi.w),
		H:         float64(pi.h),
		Image:     Rect{float64(pi.ix0), float64(pi.iy0), float64(pi.ix1), float64(pi.iy1)},
		ImageFrac: float64(pi.ifrac),
		ImageDpi:  float64(pi.idpi),
		HasText:   pi.has_text != 0,
	}, nil
}

// Render draws page n at dpi, limited to clip (points) unless empty; returns packed RGB pixels (3 bands)
func (d *Doc) Render(n int, dpi float64, clip Rect) ([]byte, int, int, error) {
	pix := C.render(d.ctx, d.doc, C.int(n), C.float(dpi), C.float(clip.X0), C.float(clip.Y0), C.float(clip.X1), C.float(clip.Y1))
	if pix == nil {
		return nil, 0, 0, ErrRender
	}
	defer C.fz_drop_pixmap(d.ctx, pix)

	w := int(C.fz_pixmap_width(d.ctx, pix))
	h := int(C.fz_pixmap_height(d.ctx, pix))
	stride := int(C.fz_pixmap_stride(d.ctx, pix))
	samples := unsafe.Slice((*byte)(unsafe.Pointer(C.fz_pixmap_samples(d.ctx, pix))), stride*h)

	buf := make([]byte, w*h*3)
	for y := 0; y < h; y++ {
		copy(buf[y*w*3:(y+1)*w*3], samples[y*stride:y*stride+w*3])
	}
	return buf, w, h, nil
}

// Version returns the MuPDF version
func Version() string {
	return C.GoString(C.mupdf_version())
}
