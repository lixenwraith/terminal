#!/bin/sh
# build.sh: builds lxt-play in C and C++ into OUT (bin/ beside this script)
# against liblxt: LXT_DIR, an unpacked release archive (lxt-VERSION-TARGET), or
# else an archive built from this checkout with Go. CC and CXX name the compilers.
set -eu

# Go on Windows reads and writes Windows paths, and the shell takes POSIX ones
win() { if command -v cygpath >/dev/null 2>&1; then cygpath -w "$1"; else echo "$1"; fi; }
here=$(cd "$(dirname "$0")" && pwd)
capi=$(dirname "$here")
out=${OUT:-$here/bin}
cc=${CC:-cc} cxx=${CXX:-c++} exe= libs=-lpthread
case $(uname -s) in
Darwin) libs= ;;
MINGW* | MSYS* | CYGWIN*) libs='-lwinmm -lntdll -lws2_32' exe=.exe ;;
esac
mkdir -p "$out"

if [ -n "${LXT_DIR:-}" ]; then
	inc=$LXT_DIR/include lib=$LXT_DIR/lib
else
	# The checkout's root module stands in for the version capi requires
	lib=$(mktemp -d) inc=$capi
	trap 'rm -rf "$lib"' EXIT
	printf 'go 1.27.4\n\nuse %s\n\nreplace github.com/lixenwraith/terminal => %s\n' \
		"$(win "$capi")" "$(win "$(dirname "$capi")")" >"$lib/go.work"
	(cd "$capi" && GOWORK=$(win "$lib/go.work") CGO_ENABLED=1 \
		go build -buildmode=c-archive -buildvcs=false -o "$(win "$lib/liblxt.a")" .)
fi

# The archive, or the shared library where a target has none (Android)
if [ -f "$lib/liblxt.a" ]; then
	link="$lib/liblxt.a $libs"
else
	link="-L$lib -llxt -Wl,-rpath,$lib"
fi
flags='-Wall -Wextra -Werror -O2'
# shellcheck disable=SC2086 # flags and link are words each
$cc $flags -I"$inc" -o "$out/play-c$exe" "$here/c/play.c" $link
# shellcheck disable=SC2086
$cxx -std=c++20 $flags -I"$inc" -o "$out/play-cpp$exe" "$here/cpp/play.cpp" $link
echo "$out/play-c$exe $out/play-cpp$exe"
