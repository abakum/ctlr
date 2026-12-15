#!/bin/sh
set -eu

target=$1
explicit_go=
if [ "$#" -gt 1 ]; then
    explicit_go=$2
    if [ -z "$explicit_go" ]; then
        printf '%s: GO must name a Go executable\n' "$target" >&2
        exit 1
    fi
fi

run_go() {
    if [ -n "$explicit_go" ]; then
        "$go_cmd" "$@"
    else
        env -u PKG_CONFIG_PATH -u PKG_CONFIG_LIBDIR -u LIBRARY_PATH -u LD_LIBRARY_PATH \
            -u GOROOT -u CXX PATH=/usr/bin:/bin CC=/usr/bin/cc PKG_CONFIG=/usr/bin/pkg-config \
            "$go_cmd" "$@"
    fi
}

try_go() {
    go_cmd=$1
    printf '%s: trying Go at %s\n' "$target" "$go_cmd" >&2
    if [ "$target" = linux ]; then
        GOOS=linux CGO_ENABLED=1 run_go build -trimpath -ldflags='-s -w' -o dist/linux/ .
        return $?
    fi

    bin_dir=$(run_go env GOBIN) || return
    if [ -z "$bin_dir" ]; then
        go_path=$(run_go env GOPATH) || return
        go_path=${go_path%%:*}
        bin_dir=${go_path:+$go_path/bin}
    fi
    case "$bin_dir" in
        /*) ;;
        *) printf '%s: Go binary directory must be absolute: %s\n' "$target" "$bin_dir" >&2; return 1 ;;
    esac
    rm -f -- "$build_dir/ctlr" || return
    GOBIN="$build_dir" run_go install . || return
    if [ ! -x "$build_dir/ctlr" ]; then
        printf '%s: Go did not produce a native ctlr executable\n' "$target" >&2
        return 1
    fi
}

select_go() {
    if [ -n "$explicit_go" ]; then
        try_go "$explicit_go"
        return $?
    fi

    system_go=/usr/bin/go
    if [ -x "$system_go" ]; then
        if try_go "$system_go"; then
            return 0
        fi
        printf '%s: system Go failed; looking for Homebrew Go\n' "$target" >&2
    fi

    if command -v brew >/dev/null 2>&1 && brew_go=$(brew --prefix go) &&
        [ -n "$brew_go" ] && [ -x "$brew_go/bin/go" ]; then
        if [ ! "$brew_go/bin/go" -ef "$system_go" ]; then
            try_go "$brew_go/bin/go"
            return $?
        fi
    fi

    if [ ! -x "$system_go" ] && path_go=$(command -v go) && [ -x "$path_go" ]; then
        case "$path_go" in
            /*) ;;
            *) path_go=$PWD/$path_go ;;
        esac
        try_go "$path_go"
        return $?
    fi
    return 1
}

if [ "$target" = install ]; then
    build_dir=$(mktemp -d)
    case "$build_dir" in
        /*) ;;
        *) build_dir=$PWD/$build_dir ;;
    esac
    stage_dir=
    cleanup() {
        rm -rf -- "$build_dir"
        if [ -n "$stage_dir" ]; then
            rm -rf -- "$stage_dir"
        fi
    }
    trap cleanup EXIT
    trap 'exit 129' HUP
    trap 'exit 130' INT
    trap 'exit 143' TERM
fi

if ! select_go; then
    printf '%s: build failed with the available Go toolchains\n' "$target" >&2
    exit 1
fi

if [ "$target" = install ]; then
    mkdir -p -- "$bin_dir"
    # Stage on the destination filesystem so replacement is an atomic rename.
    stage_dir=$(mktemp -d "$bin_dir/.ctlr-install.XXXXXXXX")
    install -m 0755 -- "$build_dir/ctlr" "$stage_dir/ctlr"
    ctlr=$bin_dir/ctlr
    if [ -x "$ctlr" ]; then
        "$ctlr" stop
    elif command -v ctlr >/dev/null 2>&1; then
        ctlr stop
    fi
    mv -fT -- "$stage_dir/ctlr" "$ctlr"
    "$ctlr" start
fi
