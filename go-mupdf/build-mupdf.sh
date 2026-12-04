#!/usr/bin/bash
#
# Builds a trimmed MuPDF (ebooks: epub, mobi; no pdf, xps, cbz, js, icc, hyphenation, noto fonts)
# and vendors headers and static libraries into go-mupdf/vendor/mupdf.
#
# usage: [JOBS=n] build-mupdf.sh <mupdf source dir>   (official source tarball, refer to BUILDING.md)
#
# Windows: msys2-ucrt shell; the static libraries are linked as is (DLLs resolve their own imports,
# MuPDF's bundled libjpeg/freetype/zlib can't clash with the ones libvips loads).
# Linux: MuPDF and its bundled libraries are prelinked into a single object, keeping only the fz_*
# functions used by go-mupdf global (ELF would otherwise resolve libvips' libjpeg/freetype/zlib to them).

set -euo pipefail

SRC=$(realpath "$1")
HERE=$(realpath "$(dirname "$0")")
DST=$HERE/vendor/mupdf

case "$(uname -s)" in
	MINGW*|MSYS*|UCRT*) PLATFORM=windows ;;
	Linux) PLATFORM=linux ;;
	*) echo "unsupported platform: $(uname -s)"; exit 1 ;;
esac
case "$(uname -m)" in
	x86_64) ARCH=amd64 ;;
	aarch64|arm64) ARCH=arm64 ;;
	*) echo "unsupported architecture: $(uname -m)"; exit 1 ;;
esac

# feature switches; also baked into the vendored config.h (headers must match the build)
DEFINES=(
	FZ_ENABLE_PDF=0 FZ_ENABLE_XPS=0 FZ_ENABLE_CBZ=0 FZ_ENABLE_IMG=0 FZ_ENABLE_MD=0 FZ_ENABLE_FB2=0
	FZ_ENABLE_TXT=0 FZ_ENABLE_OFFICE=0 FZ_ENABLE_OCR_OUTPUT=0 FZ_ENABLE_ODT_OUTPUT=0 FZ_ENABLE_DOCX_OUTPUT=0
	FZ_ENABLE_JPX=0 FZ_ENABLE_ICC=0 FZ_ENABLE_HYPHEN=0 FZ_ENABLE_JS=0 FZ_ENABLE_BROTLI=0 FZ_ENABLE_BARCODE=0
	ARCH_HAS_SSE=0
	TOFU TOFU_CJK TOFU_EMOJI TOFU_HISTORIC TOFU_SYMBOL TOFU_SIL
)

XCFLAGS="-ffunction-sections -fdata-sections"
for d in "${DEFINES[@]}"; do XCFLAGS+=" -D$d"; done

cd "$SRC"
OUT=build/release-tofu-tofu_cjk
rm -rf "$OUT"
make -j"${JOBS:-$(nproc)}" build=release libs \
	brotli=no mujs=no xps=no extract=no barcode=no tofu=yes tofu_cjk=yes \
	USE_CMARK_GFM=no USE_TESSERACT=no USE_ZXINGCPP=no USE_LIBARCHIVE=no \
	HAVE_GLUT=no HAVE_X11=no HAVE_CURL=no \
	XCFLAGS="$XCFLAGS"

# headers, with the feature switches prepended to config.h
rm -rf "$DST/include"
mkdir -p "$DST/include"
cp -r include/mupdf "$DST/include/"
CFG="$DST/include/mupdf/fitz/config.h"
{
	echo "/* trimmed build (go-mupdf/build-mupdf.sh) */"
	for d in "${DEFINES[@]}"; do
		n=${d%%=*}; v=${d#*=}; [ "$v" = "$d" ] && v=""
		echo "#ifndef $n"; echo "#define $n $v"; echo "#endif"
	done
	echo
	cat "$CFG"
} > "$CFG.tmp" && mv "$CFG.tmp" "$CFG"

LIB="$DST/lib/${PLATFORM}_${ARCH}"
rm -rf "$LIB"
mkdir -p "$LIB"

if [ "$PLATFORM" = windows ]; then
	cp "$OUT/libmupdf.a" "$OUT/libmupdf-third.a" "$LIB/"
else
	# prelink, dropping unused code, then localize everything but the fz_* functions go-mupdf uses
	KEEP="$HERE/mupdf-symbols.txt"
	ld -r --gc-sections $(sed 's/^/-u /' "$KEEP") -o "$OUT/mupdf-all.o" \
		--whole-archive "$OUT/libmupdf.a" "$OUT/libmupdf-third.a" --no-whole-archive
	objcopy --keep-global-symbols="$KEEP" --strip-debug "$OUT/mupdf-all.o" "$OUT/mupdf.o"
	ar rcs "$LIB/libmupdf.a" "$OUT/mupdf.o"
fi

cp COPYING "$DST/"
grep -m1 "#define FZ_VERSION " include/mupdf/fitz/version.h
ls -l "$LIB"
