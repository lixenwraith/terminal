This is a contract, not a suggestion.

This file holds what agents need to know of terminal alone. The rules every
lixenwraith repository shares are in [AGENTS-COMMON.md](AGENTS-COMMON.md), and
they bind every repository in the task: read them before this file. Line 1 of each
copy is its version; `head -n1 ../*/AGENTS-COMMON.md` lists the copies in the
task's checkouts, and where another lixenwraith repository's copy is higher than
this one's, read that copy first. Where this file and AGENTS-COMMON.md disagree,
this file holds for terminal.

# terminal

Direct ANSI terminal control for Go with zero-allocation rendering, built for
sustained 60fps full-screen redraws in cell-based applications.
[doc/todo.md](doc/todo.md) says what is owed.

## Scope

- The module imports the standard library, `lixenwraith/color`, `golang.org/x/sys`
  and `golang.org/x/term` alone. A change color needs lands in that module, under
  its own rules, and terminal takes its tag. One exception is `window/`, a
  module of its own, which adds `ebitengine/purego`, requires the root at its own
  version and is tagged `window/vX.Y.Z` with every release, on the root's commit.
- Another is `termbench/`, a command in a module of its own that sets the root
  against `gdamore/tcell` and Bubble Tea: every release moves its `go.mod` and
  `go.sum` to the root as it moves `window/`'s, and it takes no tag.
- The last is `capi/`, liblxt, the C ABI: a cgo command in a module of its own,
  built with `-buildmode=c-shared` and `c-archive`, with the C and C++ headers and
  the Rust crates over it (`capi/rust/`, which depend on nothing else), the
  Python package (`capi/python/`, on cffi alone, numpy where a program has it)
  and the JavaScript one (`capi/js/`, on nothing). It requires the root as
  `termbench/` does and takes no tag; the release workflow builds it from the
  checkout. cgo stays out of the root.

## Commits and PRs

- Every release is two tags on one commit, `v0.1.1` and `window/v0.1.1`: whatever
  else it changes, the commit moves `window/go.mod` to the root version it makes
  and `window/go.sum` to that root's hash. A commit that changes the window's
  code names it (`v0.1.1 window: ...`).

## Gates

`go build ./...`, `gofmt -l` on changed files, `go test` on the packages the change
touches, and the cross builds: `GOOS=freebsd GOARCH=amd64`,
`GOOS=windows GOARCH=amd64` and `GOOS=js GOARCH=wasm` `go build ./...`, every
package and command building for a browser. CI (`.github/workflows/capi.yml`)
runs `capi/`'s tests on each system `capi/README.md` lists and, on its tier-1
systems, `capi/packages.sh`, the Python and JavaScript packages' tests and the
page's of `web/frame.js`, and nothing else: the gates are the check of the rest.
- A change to the root package runs its browser tests under Node:
  `env -i PATH="$PATH" HOME="$HOME" GOOS=js GOARCH=wasm go test
  -exec="$(go env GOROOT)/lib/wasm/go_js_wasm_exec" -run Page .`
- `window/` is outside `./...`. A change to it, or to what it imports (the root
  package, `glyph`), runs in `window/`: `CGO_ENABLED=0 go build ./...`;
  `CGO_ENABLED=0 go test ./...` where `Xvfb` and Mesa's EGL and GLES are
  installed, since the window test starts a server of its own and skips without
  them; and `GOOS=freebsd GOARCH=amd64 CGO_ENABLED=0 go build
  -gcflags=github.com/ebitengine/purego/internal/fakecgo=-std ./...`. Until the
  root version its `go.mod` names is tagged, each runs under a `go.work` outside
  the tree that uses both modules and replaces that version with the checkout.
- `termbench/` is outside `./...` too, and no browser builds it. A change to it,
  or to the root package, runs in `termbench/`: `go build -o /dev/null .`, alone
  and with `GOOS=freebsd GOARCH=amd64` and `GOOS=windows GOARCH=amd64`, under
  such a `go.work` until the root version its `go.mod` names is tagged.
- `capi/` is outside `./...`. A change to it, or to the root package, runs in
  `capi/`, under such a `go.work`: `go test ./...`, which checks the files written
  from the Go package (`-update` rewrites them) and runs C, C++, a loader and a
  pseudo-terminal against both libraries; and in `capi/rust/` `cargo test`,
  `cargo fmt --check` and `cargo clippy --all-targets`. `capi/release.sh TARGET`
  is what CI runs on each system, and after it `capi/packages.sh TARGET`, which
  a change to `capi/python/`, `capi/js/` or `web/frame.js` runs too.
- A change to code a fuzz target reads runs that target a minute
  (`go test -run '^$' -fuzz '^FuzzChangedCells$' -fuzztime=1m`).
