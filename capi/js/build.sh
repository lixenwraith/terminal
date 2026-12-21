#!/bin/sh
# build.sh ARCHIVE_DIR [VERSION]: builds the Node addon against an unpacked release
# archive (lxt-VERSION-TARGET) and packs, in OUT (dist/), the package, the one of
# the system it runs on, which holds the addon and the shared library beside it,
# and the page's (web/). NODE_HEADERS names Node's headers where the node on the
# path came without; CC is the compiler, MinGW's on Windows, DLLTOOL its dlltool.
set -eu

# A compiler for Windows takes Windows paths, and the shell POSIX ones
win() { if command -v cygpath >/dev/null 2>&1; then cygpath -m "$1"; else echo "$1"; fi; }
dir=$(win "${1:?usage: capi/js/build.sh ARCHIVE_DIR [VERSION]}")
version=${2:-dev}
if [ "$version" = dev ]; then version=0.0.0-dev; fi
here=$(win "$(cd "$(dirname "$0")" && pwd)")
out=${OUT:-dist}
platform=$(node -p process.platform) arch=$(node -p process.arch)
headers=${NODE_HEADERS:-$(node -p "require('path').resolve(process.execPath, '..', '..', 'include', 'node')")}
[ -f "$headers/node_api.h" ] || { echo "build.sh: no node_api.h in $headers: set NODE_HEADERS" >&2; exit 2; }

work=$(win "$(mktemp -d)")
trap 'rm -rf "$work"' EXIT
pkg=$work/lxt-$platform-$arch
mkdir -p "$pkg" "$work/lxt" "$out"
cc=${CC:-cc}
flags="-O2 -Wall -Wextra -Werror -I$dir/include -isystem $headers"
# A node built on the system's libuv, as FreeBSD's is, leaves uv.h beside its own directory
if [ ! -f "$headers/uv.h" ] && [ -f "$headers/../uv.h" ]; then flags="$flags -isystem $headers/.."; fi
# The addon finds the library beside itself; Node's own calls resolve as it loads
# shellcheck disable=SC2086,SC2016 # flags are words each, and $ORIGIN is the loader's
case $platform in
darwin)
	lib=liblxt.dylib
	$cc $flags -bundle -undefined dynamic_lookup -o "$pkg/lxt.node" "$here/addon.c" -L"$dir/lib" -llxt -Wl,-rpath,@loader_path
	;;
win32)
	lib=lxt.dll
	{ printf 'LIBRARY node.exe\nEXPORTS\n' && grep -o 'napi_[a-z0-9_]*' "$here/addon.c" | sort -u; } >"$work/node.def"
	${DLLTOOL:-dlltool} -d "$work/node.def" -l "$work/libnode.a"
	${CC:-gcc} $flags -shared -static-libgcc -o "$pkg/lxt.node" "$here/addon.c" "$work/libnode.a" "$dir/lib/lxt.dll"
	;;
*)
	lib=liblxt.so
	$cc $flags -shared -fPIC -o "$pkg/lxt.node" "$here/addon.c" -L"$dir/lib" -llxt '-Wl,-rpath,$ORIGIN'
	;;
esac
cp "$dir/lib/$lib" "$pkg/"
cp -R "$dir/LICENSES" "$pkg/"

node - "$here" "$work" "$version" "$platform" "$arch" "$lib" <<'JS'
const fs = require('fs'), path = require('path');
const [here, work, version, platform, arch, lib] = process.argv.slice(2);
const main = JSON.parse(fs.readFileSync(path.join(here, 'package.json'), 'utf8'));
main.version = version;
for (const name in main.optionalDependencies) main.optionalDependencies[name] = version;
fs.writeFileSync(path.join(work, 'lxt', 'package.json'), JSON.stringify(main, null, 2) + '\n');
for (const file of main.files) fs.copyFileSync(path.join(here, file), path.join(work, 'lxt', file));
fs.copyFileSync(path.join(here, '..', 'README.md'), path.join(work, 'lxt', 'README.md'));
fs.writeFileSync(path.join(work, `lxt-${platform}-${arch}`, 'package.json'), JSON.stringify({
    name: `${main.name}-${platform}-${arch}`, version: version,
    description: `${main.name}'s addon and shared library for ${platform} on ${arch}`,
    license: main.license, repository: main.repository, os: [platform], cpu: [arch], files: ['lxt.node', lib, 'LICENSES'],
}, null, 2) + '\n');
const web = path.join(here, '..', '..', 'web'), page = JSON.parse(fs.readFileSync(path.join(web, 'package.json'), 'utf8'));
page.version = version;
fs.mkdirSync(path.join(work, 'page'));
fs.writeFileSync(path.join(work, 'page', 'package.json'), JSON.stringify(page, null, 2) + '\n');
for (const file of [...page.files, 'README.md']) fs.copyFileSync(path.join(web, file), path.join(work, 'page', file));
JS
(cd "$work" && npm pack --silent ./lxt "./lxt-$platform-$arch" ./page >/dev/null)
mv "$work"/*.tgz "$out/"
ls "$out"/lixenwraith-lxt-*"$version".tgz
