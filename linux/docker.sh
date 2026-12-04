#!/bin/sh
#
# Builds the build image and runs linux/build.sh in it (WSL/Linux host with docker; refer to BUILDING.md).
#
# linux/docker.sh [mupdf source tarball]   (with a tarball: (re)build the vendored MuPDF first)

set -eu

ROOT=$(cd "$(dirname "$0")/.." && pwd)

docker build -t thumbnailer-build "$ROOT/linux"

if [ $# -gt 0 ]; then
	TAR=$(readlink -f "$1")
	set -- -e MUPDF_SRC="/src/$(basename "$TAR")" -v "$(dirname "$TAR"):/src:ro"
fi

docker run --rm "$@" -e JOBS="${JOBS:-2}" \
	-v "$ROOT:/work" \
	-v thumbnailer-go:/root/go \
	-v thumbnailer-cache:/root/.cache \
	thumbnailer-build linux/build.sh
