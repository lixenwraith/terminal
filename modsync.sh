#!/usr/bin/env bash
# modsync.sh: pin the modules nested in this repository that require the root
# (window/, termbench/) to a root version before its tag exists, as a release
# commit must: go.mod names the version, go.sum the hash its tag will verify.
#
#   ./modsync.sh update vX.Y.Z  require the root at vX.Y.Z in each such module,
#                               tidy it against this checkout, and write the
#                               root's go.sum lines, hashed from the work tree as
#                               `git add -A` would stage it
#   ./modsync.sh check [rev]    verify those lines at rev (default HEAD), the
#                               commit to tag: a version already tagged is hashed
#                               from its tag, any other from rev
#
# h1 is base64(sha256(M)), M one line per file of the module zip in byte order:
# "<hex sha256 of the file>  <module>@<version>/<path>"; the /go.mod h1 is the
# same over the one line "<hex sha256 of go.mod>  go.mod". The zip holds the
# regular files `git archive` gives, less every directory with a go.mod of its
# own and vendor/*/...: editing window/ or termbench/ never moves the root's
# hash, any other tracked file does.
set -euo pipefail

die() { printf 'modsync: %s\n' "$*" >&2; exit 1; }
usage() { sed -n 's/^#   //p' "$0" >&2; exit 2; }

cd "$(git rev-parse --show-toplevel)"
mod=$(awk '$1 == "module" { print $2; exit }' go.mod)
[[ -n $mod ]] || die 'no module line in go.mod'
tmp=$(mktemp -d)
trap 'rm -rf "$tmp"' EXIT

hex() { openssl dgst -sha256 -r | { read -r h _ && printf '%s' "$h"; }; }
b64() { openssl dgst -sha256 -binary | openssl base64 -A; }

# sums <tree-ish> <version>: the root's two go.sum lines for version at tree-ish.
sums() {
	local -A oid=() moddir=()
	local -a files
	local rec mode id p d base
	while IFS= read -r -d '' rec; do
		read -r mode _ id <<<"${rec%%$'\t'*}"
		p=${rec#*$'\t'}
		if [[ $mode != 100644 && $mode != 100755 ]]; then continue; fi
		oid[$p]=$id
		base=${p##*/}
		if [[ $p == */* && ${base,,} == go.mod ]]; then moddir[${p%/*}]=1; fi
	done < <(git ls-tree -r -z --full-tree "$1")
	[[ -n ${oid[go.mod]-} ]] || die "no go.mod at $1"
	mapfile -d '' -t files < <(printf '%s\0' "${!oid[@]}" | LC_ALL=C sort -z)
	printf '%s %s h1:%s\n' "$mod" "$2" "$(
		for p in "${files[@]}"; do
			d=$p
			while [[ $d == */* ]]; do
				d=${d%/*}
				if [[ -n ${moddir[$d]-} ]]; then continue 2; fi
			done
			case $p in
			vendor/*/* | .hg_archival.txt) continue ;;
			*/vendor/*) if [[ ${p:8} == */* ]]; then continue; fi ;; # x/mod's offset quirk
			esac
			printf '%s  %s@%s/%s\n' "$(git cat-file blob "${oid[$p]}" | hex)" "$mod" "$2" "$p"
		done | b64
	)"
	printf '%s %s/go.mod h1:%s\n' "$mod" "$2" \
		"$(printf '%s  go.mod\n' "$(git cat-file blob "${oid[go.mod]}" | hex)" | b64)"
}

# req: the version of the root that the go.mod on stdin requires, if any.
req() {
	awk -v m="$mod" '
		$1 == ")" { blk = ""; next }
		$2 == "(" { blk = $1; next }
		blk == "require" && $1 == m { print $2; exit }
		blk == "" && $1 == "require" && $2 == m { print $3; exit }'
}

# moddirs <tree-ish>: every directory below the root holding a go.mod, NUL-ended.
moddirs() {
	local p
	while IFS= read -r -d '' p; do
		if [[ $p == */go.mod ]]; then printf '%s\0' "${p%/go.mod}"; fi
	done < <(git ls-tree -r -z --name-only --full-tree "$1")
}

# requirers <tree-ish>: those of them whose go.mod requires the root, NUL-ended.
requirers() {
	local d
	while IFS= read -r -d '' d; do
		if [[ -n $(git cat-file blob "$1:$d/go.mod" | req) ]]; then printf '%s\0' "$d"; fi
	done < <(moddirs "$1")
}

