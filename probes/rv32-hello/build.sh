#!/usr/bin/env bash
set -euo pipefail

if (( $# < 1 || $# > 2 )); then
    printf 'Usage: %s OUTPUT.elf [hello|runtime|ssh|unix-server|unix-client|websocket|pty]\n' "$0" >&2
    exit 2
fi

probe=$(cd "$(dirname "$0")" && pwd)
output=$(realpath -m -- "$1")
tinygo=$(realpath -- "$(command -v "${TINYGO:-tinygo}")")
root=$("$tinygo" env TINYGOROOT)

profile=${2:-hello}
compiler_flags=()
case "$profile" in
    hello) target=chanix-rv32; startup=startup_hello; source=main.go ;;
    runtime) target=chanix-rv32-tasks; startup=startup_tasks; source=runtime/main.go ;;
    ssh) target=chanix-rv32-ssh; startup=startup_tasks; source=ssh/main.go ;;
    websocket) target=chanix-rv32-tasks; startup=startup_tasks; source=websocket/main.go ;;
    pty) target=chanix-rv32-unix; startup=startup_tasks; source=pty/main.go ;;
    unix-server|unix-client)
        target=chanix-rv32-unix
        startup=startup_tasks
        source=./unix
        compiler_flags=(-tags "chanix_${2//-/_}")
        ;;
    *)
        printf 'Unknown RV32 profile %s\n' "$2" >&2
        exit 2
        ;;
esac

scratch=$(mktemp -d "${TMPDIR:-/tmp}/bex-tinygo-rv32.XXXXXX")
trap 'python3 -c "import shutil, sys; shutil.rmtree(sys.argv[1])" "$scratch"' EXIT
cp -as -- "$root/." "$scratch/"
cp --remove-destination -- "$probe"/overlay/chanix-rv32.{json,ld,S} "$scratch/targets/"
cp --remove-destination -- "$probe/overlay/runtime.go" "$scratch/src/runtime/runtime_chanix_rv32.go"
cp --remove-destination -- "$probe/overlay/$startup.go" "$scratch/src/runtime/runtime_chanix_rv32_startup.go"
cp --remove-destination -- "$probe/overlay/machine.go" "$scratch/src/machine/machine_chanix_rv32.go"

# Replace the symlink with a private copy so the installed runtime is untouched.
sed '1s/$/ \&\& !chanix_rv32_probe/' "$root/src/runtime/stdio.go" > "$scratch/stdio.go"
mv -T -- "$scratch/stdio.go" "$scratch/src/runtime/stdio.go"

if [[ "$startup" == startup_tasks ]]; then
    cp --remove-destination -- "$probe"/overlay/chanix-rv32-{tasks.json,clock.S} "$scratch/targets/"
    cp --remove-destination -- "$probe/overlay/interrupt.go" "$scratch/src/runtime/interrupt/interrupt_chanix_rv32.go"
    sed '1s/$/ \&\& !chanix_rv32_probe/' "$root/src/runtime/interrupt/interrupt_tinygoriscv.go" > "$scratch/interrupt.go"
    mv -T -- "$scratch/interrupt.go" "$scratch/src/runtime/interrupt/interrupt_tinygoriscv.go"

    # TinyGo's bare-metal switch masks machine interrupts. The CHANIX
    # scheduler probe runs on one userspace thread and cannot touch mstatus.
    python3 - "$root/src/internal/task/task_stack_tinygoriscv.S" "$scratch/targets/chanix-rv32-task.S" <<'PYTASK'
import pathlib
import sys

source, output = map(pathlib.Path, sys.argv[1:])
assembly = source.read_text()
for privileged in (
    "    csrrci t0, mstatus, 8\n",
    "    andi t0, t0, 8\n    beqz t0, 2f\n    csrsi mstatus, 8\n2:\n",
):
    if assembly.count(privileged) != 1:
        raise SystemExit("TinyGo RV32 task switch differs from the supported version")
    assembly = assembly.replace(privileged, "")
output.write_text(assembly)
PYTASK
fi

if [[ "$target" == chanix-rv32-ssh ]]; then
    cp --remove-destination -- "$probe"/overlay/chanix-rv32-{ssh.json,stream.S} "$scratch/targets/"
fi

if [[ "$target" == chanix-rv32-unix ]]; then
    cp --remove-destination -- "$probe"/overlay/chanix-rv32-unix.{json,S} "$scratch/targets/"
fi

module_mode=off
cd "$probe"
if [[ "$profile" == websocket ]]; then
    # Use the locked Gorilla sources and include only the server package files.
    dependency=$(go list -mod=readonly -f '{{.Dir}}' github.com/gorilla/websocket)
    mkdir -p "$scratch/websocket" "$scratch/probe"
    for file in compression conn doc join json mask mask_safe prepared server util; do
        cp -- "$dependency/$file.go" "$scratch/websocket/"
    done
    cp -- "$dependency/go.mod" "$dependency/LICENSE" "$scratch/websocket/"
    cp -- "$source" "$scratch/probe/main.go"
    cd "$scratch/probe"
    GO111MODULE=on go mod init rex-elf-probe
    GO111MODULE=on go mod edit -require=github.com/gorilla/websocket@v1.5.3 \
        -replace=github.com/gorilla/websocket=../websocket
    module_mode=on
    source=.
fi
TINYGOROOT="$scratch" GO111MODULE="$module_mode" "$tinygo" build \
    -target "$target" "${compiler_flags[@]}" -no-debug -o "$output" "$source"
