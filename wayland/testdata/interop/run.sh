#!/bin/sh
# SPDX-FileCopyrightText: 2026 UnionTech Software Technology Co., Ltd.
# SPDX-License-Identifier: GPL-3.0-or-later
set -eu

fixtures=$(CDPATH='' cd -- "$(dirname -- "$0")" && pwd)
root=$(CDPATH='' cd -- "$fixtures/../../.." && pwd)
work=$(mktemp -d /tmp/dde-wayland.XXXXXXXX)
server=
cleanup() {
    if [ -n "$server" ]; then
        kill "$server" 2>/dev/null || true
        wait "$server" 2>/dev/null || true
    fi
    rm -rf -- "$work"
}
trap cleanup EXIT
trap 'exit 1' HUP INT TERM

mkdir -p "$work/src/github.com/linuxdeepin" "$work/client" "$work/runtime"
chmod 700 "$work/runtime"
ln -s "$root" "$work/src/github.com/linuxdeepin/dde-api"
export GO111MODULE=off GOPATH="$work" CGO_ENABLED=0

wayland-scanner server-header "$fixtures/probe.xml" "$work/probe-server.h"
wayland-scanner private-code "$fixtures/probe.xml" "$work/probe.c"
# pkg-config intentionally expands to separate compiler flags.
${CC:-cc} -Wall -Wextra -Werror -I"$work" "$fixtures/server.c" "$work/probe.c" \
    $(pkg-config --cflags --libs wayland-server) -o "$work/server"
go run "$root/cmd/go-wayland-scanner/main.go" -package main \
    -o "$work/client/probe_gen.go" "$fixtures/probe.xml"
cp "$fixtures/client.go" "$work/client/"
(cd "$work/client" && go build -o "$work/probe-client" .)

export XDG_RUNTIME_DIR="$work/runtime" WAYLAND_DISPLAY=dde-go-test
"$work/server" "$WAYLAND_DISPLAY" &
server=$!
for attempt in $(seq 100); do
    [ ! -S "$XDG_RUNTIME_DIR/$WAYLAND_DISPLAY" ] || break
    kill -0 "$server" || exit 1
    sleep 0.02
done
for mode in '' server client 1; do
    if ! WAYLAND_DEBUG="$mode" "$work/probe-client" 2>"$work/trace"; then
        cat "$work/trace" >&2
        exit 1
    fi
    case "$mode" in
        ''|server) test ! -s "$work/trace" ;;
        client|1)
            grep -E '^\[wayland\] -> wl_registry@[0-9]+\.bind\(name=[0-9]+, interface="dde_go_probe", version=2, id=new dde_go_probe@[0-9]+\)$' "$work/trace"
            grep -E '^\[wayland\] -> dde_go_probe@[0-9]+\.send_values\(signed_value=-123, flags=2147483649, fraction=-1\.25, text="布局!", optional=null, data=array\[3\], child=dde_go_probe_child@[0-9]+, maybe_child=null, file=fd [0-9]+\)$' "$work/trace"
            grep -E '^\[wayland\] <- dde_go_probe@[0-9]+\.values\(signed_value=-456, flags=2147483649, fraction=1\.5, text="应答!", optional="", data=array\[3\], child=dde_go_probe_child@[0-9]+, maybe_child=dde_go_probe_child@[0-9]+, file=fd [0-9]+\)$' "$work/trace"
            grep -E '^\[wayland\] <- dde_go_probe@[0-9]+\.child_created\(id=new dde_go_probe_child@[0-9]+\)$' "$work/trace"
            grep -E '^\[wayland\] <- dde_go_probe_child@[0-9]+\.child_file\(file=fd [0-9]+\)$' "$work/trace"
            grep -E '^\[wayland\] -> dde_go_probe@[0-9]+\.destroy\(\)$' "$work/trace"
            ;;
    esac
done
