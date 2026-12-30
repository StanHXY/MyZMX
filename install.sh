#!/bin/bash
# install.sh: set up zmx + MyZMX on this Mac. Safe to re-run.
#
#   ./install.sh            install or update (zmx, MyZMX, the shell layer)
#   ./install.sh --skill    teach Claude Code to use sessions (links skills/zmx-sessions into
#                           ~/.claude/skills)
#   ./install.sh --check    show what is installed, change nothing
#   ./install.sh --uninstall  remove the shell layer and .zshrc line (puts zmx itself back)
#
# What it does:
#   1. zmx (official release from zmx.sh, SHA-256 verified) -> ~/.local/share/myzmx/bin/zmx
#   2. bin/myzmx in this folder: built here if Go is installed, else the released binary
#      from GitHub (SHA-256 verified). With it, bin/agent-linux-*: the one file MyZMX offers
#      to put on a Linux server that has no zmx
#      ~/.local/bin/zmx and myzmx -> symlinks to it: it passes on to zmx what isn't its own
#   3. ~/.config/zmx/zmx.zsh -> symlink to shell/zmx.zsh in this project
#   4. one `source` line in ~/.zshrc
# To move to a newer zmx, change ZMX_VERSION below (or ZMX_VERSION=x.y.z ./install.sh).
set -euo pipefail

ZMX_VERSION="${ZMX_VERSION:-1.0.2}"
ROOT="$(cd "$(dirname "$0")" && pwd)"
BIN="$HOME/.local/bin"
REAL="$HOME/.local/share/myzmx/bin/zmx"      # the official zmx; `zmx` on the PATH is a link to MyZMX
CONF="$HOME/.config/zmx"
ZSHRC="$HOME/.zshrc"
SOURCE_LINE='[[ -r ~/.config/zmx/zmx.zsh ]] && source ~/.config/zmx/zmx.zsh'
MARK='# zmx: keep shell sessions running after the window closes (zmx a <name>)'

REPO="https://github.com/StanHXY/MyZMX"

say() { printf '%s\n' "$*"; }
sha() { if command -v shasum >/dev/null; then shasum -a 256 "$1"; else sha256sum "$1"; fi | awk '{print $1}'; }

installed_version() {
  [ -x "$REAL" ] || { echo none; return; }
  "$REAL" version 2>/dev/null | awk '$1=="zmx"{print $2; exit}'
}

check() {
  say "zmx binary : $(installed_version) (wanted $ZMX_VERSION) at $REAL"
  if [ -x "$ROOT/bin/myzmx" ]; then say "MyZMX      : $("$ROOT/bin/myzmx" version | awk '{print $2}') at $ROOT/bin/myzmx"
  else say "MyZMX      : missing"; fi
  if [ -L "$CONF/zmx.zsh" ]; then say "shell layer: linked -> $(readlink "$CONF/zmx.zsh")"
  elif [ -e "$CONF/zmx.zsh" ]; then say "shell layer: a plain file (not linked to this project)"
  else say "shell layer: missing"; fi
  if grep -qF "$SOURCE_LINE" "$ZSHRC" 2>/dev/null; then say ".zshrc     : sources it"; else say ".zshrc     : no source line"; fi
  case ":$PATH:" in *":$BIN:"*) say "PATH       : has $BIN";; *) say "PATH       : MISSING $BIN";; esac
}

