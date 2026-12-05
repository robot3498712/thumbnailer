// Package golibraw is a minimal binding to LibRaw for extracting the preview images embedded in camera raw files.
// libvips (dcrawload) decodes the sensor data instead, which takes seconds per file.
package golibraw

/*
#cgo windows CFLAGS: -I${SRCDIR}/vendor/libraw/include
#cgo windows LDFLAGS: -L${SRCDIR}/vendor/libraw/lib -lraw_r
#cgo linux pkg-config: libraw_r
#include <stdlib.h>
#include <libraw/libraw.h>
#ifdef _WIN32
#include <windows.h>
#endif

static int open_path(libraw_data_t *lr, const char *path) {
#ifdef _WIN32
	// utf-8 -> utf-16 (non-ascii paths)
	int n = MultiByteToWideChar(CP_UTF8, 0, path, -1, NULL, 0);
	if (n <= 0) return LIBRAW_IO_ERROR;
	wchar_t *w = malloc(n * sizeof(wchar_t));
	if (!w) return LIBRAW_UNSUFFICIENT_MEMORY;
	MultiByteToWideChar(CP_UTF8, 0, path, -1, w, n);
	int ret = libraw_open_wfile(lr, w);
	free(w);
	return ret;
#else
	return libraw_open_file(lr, path);
#endif
}
*/
import "C"
import (
	"errors"
	"unsafe"
)

// Image is an embedded preview (a JPEG, or an 8-bit bitmap) or the decoded sensor data (8-bit, upright).
// Flip is the camera orientation, not applied to previews (0: none, 3: 180°, 5: 90° ccw, 6: 90° cw),
// RawWidth and RawHeight the size of the full decoded sensor image.
type Image struct {
	Data                []byte
	JPEG                bool
	Width, Height       int
	Bands               int
	Flip                int
	RawWidth, RawHeight int
}

func errorString(ret C.int) error {
	return errors.New("libraw: " + C.GoString(C.libraw_strerror(ret)))
}

func open(path string) (*C.libraw_data_t, error) {
	lr := C.libraw_init(0)
	if lr == nil {
		return nil, errors.New("libraw: init failed")
	}

	cpath := C.CString(path)
	defer C.free(unsafe.Pointer(cpath))

	if ret := C.open_path(lr, cpath); ret != C.LIBRAW_SUCCESS {
		C.libraw_close(lr)
		return nil, errorString(ret)
	}
	return lr, nil
}

// image copies a processed image, as long as it's a jpeg or an 8-bit bitmap
func image(lr *C.libraw_data_t, img *C.libraw_processed_image_t) (*Image, error) {
	i := &Image{
		Width:     int(img.width),
		Height:    int(img.height),
		Bands:     int(img.colors),
		Flip:      int(lr.sizes.flip),
		RawWidth:  int(lr.sizes.width),
		RawHeight: int(lr.sizes.height),
	}

	switch {
	case img._type == C.LIBRAW_IMAGE_JPEG:
		i.JPEG = true
	case img._type == C.LIBRAW_IMAGE_BITMAP && img.bits == 8 && (img.colors == 1 || img.colors == 3):
	default:
		return nil, errors.New("libraw: unsupported image format")
	}

	i.Data = C.GoBytes(unsafe.Pointer(&img.data[0]), C.int(img.data_size))
	return i, nil
}

// GetPreview returns the preview embedded in the raw file at path,
// LibRaw's choice: the largest one (as of 0.22)
func GetPreview(path string) (*Image, error) {
	lr, err := open(path)
	if err != nil {
		return nil, err
	}
	defer C.libraw_close(lr)

	if ret := C.libraw_unpack_thumb(lr); ret != C.LIBRAW_SUCCESS {
		return nil, errorString(ret)
	}

	var ret C.int
	img := C.libraw_dcraw_make_mem_thumb(lr, &ret)
	if img == nil {
		return nil, errorString(ret)
	}
	defer C.libraw_dcraw_clear_mem(img)

	i, err := image(lr, img)
	if err != nil {
		return nil, err
	}
	if i.JPEG { // as reported, img.width is 0
		i.Width, i.Height = int(lr.thumbnail.twidth), int(lr.thumbnail.theight)
	}
	return i, nil
}

// Decode returns the sensor data of the raw file at path, processed with LibRaw's defaults
// (camera white balance, sRGB, auto brightness; upright); half: half the width and height,
// skipping the demosaic (several times faster)
func Decode(path string, half bool) (*Image, error) {
	lr, err := open(path)
	if err != nil {
		return nil, err
	}
	defer C.libraw_close(lr)

	if half {
		lr.params.half_size = 1
	}
	lr.params.use_camera_wb = 1

	if ret := C.libraw_unpack(lr); ret != C.LIBRAW_SUCCESS {
		return nil, errorString(ret)
	}
	if ret := C.libraw_dcraw_process(lr); ret != C.LIBRAW_SUCCESS {
		return nil, errorString(ret)
	}

	var ret C.int
	img := C.libraw_dcraw_make_mem_image(lr, &ret)
	if img == nil {
		return nil, errorString(ret)
	}
	defer C.libraw_dcraw_clear_mem(img)

	i, err := image(lr, img)
	if err == nil {
		i.Flip = 0 // applied
	}
	return i, err
}

// Version returns the LibRaw version.
func Version() string {
	return C.GoString(C.libraw_version())
}