# worktree: a tree object of the work tree as `git add -A` would stage it, built
# in a scratch copy of the index; the real index is left as it is.
worktree() {
	cp "$(git rev-parse --git-path index)" "$tmp/index" 2>/dev/null || :
	GIT_INDEX_FILE=$tmp/index git add -A
	GIT_INDEX_FILE=$tmp/index git write-tree
}

update() {
	local ver=$1 tree lines d i
	local -a dirs all
	local re='^v(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)\.(0|[1-9][0-9]*)(-[0-9A-Za-z.-]+)?$'
	[[ $ver =~ $re ]] || die "not a release version: $ver"
	if git rev-parse -q --verify "refs/tags/$ver" >/dev/null; then
		die "$ver is tagged, its hash fixed: go get $mod@$ver in each module instead"
	fi
	tree=$(worktree)
	mapfile -d '' -t dirs < <(requirers "$tree")
	((${#dirs[@]})) || die "no module below the root requires $mod"
	lines=$(sums "$tree" "$ver")
	# Tidy a copy of each against this checkout, the way the gates' go.work does,
	# so the replace never reaches a go.mod; write nothing until all have tidied.
	for i in "${!dirs[@]}"; do
		d=${dirs[i]}
		cp "$d/go.mod" "$tmp/$i.mod"
		cp "$d/go.sum" "$tmp/$i.sum" 2>/dev/null || : >"$tmp/$i.sum"
		go mod edit -require="$mod@$ver" -replace="$mod@$ver=$PWD" "$tmp/$i.mod"
		(cd "$d" && GOWORK=off go mod tidy -modfile="$tmp/$i.mod")
		go mod edit -dropreplace="$mod@$ver" "$tmp/$i.mod"
		{
			awk -v m="$mod" -v v="$ver" '$1 != m || ($2 != v && $2 != v "/go.mod")' "$tmp/$i.sum"
			printf '%s\n' "$lines"
		} | LC_ALL=C sort -s -k1,1 >"$tmp/$i.new"
	done
	for i in "${!dirs[@]}"; do
		d=${dirs[i]}
		cat "$tmp/$i.mod" >"$d/go.mod"
		cat "$tmp/$i.new" >"$d/go.sum"
		printf 'pinned %s/ to %s\n' "$d" "$ver"
	done
	printf '%s\n' "$lines"
	mapfile -d '' -t all < <(moddirs "$tree")
	if ! git diff --quiet HEAD "$tree" -- . "${all[@]/#/:(exclude)}"; then
		printf 'hashed with these changes to the root, not in HEAD; commit them as they are:\n' >&2
		git diff --stat HEAD "$tree" -- . "${all[@]/#/:(exclude)}" >&2
	fi
}

check() {
	local rev d ver src from want have bad=0
	local -A memo=()
	local -a dirs
	rev=$(git rev-parse -q --verify "${1:-HEAD}^{commit}") || die "not a commit: ${1:-HEAD}"
	mapfile -d '' -t dirs < <(requirers "$rev")
	((${#dirs[@]})) || die "no module below the root requires $mod at $rev"
	for d in "${dirs[@]}"; do
		ver=$(git cat-file blob "$rev:$d/go.mod" | req)
		src=$rev from="$(git rev-parse --short "$rev"), untagged"
		if git rev-parse -q --verify "refs/tags/$ver^{commit}" >/dev/null; then
			src=refs/tags/$ver from="tag $ver"
		fi
		[[ -n ${memo[$ver]-} ]] || memo[$ver]=$(sums "$src" "$ver")
		want=${memo[$ver]}
		have=$(git cat-file blob "$rev:$d/go.sum" 2>/dev/null |
			awk -v m="$mod" -v v="$ver" '$1 == m && ($2 == v || $2 == v "/go.mod")')
		if [[ $have == "$want" ]]; then
			printf 'ok     %s/ requires %s, hash from %s\n' "$d" "$ver" "$from"
		else
			bad=1
			printf 'stale  %s/ requires %s, hash from %s\nwant:\n%s\nhave:\n%s\n' \
				"$d" "$ver" "$from" "$want" "${have:-(none)}" >&2
		fi
	done
	return "$bad"
}

case ${1-} in
update) (($# == 2)) || usage; update "$2" ;;
check) (($# <= 2)) || usage; check "${2-}" ;;
*) usage ;;
esac
