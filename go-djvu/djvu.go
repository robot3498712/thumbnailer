// Package godjvu is a minimal DjVuLibre (ddjvuapi) binding for page rendering.
//
// Pages are rendered straight to the requested size (DjVu decodes progressively), the full resolution
// scan is never decoded as a whole. Each call uses its own context; distinct calls are safe to run concurrently.
//
// Windows: headers and import library are vendored (refer to BUILDING.md), libdjvulibre-21.dll is self-contained.
package godjvu

/*
#cgo windows CFLAGS: -I${SRCDIR}/vendor/djvulibre/include
#cgo windows LDFLAGS: -L${SRCDIR}/vendor/djvulibre/lib -ldjvulibre
#cgo !windows pkg-config: ddjvuapi

#include <stdlib.h>
#include <libdjvu/ddjvuapi.h>

// drains pending messages, blocking until at least one arrives
static void pump(ddjvu_context_t *ctx) {
	ddjvu_message_wait(ctx);
	while (ddjvu_message_peek(ctx))
		ddjvu_message_pop(ctx);
}

// render renders page n (zero-based) as packed RGB, fit within maxw x maxh (no upscaling), honoring the
// page's rotation; *out is malloc'd. returns 0 on success, -1 open, -2 page, -3 render, -4 memory
static int render(const char *path, int n, int maxw, int maxh, unsigned char **out, int *ow, int *oh) {
	int ret = -1;
	ddjvu_context_t *ctx = NULL;
	ddjvu_document_t *doc = NULL;
	ddjvu_page_t *page = NULL;
	ddjvu_format_t *fmt = NULL;
	unsigned char *buf = NULL;

	*out = NULL;
	if (!(ctx = ddjvu_context_create("thumbnailer"))) goto done;
	ddjvu_cache_set_size(ctx, 0);

	if (!(doc = ddjvu_document_create_by_filename_utf8(ctx, path, 0))) goto done;
	while (!ddjvu_document_decoding_done(doc)) pump(ctx);
	if (ddjvu_document_decoding_error(doc)) goto done;

	ret = -2;
	if (n < 0 || n >= ddjvu_document_get_pagenum(doc)) goto done;
	if (!(page = ddjvu_page_create_by_pageno(doc, n))) goto done;
	while (!ddjvu_page_decoding_done(page)) pump(ctx);
	if (ddjvu_page_decoding_error(page)) goto done;

	int w = ddjvu_page_get_width(page); // rotated dimensions
	int h = ddjvu_page_get_height(page);
	if (w <= 0 || h <= 0) goto done;

	double s = 1.0;
	if (maxw > 0 && (double)maxw / w < s) s = (double)maxw / w;
	if (maxh > 0 && (double)maxh / h < s) s = (double)maxh / h;
	int rw = (int)(w * s + 0.5), rh = (int)(h * s + 0.5);
	if (rw < 1) rw = 1;
	if (rh < 1) rh = 1;

	ret = -4;
	if (!(buf = malloc((size_t)rw * rh * 3))) goto done;

	ret = -3;
	if (!(fmt = ddjvu_format_create(DDJVU_FORMAT_RGB24, 0, NULL))) goto done;
	ddjvu_format_set_row_order(fmt, 1); // top to bottom
	ddjvu_format_set_y_direction(fmt, 1);

	ddjvu_rect_t rect = { 0, 0, (unsigned int)rw, (unsigned int)rh };
	if (!ddjvu_page_render(page, DDJVU_RENDER_COLOR, &rect, &rect, fmt, (unsigned long)rw * 3, (char *)buf)) goto done;

	*out = buf; *ow = rw; *oh = rh;
	buf = NULL;
	ret = 0;

done:
	free(buf);
	if (fmt) ddjvu_format_release(fmt);
	if (page) ddjvu_page_release(page);
	if (doc) ddjvu_document_release(doc);
	if (ctx) ddjvu_context_release(ctx);
	return ret;
}
*/
import "C"
import (
	"errors"
	"strings"
	"unsafe"
)

var errs = map[C.int]error{
	-1: errors.New("djvu: cannot open document"),
	-2: errors.New("djvu: cannot decode page"),
	-3: errors.New("djvu: cannot render page"),
	-4: errors.New("djvu: out of memory"),
}

// Render renders page n (zero-based) fit within maxW x maxH pixels (0: unbounded), never upscaled.
// Returns packed RGB (3 bands) with its dimensions.
func Render(path string, n, maxW, maxH int) ([]byte, int, int, error) {
	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))

	var out *C.uchar
	var w, h C.int
	if ret := C.render(cpath, C.int(n), C.int(maxW), C.int(maxH), &out, &w, &h); ret != 0 {
		return nil, 0, 0, errs[ret]
	}
	defer C.free(unsafe.Pointer(out))

	return C.GoBytes(unsafe.Pointer(out), w*h*3), int(w), int(h), nil
}

// Version returns the DjVuLibre version (note: the 3.5.30 release reports 3.5.29).
func Version() string {
	return strings.TrimPrefix(C.GoString(C.ddjvu_get_version_string()), "DjVuLibre-")
}
