# Build environment for the Linux AppImage (refer to BUILDING.md).
# Debian 12 (glibc 2.36) is the oldest supported target: the AppImage runs on systems with glibc >= 2.36.
#
# docker build -t thumbnailer-build linux   (or linux/docker.sh)

FROM debian:12

# build tools; libvips dependencies, limited to the formats the thumbnailer reads
# (libheif, libjxl and highway are built below: Debian 12's versions are too old)
RUN apt-get update && apt-get install -y --no-install-recommends \
		build-essential pkg-config meson ninja-build cmake nasm ca-certificates curl xz-utils file patchelf \
		libglib2.0-dev libexpat1-dev zlib1g-dev liborc-0.4-dev libbrotli-dev \
		libjpeg62-turbo-dev libspng-dev libwebp-dev libtiff-dev \
		libopenjp2-7-dev librsvg2-dev libpoppler-glib-dev \
		libraw-dev libmagickcore-6.q16-dev libexif-dev liblcms2-dev \
		libdjvulibre-dev \
	&& rm -rf /var/lib/apt/lists/*

# Go
ADD --checksum=sha256:7226736c2339719cda28fbf3a54d71aa63bcefe376e98cef00034268dab24840 \
	https://go.dev/dl/go1.27.4.linux-amd64.tar.gz /tmp/go.tar.gz
RUN tar -C /usr/local -xzf /tmp/go.tar.gz && rm /tmp/go.tar.gz
ENV PATH=/usr/local/go/bin:$PATH

ARG JOBS=2
ARG CMAKE_OPTS="-G Ninja -DCMAKE_BUILD_TYPE=Release -DCMAKE_INSTALL_PREFIX=/usr/local -DCMAKE_INSTALL_LIBDIR=lib -DBUILD_SHARED_LIBS=ON -DBUILD_TESTING=OFF"

# highway (SIMD; libjxl, libvips)
ADD --checksum=sha256:36f672ab48ddb3c8555e9e89e16fe400cd7d16c6eb455a1a3d0c146a63ababdc \
	https://github.com/google/highway/releases/download/1.4.0/highway-1.4.0.tar.gz /tmp/src/highway.tar.gz
RUN cd /tmp/src && mkdir highway && tar -C highway --strip-components=1 -xzf highway.tar.gz \
	&& cmake -S highway -B highway/build $CMAKE_OPTS -DHWY_ENABLE_TESTS=OFF -DHWY_ENABLE_EXAMPLES=OFF \
	&& ninja -C highway/build -j"$JOBS" install \
	&& rm -rf /tmp/src

# libjxl: decoding and encoding library only (system highway, brotli, lcms2)
ADD --checksum=sha256:24d18c9af2d1f5a17730b3f8d3f70a5c16e5ac303f5d9d5fe9dc00cf7ca82af2 \
	https://github.com/libjxl/libjxl/archive/refs/tags/v0.13.0.tar.gz /tmp/src/libjxl.tar.gz
RUN cd /tmp/src && mkdir libjxl && tar -C libjxl --strip-components=1 -xzf libjxl.tar.gz \
	&& cmake -S libjxl -B libjxl/build $CMAKE_OPTS \
		-DJPEGXL_FORCE_SYSTEM_HWY=ON -DJPEGXL_FORCE_SYSTEM_BROTLI=ON -DJPEGXL_FORCE_SYSTEM_LCMS2=ON \
		-DJPEGXL_ENABLE_SKCMS=OFF -DJPEGXL_ENABLE_SJPEG=OFF -DJPEGXL_ENABLE_TOOLS=OFF -DJPEGXL_ENABLE_DEVTOOLS=OFF \
		-DJPEGXL_ENABLE_BENCHMARK=OFF -DJPEGXL_ENABLE_EXAMPLES=OFF -DJPEGXL_ENABLE_VIEWERS=OFF -DJPEGXL_ENABLE_PLUGINS=OFF \
		-DJPEGXL_ENABLE_DOXYGEN=OFF -DJPEGXL_ENABLE_MANPAGES=OFF -DJPEGXL_ENABLE_JNI=OFF -DJPEGXL_ENABLE_OPENEXR=OFF \
		-DJPEGXL_ENABLE_FUZZERS=OFF -DJPEGXL_ENABLE_TCMALLOC=OFF \
	&& ninja -C libjxl/build -j"$JOBS" install \
	&& rm -rf /tmp/src

# dav1d (AVIF decoding)
ADD --checksum=sha256:ca96b1d0ba3f01f55de7231d775892b64994ba061aaeeaaa4f662a390b3abf9e \
	https://downloads.videolan.org/pub/videolan/dav1d/1.5.5/dav1d-1.5.5.tar.xz /tmp/src/dav1d.tar.xz
RUN cd /tmp/src && mkdir dav1d && tar -C dav1d --strip-components=1 -xJf dav1d.tar.xz \
	&& meson setup dav1d/build dav1d --prefix=/usr/local --libdir=lib --buildtype=release \
		-Denable_tools=false -Denable_tests=false -Denable_examples=false \
	&& ninja -C dav1d/build -j"$JOBS" install \
	&& rm -rf /tmp/src

# libde265 (HEIC decoding)
ADD --checksum=sha256:554228bd17788c99a7e63b37ab5634722190e6e2bf60c1dcb01cef328e133905 \
	https://github.com/strukturag/libde265/releases/download/v1.1.3/libde265-1.1.3.tar.gz /tmp/src/libde265.tar.gz
RUN cd /tmp/src && mkdir libde265 && tar -C libde265 --strip-components=1 -xzf libde265.tar.gz \
	&& cmake -S libde265 -B libde265/build $CMAKE_OPTS -DENABLE_ENCODER=OFF -DENABLE_SDL=OFF \
	&& ninja -C libde265/build -j"$JOBS" install \
	&& rm -rf /tmp/src

# libheif: decoding only (dav1d, libde265 built in), no plugins, no encoders (as the Windows build)
ADD --checksum=sha256:f7483e818503ea6224c8863e4a56ac02c7089021a98472c811c12aa19faf2475 \
	https://github.com/strukturag/libheif/releases/download/v1.23.7/libheif-1.23.7.tar.gz /tmp/src/libheif.tar.gz
RUN cd /tmp/src && mkdir libheif && tar -C libheif --strip-components=1 -xzf libheif.tar.gz \
	&& cmake -S libheif -B libheif/build $CMAKE_OPTS \
		-DENABLE_PLUGIN_LOADING=OFF -DWITH_LIBDE265=ON -DWITH_LIBDE265_PLUGIN=OFF -DWITH_DAV1D=ON -DWITH_DAV1D_PLUGIN=OFF \
		-DWITH_X265=OFF -DWITH_AOM_DECODER=OFF -DWITH_AOM_ENCODER=OFF -DWITH_SvtEnc=OFF -DWITH_RAV1E=OFF \
		-DWITH_KVAZAAR=OFF -DWITH_UVG266=OFF -DWITH_VVDEC=OFF -DWITH_VVENC=OFF -DWITH_X264=OFF \
		-DWITH_OpenH264_DECODER=OFF -DWITH_OpenH264_ENCODER=OFF -DWITH_FFMPEG_DECODER=OFF \
		-DWITH_JPEG_DECODER=OFF -DWITH_JPEG_ENCODER=OFF -DWITH_OpenJPEG_DECODER=OFF -DWITH_OpenJPEG_ENCODER=OFF \
		-DWITH_OPENJPH_DECODER=OFF -DWITH_OPENJPH_ENCODER=OFF -DWITH_LIBSHARPYUV=OFF -DWITH_UNCOMPRESSED_CODEC=OFF \
		-DWITH_GDK_PIXBUF=OFF -DWITH_EXAMPLES=OFF -DWITH_FUZZERS=OFF -DBUILD_DOCUMENTATION=OFF -DWITH_WEBCODECS=OFF \
	&& ninja -C libheif/build -j"$JOBS" install \
	&& rm -rf /tmp/src

# libvips: no modules (all loaders linked into libvips), only the loaders the thumbnailer uses
ADD --checksum=sha256:a2eb91459bd12bbe25c5a76e186efb410f56291bec4b8939a40f80228c153464 \
	https://github.com/libvips/libvips/releases/download/v8.19.0/vips-8.19.0.tar.xz /tmp/src/vips.tar.xz
RUN cd /tmp/src && mkdir vips && tar -C vips --strip-components=1 -xJf vips.tar.xz \
	&& cd vips \
	&& meson setup build --prefix=/usr/local --libdir=lib --buildtype=release \
		-Dmodules=disabled -Dintrospection=disabled -Dvapi=false -Ddeprecated=false \
		-Dexamples=false -Dtests=false -Dman=false -Ddocs=false -Dcpp-docs=false -Dcplusplus=false \
		-Djpeg=enabled -Dspng=enabled -Dpng=disabled -Dwebp=enabled -Dtiff=enabled -Dnsgif=true \
		-Dheif=enabled -Djpeg-xl=enabled -Dopenjpeg=enabled -Drsvg=enabled -Dpoppler=enabled \
		-Draw=enabled -Dmagick=enabled -Dmagick-package=MagickCore-6.Q16 \
		-Dexif=enabled -Dlcms=enabled -Dzlib=enabled -Dhighway=enabled -Dorc=disabled \
		-Dcgif=disabled -Dimagequant=disabled -Dquantizr=disabled -Darchive=disabled -Dfftw=disabled \
		-Dpangocairo=disabled -Dfontconfig=disabled -Dcfitsio=disabled -Dmatio=disabled -Dnifti=disabled \
		-Dopenexr=disabled -Dopenslide=disabled -Dpdfium=disabled -Duhdr=disabled \
	&& ninja -C build -j"$JOBS" install \
	&& ldconfig \
	&& rm -rf /tmp/src

# AppImage tools (AppImages, run extracted: no FUSE in docker)
ENV APPIMAGE_EXTRACT_AND_RUN=1
ADD https://github.com/linuxdeploy/linuxdeploy/releases/download/continuous/linuxdeploy-x86_64.AppImage /opt/appimage/linuxdeploy
ADD https://github.com/AppImage/appimagetool/releases/download/continuous/appimagetool-x86_64.AppImage /opt/appimage/appimagetool
ADD https://github.com/AppImage/type2-runtime/releases/download/continuous/runtime-x86_64 /opt/appimage/runtime-x86_64
RUN chmod +x /opt/appimage/linuxdeploy /opt/appimage/appimagetool

WORKDIR /work
