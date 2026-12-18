// Links liblxt: from LXT_LIB_DIR, a release archive's lib/, or else as an archive
// built from this checkout's capi/ by `go build`, which needs Go and a C compiler.
// An MSVC target links lxt.dll through lxt.lib, so it takes LXT_LIB_DIR.
use std::env;
use std::fs;
use std::path::{Path, PathBuf};
use std::process::Command;

fn main() {
    println!("cargo:rerun-if-env-changed=LXT_LIB_DIR");
    println!("cargo:rerun-if-env-changed=GOWORK");
    if env::var_os("DOCS_RS").is_some() {
        return;
    }
    let os = env::var("CARGO_CFG_TARGET_OS").unwrap();
    let lib_dir = env::var_os("LXT_LIB_DIR").map(PathBuf::from);
    if env::var("CARGO_CFG_TARGET_ENV").as_deref() == Ok("msvc") {
        let dir = lib_dir.unwrap_or_else(|| {
            panic!("an MSVC target links lxt.dll through lxt.lib: set LXT_LIB_DIR to a release archive's lib/")
        });
        println!("cargo:rustc-link-search=native={}", dir.display());
        println!("cargo:rustc-link-lib=dylib=lxt");
        return;
    }

    // The archive is linked from OUT_DIR, alone: beside a shared library of the
    // same name, a linker such as macOS's takes that one instead
    let out = PathBuf::from(env::var("OUT_DIR").unwrap());
    let archive = out.join("liblxt.a");
    match lib_dir {
        Some(dir) => {
            let from = dir.join("liblxt.a");
            println!("cargo:rerun-if-changed={}", from.display());
            fs::copy(&from, &archive).unwrap_or_else(|e| panic!("{}: {e}", from.display()));
        }
        None => {
            let capi = Path::new(&env::var("CARGO_MANIFEST_DIR").unwrap()).join("../..");
            if !capi.join("lxt.h").exists() {
                panic!("set LXT_LIB_DIR to a release archive's lib/: no capi/ checkout to build liblxt from");
            }
            build(&capi, &archive, &os);
        }
    }
    println!("cargo:rustc-link-search=native={}", out.display());
    println!("cargo:rustc-link-lib=static=lxt");
    match os.as_str() {
        "windows" => ["winmm", "ntdll", "ws2_32"]
            .iter()
            .for_each(|l| println!("cargo:rustc-link-lib={l}")),
        "macos" => {}
        _ => println!("cargo:rustc-link-lib=pthread"),
    }
}

// build writes the C archive of capi/ for the target, rebuilt as its Go or C
// sources, or the root package's, change
fn build(capi: &Path, lib: &Path, os: &str) {
    for dir in [capi, &capi.join("..")] {
        for entry in fs::read_dir(dir).unwrap().flatten() {
            let p = entry.path();
            if matches!(
                p.extension().and_then(|e| e.to_str()),
                Some("go" | "c" | "h" | "mod" | "sum")
            ) {
                println!("cargo:rerun-if-changed={}", p.display());
            }
        }
    }
    let goos = match os {
        "macos" => "darwin",
        other => other,
    };
    let goarch = match env::var("CARGO_CFG_TARGET_ARCH").unwrap().as_str() {
        "x86_64" => "amd64",
        "aarch64" => "arm64",
        "x86" => "386",
        other => other,
    }
    .to_string();
    let go = env::var("GO").unwrap_or_else(|_| "go".into());
    let status = Command::new(&go)
        .current_dir(capi)
        .args([
            "build",
            "-buildmode=c-archive",
            "-trimpath",
            "-buildvcs=false",
            "-o",
        ])
        .arg(lib)
        .arg(".")
        .env("GOOS", goos)
        .env("GOARCH", goarch)
        .env("CGO_ENABLED", "1")
        .status()
        .unwrap_or_else(|e| {
            panic!("{go}: {e}: liblxt is built with Go, or taken from LXT_LIB_DIR")
        });
    if !status.success() {
        panic!("go build -buildmode=c-archive of {} failed", capi.display());
    }
}
