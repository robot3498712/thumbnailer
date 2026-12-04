#!/usr/bin/bash

# run in msys2-ucrt; builds thumbnailer.exe in the directory of this script
cd "$(dirname "$0")"

# libvips headers and import libraries are taken from the vips-dev package (build-win64-mxe),
# extracted into this directory and matching the DLLs shipped alongside;
# no msys2 libvips package required (pkgconf relocates the prefix)
export PKG_CONFIG_PATH=
export PKG_CONFIG_LIBDIR=$(cygpath -m "$PWD/vips-dev-8.19/lib/pkgconfig")

# MuPDF (go-mupdf), DjVuLibre (go-djvu) and libmobi (go-mobi) are vendored, refer to their cgo flags
export CGO_CFLAGS="-O2"
export CGO_LDFLAGS="-O2"

go build -trimpath -ldflags="-s -w"
