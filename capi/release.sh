#!/bin/sh
# release.sh TARGET [VERSION]: on the system TARGET names (linux-amd64,
# linux-arm64, freebsd-amd64, darwin-arm64, windows-amd64), tests liblxt and packs
# dist/lxt-VERSION-TARGET with its headers, README and licenses. Run from the
# repository's root; the checkout's root module stands in for the version capi requires.
set -eu

target=${1:?usage: capi/release.sh TARGET [VERSION]}
version=${2:-dev}
[ -f capi/lxt.h ] || { echo "release.sh: run it from the repository's root" >&2; exit 2; }
# Go on Windows reads and writes Windows paths, and the shell takes POSIX ones
win() { if command -v cygpath >/dev/null 2>&1; then cygpath -w "$1"; else echo "$1"; fi; }
unx() { if command -v cygpath >/dev/null 2>&1; then cygpath -u "$1"; else echo "$1"; fi; }
root=$(pwd)

work=$(unx "${RUNNER_TEMP:-${TMPDIR:-/tmp}}")/lxt-$$
rm -rf "$work"
mkdir -p "$work/build"
trap 'rm -rf "$work"' EXIT
printf 'go 1.27.4\n\nuse %s\n\nreplace github.com/lixenwraith/terminal => %s\n' \
	"$(win "$root/capi")" "$(win "$root")" >"$work/go.work"
GOWORK=$(win "$work/go.work")
export GOWORK CGO_ENABLED=1

cd capi
host=$(go env GOOS)-$(go env GOARCH)
[ "$host" = "$target" ] || { echo "release.sh: this system builds $host, not $target" >&2; exit 2; }

# The generated files, and the library from C, C++, a loader and a pty
go test -count=1 ./...

pkg=lxt-$version-$target
stage=$work/$pkg
mkdir -p "$stage/include" "$stage/lib" "$stage/LICENSES"
build=$work/build
ld='-s -w -buildid='
case $target in
linux-* | freebsd-*) shared=liblxt.so ld="$ld -extldflags=-Wl,-soname,liblxt.so" ;;
darwin-*) shared=liblxt.dylib ld="$ld -extldflags=-Wl,-install_name,@rpath/liblxt.dylib" ;;
windows-*) shared=lxt.dll ;;
esac
go build -buildmode=c-shared -trimpath -buildvcs=false -ldflags="$ld" -o "$build/$shared" .
go build -buildmode=c-archive -trimpath -buildvcs=false -ldflags='-s -w -buildid=' -o "$build/liblxt.a" .
cp "$build/$shared" "$build/liblxt.a" "$stage/lib/"

# An MSVC program links lxt.dll through lxt.lib, which only names the exports
case $target in
windows-*)
	dlltool=dlltool
	for t in llvm-dlltool "/c/Program Files/LLVM/bin/llvm-dlltool.exe"; do
		if command -v "$t" >/dev/null 2>&1; then dlltool=$t && break; fi
	done
	"$dlltool" -m i386:x86-64 -d lxt.def -l "$stage/lib/lxt.lib"
	cp lxt.def "$stage/lib/"
	;;
esac

cp lxt.h lxt.hpp "$stage/include/"
cp README.md "$stage/"
cp ../LICENSE "$stage/LICENSES/terminal"
cp "$(unx "$(go env GOROOT)")/LICENSE" "$stage/LICENSES/go"
for m in github.com/lixenwraith/color golang.org/x/sys golang.org/x/term; do
	cp "$(unx "$(go list -m -f '{{.Dir}}' "$m")")/LICENSE" "$stage/LICENSES/$(echo "$m" | sed 's|.*/x/|x-|; s|.*/||')"
done

# The library as it ships loads, and has every call lxt.h declares
cc=$(go env CC)
exe=$build/load
libs=
case $target in
linux-*) libs=-ldl ;;
windows-*) exe=$exe.exe ;;
esac
$cc -Wall -Wextra -Werror -I. -o "$exe" testdata/load.c $libs
# shellcheck disable=SC2046 # an argument a call
"$exe" "$stage/lib/$shared" $(awk 'NR > 2 { print $1 }' lxt.def)

mkdir -p "$root/dist"
cd "$work"
case $target in
windows-*) 7z a -tzip -bd "$root/dist/$pkg.zip" "$pkg" >/dev/null ;;
*)
	if tar --version 2>/dev/null | grep -q 'GNU tar'; then
		tar --owner=0 --group=0 --numeric-owner -czf "$root/dist/$pkg.tar.gz" "$pkg"
	else
		tar --uid 0 --gid 0 -czf "$root/dist/$pkg.tar.gz" "$pkg"
	fi
	;;
esac
echo "dist/$pkg"
