# zmx-ui: the zsh layer around zmx (https://zmx.sh).
#
#   zmx                  full-screen session dashboard       (bin/zmx-ui)
#   zmx ls [-a]          session list; -a adds the other Macs (bin/zmx-ui ls)
#   zmx a [--host h] <name>   attach, drawn by zmx-ui with the session bar on top
#   zmx ka [--host h]    kill every session, after asking (also: zmx k --all)
#   zmx note <name|.> [text]  show or set a session's note ("." is this session)
#   zmx up [file] / zmx down [file]   start / stop the sessions a .zmx file lists
#   zmx panes            arrange this Ghostty tab's splits with the mouse
#
# Inside a session it also
#   - keeps the window title at "<name> — <dir or command>" and sends OSC 7 (directory);
#   - records what runs as zmx labels (zmxui_st, _t, _c, _x, _d), which the dashboard,
#     the session bar and `zmx ls` show as the session's status;
#   - notifies when a command that ran ZMXUI_NOTIFY_AFTER seconds (30) or more ends:
#     through the terminal if someone is attached, else as a macOS notification.
#     ZMXUI_NOTIFY=0 turns it off.
#
# Outside one, in Ghostty, it opens the dashboard by itself: ZMXUI_AUTOSTART=always (every
# new window, tab and split; the default), first (only the first window after Ghostty
# starts) or off. Set it in ~/.zshrc before this file is sourced. Tabs and splits that
# zmx-ui opens itself set ZMXUI_NO_AUTOSTART and go straight to their session.
#
# All drawing lives in bin/zmx-ui; this file only routes commands and records status.
# Only zmx's public CLI and $ZMX_SESSION are used, so zmx updates don't break this.
# Installed by install.sh as a symlink: ~/.config/zmx/zmx.zsh -> this file.

if (( ! $+commands[zmx] )) && [[ -x ~/.local/bin/zmx ]]; then path=(~/.local/bin $path); fi
(( $+commands[zmx] )) || return

# Project root, found through the symlink (this file is <root>/shell/zmx.zsh)
typeset -g _ZMXUI=${${(%):-%x}:A:h:h}/bin/zmx-ui

eval "$(command zmx completions zsh)"

zmx() {
  if [[ ! -x $_ZMXUI ]]; then command zmx "$@"; return; fi
  case $1 in
    ''|ui)      if [[ -t 0 && -t 1 ]]; then "$_ZMXUI"; else "$_ZMXUI" ls; fi ;;
    ls|l|list)  if (( $# == 1 )) || [[ $2 == (-a|--all) ]]; then shift; "$_ZMXUI" ls "$@"
                else command zmx "$@"; fi ;;
    a|attach)   shift; "$_ZMXUI" attach "$@" ;;
    ka|kill-all) shift; "$_ZMXUI" kill-all "$@" ;;
    k|kill)     if [[ $2 == (-a|--all) ]]; then shift 2; "$_ZMXUI" kill-all "$@"; else command zmx "$@"; fi ;;
    note|up|down|panes) "$_ZMXUI" "$@" ;;
    *)          command zmx "$@" ;;
  esac
}

