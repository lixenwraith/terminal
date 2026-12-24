#!/bin/sh
# release.sh TARGET [VERSION]: builds liblxt for TARGET, GOOS-GOARCH (linux-amd64,
# windows-386, android-arm64, ...), tests it where it runs, and packs
# dist/lxt-VERSION-TARGET. CROSS=1 builds alone, with CC a compiler for TARGET;
# DLLTOOL names Windows' dlltool. Run from the repository's root; the checkout's
# root module stands in for the version capi requires.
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
GOOS=${target%%-*} GOARCH=${target#*-}
export GOOS GOARCH
if [ "$GOARCH" = arm ]; then export GOARM="${GOARM:-7}"; fi
cross=${CROSS:-0}
# Go's library start reads argc and argv from its constructor's arguments, which
# musl does not pass: the library crashes as it starts there
if [ "$cross" = 0 ] && [ "$GOOS" = linux ] && ldd --version 2>&1 | grep -qi musl; then
	echo "release.sh: Go's c-archive and c-shared do not start on musl" >&2
	exit 2
fi

# The generated files, and the library from C, C++, a loader and a pty
if [ "$cross" = 0 ]; then go test -count=1 ./...; fi

pkg=lxt-$version-$target
stage=$work/$pkg
mkdir -p "$stage/include" "$stage/lib" "$stage/LICENSES"
build=$work/build
ld='-s -w -buildid='
case $target in
linux-* | freebsd-* | android-*) shared=liblxt.so ld="$ld -extldflags=-Wl,-soname,liblxt.so" ;;
darwin-*) shared=liblxt.dylib ld="$ld -extldflags=-Wl,-install_name,@rpath/liblxt.dylib" ;;
windows-*) shared=lxt.dll ;;
esac
go build -buildmode=c-shared -trimpath -buildvcs=false -ldflags="$ld" -o "$build/$shared" .
cp "$build/$shared" "$stage/lib/"
if [ "$GOOS" != android ]; then # Go builds no C archive for Android
	go build -buildmode=c-archive -trimpath -buildvcs=false -ldflags='-s -w -buildid=' -o "$build/liblxt.a" .
	cp "$build/liblxt.a" "$stage/lib/"
fi

# The command lxt_guard names, where a terminal can have a guard
case $target in
linux-* | freebsd-*)
	mkdir -p "$stage/bin"
	CGO_ENABLED=0 go build -trimpath -buildvcs=false -ldflags='-s -w -buildid=' -o "$stage/bin/lxt-guard" ./guard
	;;
esac

# An MSVC program links lxt.dll through lxt.lib, which only names the exports
case $target in
windows-*)
	dlltool=${DLLTOOL:-dlltool}
	if [ -z "${DLLTOOL:-}" ]; then
		for t in llvm-dlltool "/c/Program Files/LLVM/bin/llvm-dlltool.exe"; do
			if command -v "$t" >/dev/null 2>&1; then dlltool=$t && break; fi
		done
	fi
	case $GOARCH in amd64) machine=i386:x86-64 ;; 386) machine=i386 ;; *) machine=$GOARCH ;; esac
	# shellcheck disable=SC2086 # DLLTOOL may be a command and its arguments
	$dlltool -m $machine -d lxt.def -l "$stage/lib/lxt.lib"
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
if [ "$cross" = 0 ]; then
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
fi

mkdir -p "$root/dist"
cd "$work"
case $target in
windows-*) # 7-Zip where the runner has it, Windows' own bsdtar where not
	if command -v 7z >/dev/null 2>&1; then
		7z a -tzip -bd "$root/dist/$pkg.zip" "$pkg" >/dev/null
	else
		/c/Windows/System32/tar.exe -a -c -f "$(win "$root/dist/$pkg.zip")" "$pkg"
	fi
	;;
*)
	if tar --version 2>/dev/null | grep -q 'GNU tar'; then
		tar --owner=0 --group=0 --numeric-owner -czf "$root/dist/$pkg.tar.gz" "$pkg"
	else
		tar --uid 0 --gid 0 -czf "$root/dist/$pkg.tar.gz" "$pkg"
	fi
	;;
esac
echo "dist/$pkg"
