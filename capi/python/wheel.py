#!/usr/bin/env python3
"""wheel.py ARCHIVE [OUT]: packs the wheel for a release archive's target,
liblxt-VERSION-py3-none-PLATFORM.whl in OUT (dist/): the package beside this script
with the archive's shared library and licenses. ARCHIVE is lxt-VERSION-TARGET's
.tar.gz, .zip or unpacked directory; --platform TAG names a platform the target
does not settle, as FreeBSD's, which a wheel carries by its release."""

import argparse
import base64
import hashlib
import os
import re
import shutil
import struct
import sys
import sysconfig
import tempfile
import zipfile

# Each target's platform tag and library; the Linux ones as the release builds them
TARGETS = {
    "linux-amd64": ("manylinux_2_28_x86_64", "liblxt.so"),
    "linux-arm64": ("manylinux_2_28_aarch64", "liblxt.so"),
    "linux-arm": ("manylinux_2_28_armv7l", "liblxt.so"),
    "linux-386": ("manylinux_2_17_i686", "liblxt.so"),
    "darwin-arm64": ("macosx_{}_arm64", "liblxt.dylib"),
    "darwin-amd64": ("macosx_{}_x86_64", "liblxt.dylib"),
    "windows-amd64": ("win_amd64", "lxt.dll"),
    "windows-arm64": ("win_arm64", "lxt.dll"),
    "windows-386": ("win32", "lxt.dll"),
    "freebsd-amd64": (None, "liblxt.so"),
}

SUMMARY = "A terminal of cell frames diffed and written without allocation, with keys, mouse and resizes as events"


def macos_floor(dylib):
    """The macOS a Mach-O library needs at least, MAJOR_MINOR, from its build version."""
    with open(dylib, "rb") as f:
        data = f.read()
    magic, _, _, _, ncmds = struct.unpack_from("<IiiII", data)
    if magic != 0xFEEDFACF:
        sys.exit(f"wheel.py: {dylib} is no 64-bit Mach-O library")
    at = 32
    for _ in range(ncmds):
        cmd, size = struct.unpack_from("<II", data, at)
        if cmd in (0x32, 0x24):  # LC_BUILD_VERSION holds it after its platform, LC_VERSION_MIN_MACOSX first
            v = struct.unpack_from("<I", data, at + (12 if cmd == 0x32 else 8))[0]
            return f"{v >> 16}_{v >> 8 & 0xFF if v >> 16 < 11 else 0}"
        at += size
    sys.exit(f"wheel.py: {dylib} names no macOS version")


def pep440(version):
    """A release's version as a wheel names it; dev, an untagged build's, sorts under every release."""
    if version == "dev":
        return "0.0.0.dev0"
    m = re.fullmatch(r"v?(\d+\.\d+\.\d+)(?:-?(a|b|rc)\.?(\d+))?", version)
    if not m:
        sys.exit(f"wheel.py: {version} is no version a wheel can carry")
    return m.group(1) + (m.group(2) + m.group(3) if m.group(2) else "")


def main():
    ap = argparse.ArgumentParser(description="Packs the liblxt wheel of a release archive's target.")
    ap.add_argument("archive")
    ap.add_argument("out", nargs="?", default="dist")
    ap.add_argument("--platform")
    args = ap.parse_args()

    with tempfile.TemporaryDirectory() as tmp:
        root = args.archive.rstrip("/\\")
        if os.path.isfile(root):
            shutil.unpack_archive(root, tmp)
            root = os.path.join(tmp, os.listdir(tmp)[0])
        m = re.fullmatch(r"lxt-(.+)-([a-z]+-[a-z0-9]+)", os.path.basename(root))
        if not m or m.group(2) not in TARGETS:
            sys.exit(f"wheel.py: {os.path.basename(root)} is no lxt-VERSION-TARGET of a target with a wheel")
        version, (platform, library) = pep440(m.group(1)), TARGETS[m.group(2)]
        shared = os.path.join(root, "lib", library)
        if args.platform:
            platform = args.platform
        elif platform is None:
            if not sys.platform.startswith("freebsd"):
                sys.exit("wheel.py: name the FreeBSD release with --platform, as freebsd_15_1_release_amd64")
            platform = re.sub(r"[-.]", "_", sysconfig.get_platform()).lower()
        elif "{}" in platform:
            platform = platform.format(macos_floor(shared))

        here = os.path.dirname(os.path.abspath(__file__))
        info = f"liblxt-{version}.dist-info"
        files = [(f"liblxt/{name}", os.path.join(here, "liblxt", name)) for name in sorted(os.listdir(os.path.join(here, "liblxt")))
                 if name.endswith(".py")]
        files.append((f"liblxt/{library}", shared))
        licenses = sorted(os.listdir(os.path.join(root, "LICENSES")))
        files += [(f"{info}/licenses/{name}", os.path.join(root, "LICENSES", name)) for name in licenses]
        metadata = "".join(line + "\n" for line in [
            "Metadata-Version: 2.4", "Name: liblxt", f"Version: {version}", f"Summary: {SUMMARY}",
            "Project-URL: Source, https://github.com/lixenwraith/terminal", "License-Expression: BSD-3-Clause",
            *(f"License-File: licenses/{name}" for name in licenses), "Requires-Python: >=3.9", "Requires-Dist: cffi>=1.15",
        ])
        wheel = f"Wheel-Version: 1.0\nGenerator: liblxt wheel.py\nRoot-Is-Purelib: false\nTag: py3-none-{platform}\n"

        os.makedirs(args.out, exist_ok=True)
        path = os.path.join(args.out, f"liblxt-{version}-py3-none-{platform}.whl")
        record = []
        with zipfile.ZipFile(path, "w", zipfile.ZIP_DEFLATED) as z:
            def add(name, data, mode=0o644):
                entry = zipfile.ZipInfo(name, (1980, 1, 1, 0, 0, 0))  # no clock in the wheel: one input, one file
                entry.compress_type, entry.external_attr = zipfile.ZIP_DEFLATED, (0o100000 | mode) << 16
                z.writestr(entry, data)
                digest = base64.urlsafe_b64encode(hashlib.sha256(data).digest()).rstrip(b"=").decode()
                record.append(f"{name},sha256={digest},{len(data)}")

            for name, source in files:
                with open(source, "rb") as f:
                    add(name, f.read(), 0o755 if source == shared else 0o644)
            add(f"{info}/METADATA", metadata.encode())
            add(f"{info}/WHEEL", wheel.encode())
            add(f"{info}/RECORD", "".join(line + "\n" for line in record + [f"{info}/RECORD,,"]).encode())
        print(path)


if __name__ == "__main__":
    main()
