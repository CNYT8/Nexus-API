#!/usr/bin/env bash
# Build on the target platform. cgo always links target/release/libnexus_core.a.
set -euo pipefail
cd "$(dirname "$0")/.."

toolchain=1.88.0
case "$(uname -s)" in
    MINGW*|MSYS*|CYGWIN*)
        # MINGW64 and UCRT64 report the same GCC target triple but use different CRTs.
        "${CC:-gcc}" -E -x c - >/dev/null <<'EOF'
#include <_mingw.h>
#if !defined(__x86_64__) || !defined(__MINGW64__) || defined(_UCRT)
#error Use a 64-bit MinGW-w64 MINGW64 compiler (MSVCRT), not UCRT64 or MSVC.
#endif
EOF
        toolchain+=-x86_64-pc-windows-gnu
        export CARGO_TARGET_X86_64_PC_WINDOWS_GNU_LINKER="${CC:-gcc}"
        ;;
esac
case "$*" in
    --print-toolchain) printf '%s\n' "$toolchain"; exit 0 ;;
    ''|--test) ;;
    *) echo 'Usage: bash bin/build-native.sh [--test|--print-toolchain]' >&2; exit 2 ;;
esac

# A local build never installs a toolchain. CI provisions this version explicitly.
export RUSTUP_AUTO_INSTALL=0
if ! host=$(rustup run "$toolchain" rustc -vV | awk '$1 == "host:" { sub(/\r$/, "", $2); print $2 }') || [[ -z $host ]]; then
    echo "Install the required toolchain first: rustup toolchain install $toolchain --profile minimal" >&2
    exit 1
fi
crate=native/nexus-core
target_dir="$crate/target"
# Explicit target/target-dir prevent local Cargo config from selecting a different
# output/ABI while an old archive remains in the cgo link directory.
args=(--locked --release --manifest-path "$crate/Cargo.toml" --target "$host" --target-dir "$target_dir")
rustup run "$toolchain" cargo build "${args[@]}"
if [[ ${1:-} == --test ]]; then
    rustup run "$toolchain" cargo test "${args[@]}"
fi

built="$target_dir/$host/release/libnexus_core.a"
archive="$target_dir/release/libnexus_core.a"
mkdir -p "$target_dir/release" native/nexuscore
if [[ ! $built -ef $archive ]]; then
    ln -f "$built" "$archive" || cp -f "$built" "$archive"
fi
# Go tracks headers in the cgo package but not external static libraries.
# Change its cache key whenever the bytes to be linked change (no go clean -cache).
if command -v sha256sum >/dev/null; then
    digest=$(sha256sum < "$archive")
else
    digest=$(shasum -a 256 < "$archive")
fi
digest=${digest%% *}
[[ $digest =~ ^[0-9a-f]{64}$ ]]
printf '#define NEXUS_CORE_ARCHIVE_SHA256 "%s"\n' "$digest" > native/nexuscore/archive_id.h
