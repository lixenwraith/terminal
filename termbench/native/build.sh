#!/bin/sh
# build.sh OUT: the native harness binaries into OUT, for termbench encode -native OUT.
# Fetches notcurses, FTXUI and termbox2 at the versions measured into OUT/src;
# ncurses is the system's. Needs a C and C++ compiler, cmake, git, cargo, and
# the ncursesw, libunistring and libdeflate headers (Debian: libncurses-dev,
# ncurses-term, libunistring-dev, libdeflate-dev)
set -eu
OUT=$(mkdir -p "${1:?usage: build.sh OUT}" && cd "$1" && pwd)
HERE=$(cd "$(dirname "$0")" && pwd)
SRC=$OUT/src
CFLAGS="-O3 -Wno-unused-result -I$HERE"
mkdir -p "$SRC"

fetch() { # fetch name url tag
	[ -d "$SRC/$1" ] || git clone -q --depth 1 --branch "$3" "$2" "$SRC/$1"
}
fetch notcurses https://github.com/dankamongmen/notcurses v3.0.18
fetch ftxui https://github.com/ArthurSonzogni/FTXUI v7.0.3
fetch termbox2 https://github.com/termbox/termbox2 v2.7.0

NC=$SRC/notcurses
[ -f "$NC/build/libnotcurses-core.a" ] || {
	cmake -S "$NC" -B "$NC/build" -DCMAKE_BUILD_TYPE=Release -DUSE_STATIC=on -DUSE_CXX=off \
		-DUSE_MULTIMEDIA=none -DUSE_PANDOC=off -DUSE_DOCTEST=off -DUSE_POC=off -DUSE_QRCODEGEN=off \
		-DUSE_GPM=off -DBUILD_EXECUTABLES=off -DBUILD_TESTING=off >/dev/null
	cmake --build "$NC/build" --target notcurses-core-static -j >/dev/null
}
FT=$SRC/ftxui
[ -f "$FT/build/libftxui-screen.a" ] || {
	cmake -S "$FT" -B "$FT/build" -DCMAKE_BUILD_TYPE=Release -DFTXUI_BUILD_EXAMPLES=off \
		-DFTXUI_BUILD_DOCS=off -DFTXUI_BUILD_TESTS=off -DFTXUI_ENABLE_INSTALL=off >/dev/null
	cmake --build "$FT/build" --target screen -j >/dev/null
}

cd "$HERE"
cc $CFLAGS -o "$OUT/bench-notcurses" notcurses.c -I"$NC/include" -I"$NC/build/include" \
	"$NC/build/libnotcurses-core.a" -lunistring -ldeflate -lncursesw -ltinfo -lm -lpthread
cc $CFLAGS -o "$OUT/bench-ncurses" ncurses.c -lncursesw -ltinfo
cc $CFLAGS -I"$SRC/termbox2" -o "$OUT/bench-termbox2" termbox2.c -lutil
c++ $CFLAGS -std=c++20 -o "$OUT/bench-ftxui" ftxui.cpp -I"$FT/include" "$FT/build/libftxui-screen.a"
cargo build -q --release --manifest-path rust/Cargo.toml --target-dir "$OUT/rust"
cp "$OUT/rust/release/bench-rust" "$OUT/"
