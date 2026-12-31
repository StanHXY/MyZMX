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
#   2. bin/myzmx in this folder: the released build from GitHub (SHA-256 verified). With it, bin/agent-linux-*: the one file MyZMX offers
#      to put on a Linux server that has no zmx
#      ~/.local/bin/zmx and myzmx -> symlinks to it: it passes on to zmx what isn't its own
#   3. ~/.config/zmx/zmx.zsh -> symlink to shell/zmx.zsh in this project
#   4. one `source` line in ~/.zshrc
# To move to a newer zmx, change ZMX_VERSION below (or ZMX_VERSION=x.y.z ./install.sh).
set -euo pipefail

ZMX_VERSION="${ZMX_VERSION:-1.0.2}"
MYZMX_VERSION="${MYZMX_VERSION:-v1.3.0}"        # the tag this is released under
ROOT="$(cd "$(dirname "$0")" && pwd)"
BIN="$HOME/.local/bin"
REAL="$HOME/.local/share/myzmx/bin/zmx"      # the official zmx; `zmx` on the PATH is a link to MyZMX
CONF="$HOME/.config/zmx"
ZSHRC="$HOME/.zshrc"
SOURCE_LINE='[[ -r ~/.config/zmx/zmx.zsh ]] && source ~/.config/zmx/zmx.zsh'
MARK='# zmx: keep shell sessions running after the window closes (zmx a <name>)'

REPO="${MYZMX_REPO:-https://github.com/StanHXY/MyZMX}"

say() { printf '%s\n' "$*"; }
sha() { if command -v shasum >/dev/null; then shasum -a 256 "$1"; else sha256sum "$1"; fi | awk '{print $1}'; }

installed_version() {
  [ -x "$REAL" ] || { echo none; return; }
  "$REAL" version 2>/dev/null | awk '$1=="zmx"{print $2; exit}'
}

check() {
  say "zmx binary : $(installed_version) (wanted $ZMX_VERSION) at $REAL"
  if [ -x "$ROOT/bin/myzmx" ]; then say "MyZMX      : $(have_myzmx) (wanted $MYZMX_VERSION) at $ROOT/bin/myzmx"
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

have_myzmx() { "$ROOT/bin/myzmx" version 2>/dev/null | awk '{print $2}' || true; }

# The released build of this very version, never another: a folder that is newer than the
# latest release must not get the older program. What is downloaded takes the old one's place
# at the end: a MyZMX that is open keeps running, and a failure leaves things as they were.
install_myzmx() {
  local have n f
  have="$(have_myzmx)"
  if [ "$have" = "$MYZMX_VERSION" ] && [ -f "$ROOT/bin/agent-linux-amd64" ] && [ -f "$ROOT/bin/agent-linux-arm64" ]; then
    say "  = MyZMX $have already installed (this folder's version; for a newer one: myzmx update)"
  else
    new="$(mktemp -d "$ROOT/.new.XXXXXX")"      # not local: the trap runs after we return
    trap 'rm -rf "$new"' EXIT
    if fetch_myzmx "download/$MYZMX_VERSION" || { [ -z "$have" ] && fetch_myzmx latest/download; }; then
      "$new/myzmx" version >/dev/null
      mkdir -p "$ROOT/bin"
      for f in myzmx agent-linux-amd64 agent-linux-arm64; do mv -f "$new/$f" "$ROOT/bin/$f"; done
      say "  + MyZMX $(have_myzmx) -> $ROOT/bin/myzmx (checksum ok)"
    else
      say "  ! MyZMX $MYZMX_VERSION can't be downloaded. Is there a network? Right after a new version"
      say "    comes out, GitHub needs a few minutes to build it: $REPO/releases"
      if [ -z "$have" ]; then exit 1; fi
      say "    You keep $have for now. Run ./install.sh again later."
    fi
  fi
  mkdir -p "$BIN"
  for n in myzmx zmx; do
    case "$(readlink "$BIN/$n" 2>/dev/null || true)" in ''|*/bin/myzmx) ;; *) say "  ! $BIN/$n links elsewhere; left as it is"; continue ;; esac
    if [ -e "$BIN/$n" ] && [ ! -L "$BIN/$n" ]; then say "  ! $BIN/$n is there already and isn't ours; left as it is"; continue; fi
    ln -sfn "$ROOT/bin/myzmx" "$BIN/$n"
  done
}

fetch_myzmx() { # download/<version> or latest/download
  local os arch file url
  case "$(uname -m)" in arm64|aarch64) arch=arm64 ;; *) arch=amd64 ;; esac
  os="$(uname -s | tr '[:upper:]' '[:lower:]')"
  file="myzmx-$os-$arch.tar.gz"
  url="$REPO/releases/$1/$file"
  say "  downloading $url"
  curl -fsSL -m 120 -o "$new/$file" "$url" && curl -fsSL -m 30 -o "$new/sum" "$url.sha256" || return 1
  if [ "$(awk '{print $1}' "$new/sum")" != "$(sha "$new/$file")" ]; then
    say "  ! checksum mismatch; not installing"; exit 1
  fi
  tar xzf "$new/$file" -C "$new"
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
