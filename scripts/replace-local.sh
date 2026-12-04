#!/usr/bin/env bash
set -euo pipefail

SRC="${1:-./boomide}"

if [ ! -f "$SRC" ]; then
    echo "Error: Source binary '$SRC' not found. Run 'go build' first." >&2
    exit 1
fi

SRC_REAL=$(readlink -f "$SRC" 2>/dev/null || realpath "$SRC" 2>/dev/null || echo "$SRC")
SEEN=""
REPLACED=0

TARGETS=()

if [ -n "${INSTALL_PATH:-}" ]; then
    TARGETS+=("$INSTALL_PATH")
fi

# BoomIDE installs as `boomide`; `px0` stays as an alias for the same binary,
# so anything that still calls px0 keeps working.
# Scan PATH for existing boomide or px0 binaries. Where either exists, the
# directory gets both names.
ALIAS_DIRS=()
add_dir() {
    TARGETS+=("$1/boomide")
    if [ -f "$1/px0" ] || [ -L "$1/px0" ]; then
        TARGETS+=("$1/px0")
    fi
    ALIAS_DIRS+=("$1")
}

SAVED_IFS="$IFS"
IFS=:
for dir in $PATH; do
    [ -z "$dir" ] && continue
    if [ -f "$dir/boomide" ] || [ -L "$dir/boomide" ] || [ -f "$dir/px0" ] || [ -L "$dir/px0" ]; then
        add_dir "$dir"
    fi
done
IFS="$SAVED_IFS"

# Also check ~/.local/bin as a fallback if it holds either name
if [ -f "$HOME/.local/bin/boomide" ] || [ -L "$HOME/.local/bin/boomide" ] || [ -f "$HOME/.local/bin/px0" ] || [ -L "$HOME/.local/bin/px0" ]; then
    add_dir "$HOME/.local/bin"
fi

# make install: INSTALL_PATH is the boomide binary; its directory gets the px0 alias.
if [ -n "${INSTALL_PATH:-}" ]; then
    ALIAS_DIRS+=("$(dirname "$INSTALL_PATH")")
fi

for candidate in "${TARGETS[@]}"; do
    destdir=$(dirname "$candidate")
    mkdir -p "$destdir" 2>/dev/null || true

    # Resolve canonical destination if it exists
    real=$(readlink -f "$candidate" 2>/dev/null || realpath "$candidate" 2>/dev/null || echo "$candidate")
    [ -z "$real" ] && continue

    # Do not replace the source binary itself in the repository
    if [ "$real" = "$SRC_REAL" ]; then
        continue
    fi

    # Deduplicate in case multiple PATH entries resolve to the same binary
    case " $SEEN " in
        *" $real "*) continue ;;
        *) SEEN="$SEEN $real" ;;
    esac

    destdir=$(dirname "$real")
    tmp="$destdir/.boomide-update.$$"

    # Atomic replacement via temporary file in the same directory (safe for running processes)
    if cp -f "$SRC" "$tmp" 2>/dev/null && chmod 755 "$tmp" 2>/dev/null && mv -f "$tmp" "$real" 2>/dev/null; then
        echo "✓ Replaced existing binary at $real"
        REPLACED=$((REPLACED + 1))
    elif cp -f "$SRC" "$real" 2>/dev/null && chmod 755 "$real" 2>/dev/null; then
        echo "✓ Replaced existing binary at $real"
        REPLACED=$((REPLACED + 1))
    else
        echo "! Notice: Cannot write to $real (permission denied - run with sudo if needed)" >&2
    fi
    rm -f "$tmp" 2>/dev/null
done

# Give each install directory a px0 alias that runs the same binary.
for dir in ${ALIAS_DIRS[@]+"${ALIAS_DIRS[@]}"}; do
    if [ -f "$dir/boomide" ] && [ ! -e "$dir/px0" ] && [ ! -L "$dir/px0" ]; then
        ln -s boomide "$dir/px0" 2>/dev/null && echo "✓ Linked $dir/px0 -> boomide"
    fi
done

if [ "$REPLACED" -eq 0 ] && [ -z "${INSTALL_PATH:-}" ]; then
    echo "ℹ No existing boomide or px0 binary found in PATH or ~/.local/bin to replace."
fi
