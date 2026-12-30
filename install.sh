#!/bin/bash
# install.sh: set up zmx + zmx-ui on this Mac. Safe to re-run.
#
#   ./install.sh            install or update (zmx binary, shell layer, dashboard)
#   ./install.sh --check    show what is installed, change nothing
#   ./install.sh --uninstall  remove the shell layer and .zshrc line (keeps the zmx binary)
#
# What it does:
#   1. zmx (official release from zmx.sh, SHA-256 verified) -> ~/.local/bin/zmx
#   2. ~/.config/zmx/zmx.zsh -> symlink to shell/zmx.zsh in this project
#   3. one `source` line in ~/.zshrc
# To move to a newer zmx, change ZMX_VERSION below (or ZMX_VERSION=x.y.z ./install.sh).
set -euo pipefail

ZMX_VERSION="${ZMX_VERSION:-1.0.2}"
ROOT="$(cd "$(dirname "$0")" && pwd)"
BIN="$HOME/.local/bin"
CONF="$HOME/.config/zmx"
ZSHRC="$HOME/.zshrc"
SOURCE_LINE='[[ -r ~/.config/zmx/zmx.zsh ]] && source ~/.config/zmx/zmx.zsh'
MARK='# zmx: keep shell sessions running after the window closes (zmx a <name>)'

say() { printf '%s\n' "$*"; }

installed_version() {
  [ -x "$BIN/zmx" ] || { echo none; return; }
  "$BIN/zmx" version 2>/dev/null | awk '$1=="zmx"{print $2; exit}'
}

check() {
  say "zmx binary : $(installed_version) (wanted $ZMX_VERSION) at $BIN/zmx"
  if [ -L "$CONF/zmx.zsh" ]; then say "shell layer: linked -> $(readlink "$CONF/zmx.zsh")"
  elif [ -e "$CONF/zmx.zsh" ]; then say "shell layer: a plain file (not linked to this project)"
  else say "shell layer: missing"; fi
  if grep -qF "$SOURCE_LINE" "$ZSHRC" 2>/dev/null; then say ".zshrc     : sources it"; else say ".zshrc     : no source line"; fi
  case ":$PATH:" in *":$BIN:"*) say "PATH       : has $BIN";; *) say "PATH       : MISSING $BIN";; esac
}

install_zmx() {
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
  got="$(shasum -a 256 "$tmp/$tarball" | awk '{print $1}')"
  if [ -z "$want" ] || [ "$want" != "$got" ]; then
    say "  ! checksum mismatch (expected '$want', got '$got'); not installing"; rm -rf "$tmp"; exit 1
  fi
  mkdir -p "$tmp/x" "$BIN"
  tar xzf "$tmp/$tarball" -C "$tmp/x"
  install -m 755 "$tmp/x/zmx" "$BIN/zmx"
  rm -rf "$tmp"
  say "  + zmx $("$BIN/zmx" version | awk '$1=="zmx"{print $2; exit}') -> $BIN/zmx (checksum ok)"
}

link_shell() {
  mkdir -p "$CONF"
  chmod +x "$ROOT/bin/zmx-ui"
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

uninstall() {
  [ -L "$CONF/zmx.zsh" ] && rm "$CONF/zmx.zsh" && say "  - removed ~/.config/zmx/zmx.zsh"
  if [ -f "$ZSHRC" ]; then
    grep -vF -e "$SOURCE_LINE" -e "$MARK" "$ZSHRC" > "$ZSHRC.zmxui.tmp" && mv "$ZSHRC.zmxui.tmp" "$ZSHRC"
    say "  - removed the source line from ~/.zshrc"
  fi
  say "  (the zmx binary stays at $BIN/zmx; delete it by hand if you want)"
}

case "${1:-}" in
  --check) check ;;
  --uninstall) uninstall ;;
  ""|--install)
    say "==> zmx"; install_zmx
    say "==> zmx-ui"; link_shell
    say ""; check
    say ""; say "Open a new terminal window, then type: zmx" ;;
  *) say "usage: $0 [--check|--uninstall]"; exit 2 ;;
esac