# ---------- really inside a session? ----------
# $ZMX_SESSION is inherited by everything started from a session, so an app launched
# there (VS Code opened with `code .`, say) passes it on to its own terminals, which are
# not in the session at all. Treating them as inside would write their commands into the
# session's status and stop `zmx a` from working. A shell really in a session has zmx
# above it: a process called zmx, or the pid `zmx ls` gives for the session. When `ps`
# can't say, trust the variable.
_zmxui_under_zmx() {
  local p=${1:-$PPID} line i sp
  local -a w chain=($$)
  for i in 1 2 3 4 5 6 7 8; do
    line=$(command ps -o ppid=,comm= -p $p 2>/dev/null) || return 0
    w=(${(z)line})
    (( $#w )) || return 0
    [[ ${${w[2,-1]}:t} == zmx* ]] && return 0
    chain+=($p)
    p=$w[1]
    (( p > 1 )) || break
  done
  sp=$(command zmx ls 2>/dev/null | tr '\t' '\n' | sed -n "/name=${ZMX_SESSION}\$/,/^ *name=/s/^ *pid=//p")
  for p in ${(f)sp}; do (( ${chain[(Ie)$p]} )) && return 0; done
  return 1
}
if [[ -n $ZMX_SESSION ]] && ! _zmxui_under_zmx; then
  unset ZMX_SESSION
fi
unfunction _zmxui_under_zmx

# ---------- inside a session ----------
if [[ -n $ZMX_SESSION ]]; then
  DISABLE_AUTO_TITLE=true          # oh-my-zsh would overwrite the title otherwise
  zmodload zsh/datetime            # $EPOCHSECONDS
  typeset -g _zmxui_t0=0 _zmxui_cmd= _zmxui_code=0

  _zmxui_title() { print -Pn "\e]2;${ZMX_SESSION//\%/%%} — $1\a" }
  # zmx label values may only use [A-Za-z0-9._-]: free text goes in as URL-safe base64
  _zmxui_b64() { print -rn -- "${1[1,200]}" | base64 | tr '+/' '-_' | tr -d '=\n' }
  _zmxui_span() {
    local s=$1
    if (( s < 60 )); then print -rn -- "${s}s"
    elif (( s < 3600 )); then print -rn -- "$(( s / 60 ))m $(( s % 60 ))s"
    else print -rn -- "$(( s / 3600 ))h $(( s % 3600 / 60 ))m"; fi
  }

  _zmxui_notify() {
    local code=$1 dur=$2 mark="✓"
    (( code )) && mark="✗ exit $code"
    local title="zmx · $ZMX_SESSION"
    local body="$mark   ${${_zmxui_cmd[1,80]}//;/,}   ·   $(_zmxui_span $dur)"
    local clients=$(command zmx ls 2>/dev/null | tr '\t' '\n' |
      sed -n "/^ *name=${ZMX_SESSION}\$/,/clients=/s/^ *clients=//p" | head -1)
    if (( ${clients:-0} > 0 )); then
      print -n "\e]777;notify;$title;$body\a"     # the attached terminal shows it
    elif [[ -z $SSH_CONNECTION && $OSTYPE == darwin* ]]; then
      osascript -e 'on run a' -e 'display notification (item 2 of a) with title (item 1 of a)' \
        -e 'end run' "$title" "$body" >/dev/null 2>&1 &!
    fi
  }

  _zmxui_preexec() {
    _zmxui_title "${${1%% *}//\%/%%}"
    _zmxui_t0=$EPOCHSECONDS _zmxui_cmd=$1
    command zmx set . zmxui_st=run zmxui_t=$EPOCHSECONDS "zmxui_c=$(_zmxui_b64 "$1")" >/dev/null 2>&1
  }
  _zmxui_status() { _zmxui_code=$? }          # first in precmd_functions, so $? is the command's
  _zmxui_precmd() {
    _zmxui_title '%~'
    print -n "\e]7;file://${HOST}${PWD// /%20}\a"   # OSC 7: the session bar's directory
    (( _zmxui_t0 )) || return
    local dur=$(( EPOCHSECONDS - _zmxui_t0 ))
    _zmxui_t0=0
    command zmx set . zmxui_st=done zmxui_x=$_zmxui_code zmxui_t=$EPOCHSECONDS zmxui_d=$dur >/dev/null 2>&1
    if [[ ${ZMXUI_NOTIFY:-1} != 0 ]] && (( dur >= ${ZMXUI_NOTIFY_AFTER:-30} )); then
      _zmxui_notify $_zmxui_code $dur
    fi
  }
  autoload -Uz add-zsh-hook
  precmd_functions=(_zmxui_status $precmd_functions)
  add-zsh-hook precmd  _zmxui_precmd
  add-zsh-hook preexec _zmxui_preexec

# ---------- outside one: open Ghostty into the dashboard ----------
elif [[ -o interactive && -t 0 && -t 1 && $TERM_PROGRAM == ghostty && -z $ZMXUI_NO_AUTOSTART ]]; then
  typeset -g _zmxui_auto=0
  case ${ZMXUI_AUTOSTART:-always} in
    always) _zmxui_auto=1 ;;
    first)
      # Once per Ghostty process: find it above this shell (Ghostty > login > zsh)
      () {
        local p=$PPID line i
        for i in 1 2 3 4 5; do
          line=$(ps -o ppid=,comm= -p $p 2>/dev/null) || return
          [[ $line == *[Gg]hostty ]] && break
          p=${${(z)line}[1]}
          (( p > 1 )) || return
        done
        [[ $line == *[Gg]hostty ]] || return
        local mark=${TMPDIR:-/tmp}/zmxui-autostart.$p
        [[ -e $mark ]] && return
        : >| $mark && _zmxui_auto=1
      } ;;
  esac
  if (( _zmxui_auto )); then
    # On the first prompt, so the rest of ~/.zshrc has loaded; quitting it leaves the shell
    autoload -Uz add-zsh-hook
    _zmxui_autostart() { add-zsh-hook -d precmd _zmxui_autostart; zmx }
    add-zsh-hook precmd _zmxui_autostart
  fi
fi
