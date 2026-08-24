#!/usr/bin/env bash
# setup.sh — build & install the ytils CLI binary (Linux / macOS)
#
# The binary is ALWAYS installed to one fixed, session-independent location:
#     $YTILS_HOME/ytils   (default: ~/.ytils/bin/ytils)
#
# This is the key to reliability: every future agent session — in Claude Code,
# Codex, Cursor, etc. — looks in the same fixed path, regardless of the current
# working directory or where this repo happens to live.
#
# The script is safe to run from anywhere: it walks up from its own location to
# find the Go module root (the directory containing go.mod) only when a build is
# actually needed.
#
# The LAST line printed to stdout is the absolute path to the binary, so an agent
# can capture and remember it.
set -e

REQUIRED_MAJOR=1
REQUIRED_MINOR=26
BINARY=ytils

# ── Fixed install location (override with YTILS_HOME) ─────────────────────────
INSTALL_DIR="${YTILS_HOME:-$HOME/.ytils/bin}"
INSTALL_PATH="$INSTALL_DIR/$BINARY"

SCRIPT_DIR="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"

mkdir -p "$INSTALL_DIR"

# ── 1) Already installed? Use it, print path, done. ──────────────────────────
if [ -x "$INSTALL_PATH" ]; then
  echo "Binary already installed — skipping build."
  echo "To rebuild: delete '$INSTALL_PATH' and re-run this script."
  echo ""
  echo "Quick start:"
  echo "  $INSTALL_PATH transcript -lang en dQw4w9WgXcQ"
  echo "  $INSTALL_PATH comments -limit 20 dQw4w9WgXcQ"
  echo ""
  echo "$INSTALL_PATH"
  exit 0
fi

# ── 2) Need to build: locate the Go module root (walk up to find go.mod) ─────
MODULE_DIR="$SCRIPT_DIR"
while [ "$MODULE_DIR" != "/" ] && [ ! -f "$MODULE_DIR/go.mod" ]; do
  MODULE_DIR="$(dirname "$MODULE_DIR")"
done

if [ ! -f "$MODULE_DIR/go.mod" ]; then
  echo "Error: could not find go.mod above '$SCRIPT_DIR'."
  echo ""
  echo "The binary is not installed yet and the Go source is required to build it."
  echo "Run this script from inside a checkout of the ytils repository:"
  echo "  cd /path/to/ytils"
  echo "  bash skill/setup.sh"
  exit 1
fi

# ── 3) Check Go ───────────────────────────────────────────────────────────────
if ! command -v go &>/dev/null; then
  echo "Error: Go is not installed or not in PATH."
  echo ""
  echo "Install Go 1.${REQUIRED_MINOR} or later:"
  echo "  macOS:   brew install go"
  echo "  Linux:   sudo apt install golang-go   (Debian/Ubuntu)"
  echo "  Any:     https://go.dev/dl/"
  echo ""
  echo "After installation, open a new terminal and re-run this script."
  exit 1
fi

# Portable version parse: "go version go1.27.0 ..." -> "1.27"
GO_VERSION=$(go version | awk '{print $3}' | sed 's/^go//' | cut -d. -f1,2)
MAJOR=$(echo "$GO_VERSION" | cut -d. -f1)
MINOR=$(echo "$GO_VERSION" | cut -d. -f2)

if [ "$MAJOR" -lt "$REQUIRED_MAJOR" ] || { [ "$MAJOR" -eq "$REQUIRED_MAJOR" ] && [ "$MINOR" -lt "$REQUIRED_MINOR" ]; }; then
  echo "Error: Go ${REQUIRED_MAJOR}.${REQUIRED_MINOR}+ is required (found go${GO_VERSION})."
  echo ""
  echo "Upgrade Go:"
  echo "  macOS:   brew upgrade go"
  echo "  Any:     https://go.dev/dl/"
  echo ""
  echo "After upgrading, open a new terminal and re-run this script."
  exit 1
fi

echo "Go $(go version | awk '{print $3}') — OK"

# ── 4) Build straight into the fixed install location ────────────────────────
echo "Building ${BINARY} -> ${INSTALL_PATH} ..."
( cd "$MODULE_DIR" && go build -trimpath -ldflags="-s -w" -o "$INSTALL_PATH" ./cmd )
echo "Installed: $INSTALL_PATH"
echo ""

echo "Quick start:"
echo "  $INSTALL_PATH transcript -lang en dQw4w9WgXcQ"
echo "  $INSTALL_PATH comments -limit 20 dQw4w9WgXcQ"
echo ""
echo "See skill/SKILL.md for the full command reference and examples."
echo ""

# LAST line = absolute binary path (agents capture this)
echo "$INSTALL_PATH"
