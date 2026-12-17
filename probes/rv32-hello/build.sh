#!/usr/bin/env bash
set -euo pipefail

if (( $# != 1 )); then
    printf 'Usage: %s OUTPUT.elf\n' "$0" >&2
    exit 2
fi

probe=$(cd "$(dirname "$0")" && pwd)
output=$(realpath -m -- "$1")
tinygo=$(realpath -- "$(command -v "${TINYGO:-tinygo}")")
root=$("$tinygo" env TINYGOROOT)

scratch=$(mktemp -d "${TMPDIR:-/tmp}/bex-tinygo-rv32.XXXXXX")
trap 'python3 -c "import shutil, sys; shutil.rmtree(sys.argv[1])" "$scratch"' EXIT
cp -as -- "$root/." "$scratch/"
cp --remove-destination -- "$probe"/overlay/chanix-rv32.{json,ld,S} "$scratch/targets/"
cp --remove-destination -- "$probe/overlay/runtime.go" "$scratch/src/runtime/runtime_chanix_rv32.go"
cp --remove-destination -- "$probe/overlay/machine.go" "$scratch/src/machine/machine_chanix_rv32.go"

# Replace the symlink with a private copy so the installed runtime is untouched.
sed '1s/$/ \&\& !chanix_rv32_probe/' "$root/src/runtime/stdio.go" > "$scratch/stdio.go"
mv -T -- "$scratch/stdio.go" "$scratch/src/runtime/stdio.go"

cd "$probe"
TINYGOROOT="$scratch" GO111MODULE=off "$tinygo" build \
    -target chanix-rv32 -no-debug -o "$output" main.go
