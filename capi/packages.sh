#!/bin/sh
# packages.sh TARGET [VERSION]: after release.sh, packs and tests the Python and
# JavaScript packages over dist/lxt-VERSION-TARGET: the wheel, installed alone,
# and the addon with its package, each through its tests and, where the system
# has pseudo-terminals, a session; then the page's encoder against Go's. PYTHON
# names the interpreter, RUNTIMES the JavaScript runtimes to test (node bun deno).
set -eu

target=${1:?usage: capi/packages.sh TARGET [VERSION]}
version=${2:-dev}
[ -f capi/lxt.h ] || { echo "packages.sh: run it from the repository's root" >&2; exit 2; }
unx() { if command -v cygpath >/dev/null 2>&1; then cygpath -u "$1"; else echo "$1"; fi; }
work=$(unx "${RUNNER_TEMP:-${TMPDIR:-/tmp}}")/lxt-packages-$$
rm -rf "$work"
mkdir -p "$work/app"
trap 'rm -rf "$work"' EXIT
dir=$work/lxt-$version-$target
python=${PYTHON:-python3}
case $target in
windows-*) "$python" -c 'import shutil, sys; shutil.unpack_archive(*sys.argv[1:])' "dist/lxt-$version-$target.zip" "$work" ;;
*) tar -xzf "dist/lxt-$version-$target.tar.gz" -C "$work" ;;
esac
# A session needs a pseudo-terminal, which host.py is; Windows has none of the kind
session() { case $target in windows-*) ;; *) "$vpy" capi/testdata/host.py "$@" ;; esac; }

# shellcheck disable=SC2086 # VENV and PIP_ALSO are words each
"$python" -m venv ${VENV:-} "$work/venv"
vpy=$work/venv/bin/python
case $target in windows-*) vpy=$work/venv/Scripts/python.exe ;; esac
# shellcheck disable=SC2086
"$vpy" -m pip install --quiet "$("$python" capi/python/wheel.py "$dir" dist)" ${PIP_ALSO:-}
"$vpy" -m unittest discover -s capi/python/tests
session "$vpy" capi/python/tests/session.py

# The packages as npm would lay them out, with no registry asked
packed=$(OUT=dist sh capi/js/build.sh "$dir" "$version")
for tgz in $packed; do
	rm -rf "$work/package"
	tar -xzf "$tgz" -C "$work"
	name=$(sed -n 's/^  "name": "\(.*\)",$/\1/p' "$work/package/package.json")
	mkdir -p "$work/app/node_modules/$(dirname "$name")"
	mv "$work/package" "$work/app/node_modules/$name"
done
cp capi/js/test.mjs capi/js/session.mjs "$work/app/"
printf '{"type": "module", "dependencies": {"@lixenwraith/lxt": "*"}}\n' >"$work/app/package.json"
for runtime in ${RUNTIMES-node bun deno}; do
	run=$runtime
	if [ "$runtime" = deno ]; then run='deno run -A'; fi
	# shellcheck disable=SC2086 # run is a command and its arguments
	(cd "$work/app" && $run ./test.mjs)
	session sh -c "cd '$work/app' && exec $run ./session.mjs"
done

# The page's encoder under Node; wasm_exec holds argv and the environment in 8 KB
GOOS=js GOARCH=wasm go test -count=1 -run 'PagesEncoderEncodes|PageDraws' \
	-exec="env -i ${SYSTEMROOT:+SystemRoot=$SYSTEMROOT} $(command -v node) $(unx "$(go env GOROOT)")/lib/wasm/wasm_exec_node.js" .
# The two packages of no system ship as one run packed them, linux-amd64's
case $target in linux-amd64) ;; *) rm -f dist/lixenwraith-lxt-[0-9]*.tgz dist/lixenwraith-terminal-page-*.tgz ;; esac
echo "packages: $target ok"
