
# General

```
Below are build steps for win64. 


Linux: AppImage, built in docker (refer to Linux AppImage below).
MuPDF bundles its own libjpeg, freetype and zlib; statically linked as is, ELF resolves the libraries libvips loads
to MuPDF's copies (ABI issues at runtime, such as jpeg errors). go-mupdf/build-mupdf.sh hence prelinks MuPDF on Linux,
keeping only the functions go-mupdf uses global (refer to MuPDF). No system libmupdf (extlib) required.
```


# Dependencies

```
libvips and its dependencies cross-compiled for all supported Windows architectures: https://github.com/libvips/build-win64-mxe 
release asset vips-dev-x64-all-<version>.zip, extract to thumbnailer directory (as of writing, "vips-dev-8.19")
copy the dlls from vips-dev-8.19/bin to thumbnailer directory, except the ones replaced by custom builds (libheif.dll, see below)
	not required: libaom.dll (AV1 via dav1d), libsqlite3-0.dll
include the modules as needed (as of writing, "vips-modules-8.19" subfolder)

the vips-dev package also provides headers and import libraries for building (refer to executable),
no msys2 libvips package required
```


## vips: avif support

```
compile custom libheif (decoding only: dav1d for AVIF, libde265 for HEIC) via vcpkg,
as a single self-contained dll: codecs linked in statically, static CRT (no VC++ runtime required)

ports libheif, libde265, dav1d: taken from upstream vcpkg (as of writing: 1.23.7, 1.1.3, 1.5.5)
copy heif.dll as libheif.dll to thumbnailer directory (no dav1d.dll, libde265.dll)
check: objdump -p libheif.dll | grep "DLL Name"   -> KERNEL32.dll only
```


### vcpkg: triplets/community/x64-windows-heif.cmake

```
set(VCPKG_TARGET_ARCHITECTURE x64)
set(VCPKG_CRT_LINKAGE static)
set(VCPKG_LIBRARY_LINKAGE static)
set(VCPKG_BUILD_TYPE release)

if(PORT STREQUAL "libheif")
	set(VCPKG_LIBRARY_LINKAGE dynamic)
endif()
```


### vcpkg: ports/libheif

```
upstream portfile, vcpkg_cmake_configure OPTIONS: replace -DWITH_DAV1D_PLUGIN=${DAV1D_PLUGIN} with
(and drop the string(COMPARE ... DAV1D_PLUGIN) line)

        -DWITH_DAV1D_PLUGIN=OFF
        # decoding only (dav1d, libde265 via features), no plugins, no encoders
        -DCMAKE_BUILD_TYPE=MinSizeRel
        -DENABLE_PLUGIN_LOADING=OFF
        -DWITH_LIBDE265_PLUGIN=OFF
        -DWITH_FUZZERS=OFF
        -DWITH_GDK_PIXBUF=OFF
        -DWITH_OPENJPH_ENCODER=OFF
        -DWITH_SvtEnc=OFF
        -DWITH_RAV1E=OFF
        -DWITH_FFMPEG_DECODER=OFF
        -DWITH_WEBCODECS=OFF
        -DVCPKG_LOCK_FIND_PACKAGE_Doxygen=OFF
        -DVCPKG_LOCK_FIND_PACKAGE_PNG=OFF
        -DVCPKG_LOCK_FIND_PACKAGE_TIFF=OFF

all other codecs are features, left out via [core]:

vcpkg install "libheif[core,dav1d,libde265]:x64-windows-heif"
-> installed/x64-windows-heif/bin/heif.dll
```


## vips: produce go bindings

```
Update the build env:

go get -u ./...
go mod tidy
```

```
vipsgen (https://github.com/cshum/vipsgen, v2) generates the vips directory via libvips introspection,
built against and run with the vips-dev package (no test files: they don't build on Windows)

export PKG_CONFIG_PATH=
export PKG_CONFIG_LIBDIR=$(cygpath -m "/{PATH_TO}/vips-dev-8.18/lib/pkgconfig")
GOBIN=/{TOOLS} go install github.com/cshum/vipsgen/v2/cmd/vipsgen@latest

PATH="/{PATH_TO}/vips-dev-8.18/bin:$PATH" /{TOOLS}/vipsgen -out ./vips


Note (vipsgen 2.1.3): generating from libvips 8.19 fails to compile (draw_line callback options),
hence the bindings are generated from 8.18.4 and built against/run with 8.19 (backward compatible).
Regenerate from vips-dev-8.19 once vipsgen supports 8.19.
```


## libmobi (minimal; nodeps)

```
git clone https://github.com/bfabiszewski/libmobi.git
cd libmobi && ./autogen.sh
CFLAGS="-O2 -s" LDFLAGS="-s" ./configure --prefix="/{PATH_TO}/libmobi" --disable-encryption --with-zlib=no --with-libxml2=no && make -j$(nproc)

strip --strip-all libmobi.dll
copy libmobi.dll to thumbnailer directory
```


### libmobi: go bindings

```
copy source files into thumbnailer/go-mobi/vendor/libmobi/src
copy libmobi.dll.a into thumbnailer/go-mobi/vendor/libmobi/lib
```


## DjVuLibre (minimal; self-contained dll)