install_zmx() {
  mkdir -p "$(dirname "$REAL")" "$BIN"
  if [ ! -e "$REAL" ] && [ -f "$BIN/zmx" ] && [ ! -L "$BIN/zmx" ]; then # from before MyZMX stood in front
    mv "$BIN/zmx" "$REAL"
    say "  ~ moved zmx to $REAL"
  fi
  if [ "$(installed_version)" = "$ZMX_VERSION" ]; then
    say "  = zmx $ZMX_VERSION already installed"; return
  fi
  local arch os tarball url tmp want got
  case "$(uname -m)" in arm64|aarch64) arch=aarch64 ;; x86_64) arch=x86_64 ;; *) say "unsupported CPU $(uname -m)"; exit 1 ;; esac
  os=macos; [ "$(uname -s)" = Linux ] && os=linux
  tarball="zmx-$ZMX_VERSION-$os-$arch.tar.gz"
  url="https://zmx.sh/a/$tarball"
  tmp="$(mktemp -d)"
  say "  downloading $url"
  curl -fsSL -m 120 -o "$tmp/$tarball" "$url"
  want="$(curl -fsSL -m 30 "$url.sha256" | awk '{print $1}')"
  got="$(sha "$tmp/$tarball")"
  if [ -z "$want" ] || [ "$want" != "$got" ]; then
    say "  ! checksum mismatch (expected '$want', got '$got'); not installing"; rm -rf "$tmp"; exit 1
  fi
  mkdir -p "$tmp/x"
  tar xzf "$tmp/$tarball" -C "$tmp/x"
  install -m 755 "$tmp/x/zmx" "$REAL.new" && mv -f "$REAL.new" "$REAL"
  rm -rf "$tmp"
  say "  + zmx $(installed_version) -> $REAL (checksum ok)"
}

# Go 1.22 or newer, wherever it is
find_go() {
  local g v
  for g in "$(command -v go || true)" /opt/homebrew/bin/go /usr/local/go/bin/go /usr/local/bin/go "$HOME/go/bin/go"; do
    [ -n "$g" ] && [ -x "$g" ] || continue
    v="$("$g" env GOVERSION 2>/dev/null | sed -n 's/^go1\.\([0-9]*\).*/\1/p')"
    if [ -n "$v" ] && [ "$v" -ge 22 ]; then printf '%s' "$g"; return; fi
  done
}

# Whatever is built or fetched goes in beside the old one and takes its place at the end: a
# MyZMX that is open keeps running, and a failure leaves things as they were.
install_myzmx() {
  local go version arch
  new="$(mktemp -d "$ROOT/.new.XXXXXX")"      # not local: the trap runs after we return
  trap 'rm -rf "$new"' EXIT
  version="$(git -C "$ROOT" describe --tags --always --dirty 2>/dev/null || echo dev)"
  go="$(find_go)"
  if [ -n "$go" ]; then
    say "  building with $("$go" env GOVERSION)"
    ( cd "$ROOT" && export CGO_ENABLED=0
      "$go" build -trimpath -ldflags "-s -w -X main.version=$version" -o "$new/myzmx" ./cmd/myzmx
      for arch in amd64 arm64; do
        GOOS=linux GOARCH=$arch "$go" build -trimpath -ldflags "-s -w" -o "$new/agent-linux-$arch" ./cmd/agent
      done )
  else
    fetch_myzmx "$new"
  fi
  "$new/myzmx" version >/dev/null
  mkdir -p "$ROOT/bin"
  for arch in myzmx agent-linux-amd64 agent-linux-arm64; do mv -f "$new/$arch" "$ROOT/bin/$arch"; done
  mkdir -p "$BIN"
  local n
  for n in myzmx zmx; do
    case "$(readlink "$BIN/$n" 2>/dev/null || true)" in ''|*/bin/myzmx) ;; *) say "  ! $BIN/$n links elsewhere; left as it is"; continue ;; esac
    if [ -e "$BIN/$n" ] && [ ! -L "$BIN/$n" ]; then say "  ! $BIN/$n is there already and isn't ours; left as it is"; continue; fi
    ln -sfn "$ROOT/bin/myzmx" "$BIN/$n"
  done
  say "  + MyZMX $("$ROOT/bin/myzmx" version | awk '{print $2}') -> $ROOT/bin/myzmx"
}

