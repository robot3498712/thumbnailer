#!/bin/bash
#
# Builds thumbnailer-x86_64.AppImage; runs inside the build container, started via linux/docker.sh.
#
# MUPDF_SRC=<mupdf source tarball, path in the container>: (re)build the vendored MuPDF (go-mupdf/vendor/mupdf/lib/linux_amd64)
# JOBS=<n>: parallel compile jobs (default 2: WSL's default memory limit doesn't suffice for more)

set -euo pipefail

cd /work
export JOBS=${JOBS:-2}
ARCH=amd64
B=/tmp/build
APPDIR=$B/AppDir
rm -rf "$B"
mkdir -p "$B"

# MuPDF (vendored, prelinked)
if [ -n "${MUPDF_SRC:-}" ]; then
	mkdir -p "$B/mupdf"
	tar -C "$B/mupdf" --strip-components=1 -xzf "$MUPDF_SRC"
	go-mupdf/build-mupdf.sh "$B/mupdf"
fi

# libmobi: static, from the vendored sources (0.12, as configured for Windows: no encryption, miniz, xmlwriter)
MOBI=go-mobi/vendor/libmobi/lib/linux_$ARCH
mkdir -p "$B/mobi" "$MOBI"
for f in go-mobi/vendor/libmobi/src/*.c; do
	gcc -O2 -fPIC -DUSE_MINIZ -DUSE_XMLWRITER -DHAVE_STRDUP -DPACKAGE_VERSION='"0.12"' -c "$f" -o "$B/mobi/$(basename "$f" .c).o"
done
rm -f "$MOBI/libmobi.a"
ar rcs "$MOBI/libmobi.a" "$B"/mobi/*.o

# executable
CGO_CFLAGS="-O2" CGO_LDFLAGS="-O2" go build -trimpath -ldflags="-s -w" -o "$B/thumbnailer"

# exported symbols must not include MuPDF's bundled libraries (refer to go-mupdf/build-mupdf.sh)
if nm -D --defined-only "$B/thumbnailer" | grep -E " (jpeg_|FT_|inflate|deflate|hb_|opj_|png_)"; then
	echo "error: bundled library symbols exported"; exit 1
fi
if readelf -lW "$B/thumbnailer" | grep GNU_STACK | grep -q RWE; then
	echo "error: executable stack"; exit 1
fi

# AppDir
mkdir -p "$APPDIR/usr/lib/ImageMagick/coders" "$APPDIR/usr/etc"
IM=$(pkg-config --variable=libdir MagickCore-6.Q16)/ImageMagick-$(pkg-config --modversion MagickCore-6.Q16 | cut -d. -f1-3)
for c in bmp psd tga icon png; do # png: png compressed icons (ico)
	cp "$IM"/modules-Q16/coders/$c.{so,la} "$APPDIR/usr/lib/ImageMagick/coders/"
done
cp -r /etc/ImageMagick-6 "$APPDIR/usr/etc/"
vips thumbnail static/favicon.ico "$B/thumbnailer.png" 256

/opt/appimage/linuxdeploy --appdir "$APPDIR" \
	--executable "$B/thumbnailer" \
	--desktop-file linux/thumbnailer.desktop \
	--icon-file "$B/thumbnailer.png" \
	--custom-apprun linux/AppRun

VERSION=$(cat version.txt) ARCH=x86_64 /opt/appimage/appimagetool --no-appstream \
	--runtime-file /opt/appimage/runtime-x86_64 \
	"$APPDIR" thumbnailer-x86_64.AppImage

ls -l thumbnailer-x86_64.AppImage