```
https://sourceforge.net/projects/djvu/files/DjVuLibre/ (as of writing 3.5.30; reports itself as 3.5.29)
apply the msys2 patch 0001-fix-utf8-pointer-aliasing.patch (MINGW-packages/mingw-w64-djvulibre; gcc 16 miscompiles without)
remove macOS metadata files from the tarball (._*), they break configure

in msys2-ucrt (Win32 threads are used on Windows, no pthreads):
./configure --enable-shared --disable-static --disable-xmltools --disable-desktopfiles --without-jpeg --without-tiff \
	CC="gcc -static-libgcc" CXX="g++ -static-libgcc -static-libstdc++" CFLAGS="-O2" CXXFLAGS="-O2"

libtool drops -static-libstdc++ for shared C++ libraries, hence in the generated ./libtool (CXX tag, 2nd "postdeps=" line):
	-lstdc++ -> -l:libstdc++.a
	-lpthread -> -l:libpthread.a

make -C libdjvu LDFLAGS="-s -Wl,--exclude-libs,ALL"   (don't re-export the static runtime)

copy libdjvu/.libs/libdjvulibre-21.dll to thumbnailer directory
check: objdump -p libdjvulibre-21.dll | grep "DLL Name"   -> KERNEL32, ADVAPI32 and api-ms-win-crt only

JPEG is not included: only needed for (rare) documents with JPEG encoded layers (BGjp/FGjp chunks).
```


### DjVuLibre: go bindings (go-djvu)

```
copy libdjvu/ddjvuapi.h, libdjvu/miniexp.h into thumbnailer/go-djvu/vendor/djvulibre/include/libdjvu
copy libdjvu/.libs/libdjvulibre.dll.a into thumbnailer/go-djvu/vendor/djvulibre/lib

Linux: links the system library via pkg-config (ddjvuapi).
```


## LibRaw (go-libraw)

```
go-libraw is a minimal in-tree binding to LibRaw, used to extract the preview images embedded in camera raw files,
else to decode the sensor data at half size (libvips' dcrawload only decodes at full size, which takes seconds, and its
output is dark). LibRaw itself ships with libvips (libraw_r-25.dll).

copy the LibRaw headers matching the dll (as of writing 0.22.3, refer to libraw_version.h), such as from the msys2 package
mingw-w64-ucrt-x86_64-libraw (include/libraw), into thumbnailer/go-libraw/vendor/libraw/include/libraw
copy vips-dev-8.19/lib/libraw_r.lib into thumbnailer/go-libraw/vendor/libraw/lib

Linux: links the system library via pkg-config (libraw_r; Debian 12: 0.20.2).
```


## MuPDF (go-mupdf)

```
go-mupdf is a minimal in-tree binding used for ebook fallback rendering (epub, mobi, ...).
It loads pages without counting all pages first (go-fitz does, which lays out the entire book).

MuPDF is built trimmed to what's used (epub, mobi; no pdf, xps, cbz, js, icc, hyphenation, noto fonts),
headers and static libraries are vendored into go-mupdf/vendor/mupdf:

https://mupdf.com/releases (source tarball, as of writing 1.28.7; check the published SHA256)
go-mupdf/build-mupdf.sh <extracted source dir>   (in msys2-ucrt; on Linux in the build environment)

The feature switches are baked into the vendored config.h. On Linux, MuPDF and its bundled libraries are prelinked
into a single object and all symbols but the ones listed in go-mupdf/mupdf-symbols.txt are made local;
extend that list when go-mupdf uses further MuPDF functions (refer to General).
```


# executable (Windows via msys2-ucrt)

```
windres thumbnailer.rc -O coff -o thumbnailer_windows_amd64.syso   (the suffix keeps it out of non-Windows builds)

export PKG_CONFIG_PATH=
export PKG_CONFIG_LIBDIR=$(cygpath -m "/{PATH_TO}/vips-dev-8.19/lib/pkgconfig")

export CGO_CFLAGS="-O2"
export CGO_LDFLAGS="-O2"

go build -trimpath -ldflags="-s -w"

(or ./make.sh)


# check via thumbnailer -vv
	thumbnailer: 0.3.2
	libvips: 8.19.0
	libmobi: 0.12
	LibRaw: 0.22.3-Release
	MuPDF: 1.28.7
	DjVuLibre: 3.5.29
```


# executable (Linux AppImage via docker)

```
Built in a Debian 12 container (glibc 2.36: runs on systems with glibc >= 2.36, such as Debian 12+, Ubuntu 24.04+),
on WSL2 or any Linux host with docker; nothing is installed on the host itself.

linux/Dockerfile   build image: Debian 12 packages (libvips dependencies, DjVuLibre, LibRaw), Go, and built from source:
                   highway, libjxl, dav1d, libde265, libheif (decoding only, no plugins), libvips (no modules,
                   only the loaders used; BMP via ImageMagick 6); sources pinned by version and sha256
linux/build.sh     runs in the container: libmobi (static, from go-mobi/vendor), go build, AppImage (linuxdeploy,
                   appimagetool); fails if MuPDF's bundled libraries are exported or the stack is executable
linux/AppRun       AppImage entry point (ImageMagick coder and configuration paths)

linux/docker.sh                          build image (cached after the first run) and AppImage
linux/docker.sh <mupdf source tarball>   also (re)build the vendored MuPDF (go-mupdf/vendor/mupdf/lib/linux_amd64)
-> thumbnailer-x86_64.AppImage

JOBS=n linux/docker.sh: parallel compile jobs, default 2 (WSL's default memory limit is not sufficient for more).
Docker data (image, go module and build cache volumes thumbnailer-go, thumbnailer-cache) lives in WSL:
docker rmi thumbnailer-build; docker volume rm thumbnailer-go thumbnailer-cache; docker builder prune

The AppImage relies on the libraries every desktop provides (glibc, libstdc++, zlib, X11/xcb, fontconfig,
freetype, harfbuzz, fribidi, expat; linuxdeploy's excludelist); headless systems need these installed.


# check via thumbnailer-x86_64.AppImage -vv
	thumbnailer: 0.3.2
	libvips: 8.19.0
	libmobi: 0.12
	LibRaw: 0.20.2-Release
	MuPDF: 1.28.7
	DjVuLibre: 3.5.28
```