fetch_myzmx() {
  local os arch file url
  case "$(uname -m)" in arm64|aarch64) arch=arm64 ;; *) arch=amd64 ;; esac
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  file="myzmx-$os-$arch.tar.gz"
  url="$REPO/releases/latest/download/$file"
  say "  downloading $url"
  if ! curl -fsSL -m 120 -o "$1/$file" "$url" || ! curl -fsSL -m 30 -o "$1/sum" "$url.sha256"; then
    if "$ROOT/bin/myzmx" version >/dev/null 2>&1; then
      say "  = no newer build to download; keeping the one in bin/"
      cp "$ROOT/bin/myzmx" "$ROOT"/bin/agent-linux-* "$1/"; return
    fi
    say "  ! no released build could be downloaded. With Go it can be built here instead:"
    say "      brew install go        (or https://go.dev/dl)"
    say "    then run ./install.sh again"; exit 1
  fi
  if [ "$(awk '{print $1}' "$1/sum")" != "$(sha "$1/$file")" ]; then
    say "  ! checksum mismatch; not installing"; exit 1
  fi
  tar xzf "$1/$file" -C "$1"
}

link_shell() {
  mkdir -p "$CONF"
  if [ -L "$CONF/zmx.zsh" ] && [ "$(readlink "$CONF/zmx.zsh")" = "$ROOT/shell/zmx.zsh" ]; then
    say "  = shell layer already linked"
  else
    if [ -e "$CONF/zmx.zsh" ] && [ ! -L "$CONF/zmx.zsh" ]; then
      mv "$CONF/zmx.zsh" "$CONF/zmx.zsh.bak.$(date +%Y%m%d%H%M%S)"
      say "  ~ backed up the old ~/.config/zmx/zmx.zsh"
    fi
    ln -sfn "$ROOT/shell/zmx.zsh" "$CONF/zmx.zsh"
    say "  + ~/.config/zmx/zmx.zsh -> $ROOT/shell/zmx.zsh"
  fi
  if grep -qF "$SOURCE_LINE" "$ZSHRC" 2>/dev/null; then
    say "  = ~/.zshrc already sources it"
  else
    printf '\n%s\n%s\n' "$MARK" "$SOURCE_LINE" >> "$ZSHRC"
    say "  + added the source line to ~/.zshrc"
  fi
}

link_skill() {
  local to="$HOME/.claude/skills/zmx-sessions"
  mkdir -p "$HOME/.claude/skills"
  if [ -e "$to" ] && [ ! -L "$to" ]; then say "  ! $to is there already and isn't ours; left as it is"; exit 1; fi
  ln -sfn "$ROOT/skills/zmx-sessions" "$to"
  say "  + $to -> $ROOT/skills/zmx-sessions"
}

uninstall() {
  if [ "$(readlink "$BIN/myzmx" 2>/dev/null)" = "$ROOT/bin/myzmx" ]; then rm "$BIN/myzmx"; say "  - removed $BIN/myzmx"; fi
  if [ "$(readlink "$BIN/zmx" 2>/dev/null)" = "$ROOT/bin/myzmx" ]; then
    rm "$BIN/zmx"; if [ -x "$REAL" ]; then mv "$REAL" "$BIN/zmx"; fi; say "  - put zmx itself back at $BIN/zmx"; fi
  if [ "$(readlink "$HOME/.claude/skills/zmx-sessions" 2>/dev/null)" = "$ROOT/skills/zmx-sessions" ]; then
    rm "$HOME/.claude/skills/zmx-sessions"; say "  - removed the Claude Code skill"; fi
  if [ -L "$CONF/zmx.zsh" ]; then rm "$CONF/zmx.zsh"; say "  - removed ~/.config/zmx/zmx.zsh"; fi
  if [ -f "$ZSHRC" ]; then
    grep -vF -e "$SOURCE_LINE" -e "$MARK" "$ZSHRC" > "$ZSHRC.zmxui.tmp" && mv "$ZSHRC.zmxui.tmp" "$ZSHRC"
    say "  - removed the source line from ~/.zshrc"
  fi
  say "  (the zmx binary stays at $BIN/zmx; delete it by hand if you want)"
}

case "${1:-}" in
  --check) check ;;
  --skill) link_skill ;;
  --uninstall) uninstall ;;
  ""|--install)
    say "==> zmx"; install_zmx
    say "==> MyZMX"; install_myzmx; link_shell
    say ""; check
    say ""; say "Open a new terminal window, then type: zmx" ;;
  *) say "usage: $0 [--skill|--check|--uninstall]"; exit 2 ;;
esac
