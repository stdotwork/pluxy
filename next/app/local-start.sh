#!/bin/sh
set -eu

refuse() {
  printf 'start: %s\n' "$*" >&2
  exit 1
}

# A refusal of the home folder --real-home was given, with the way around it.
refuse_home() {
  refuse "not starting: $*, or run start without --real-home to use the build's own home folder."
}

here=$(cd "$(dirname "$0")" && pwd -P)
program="$here/bin/pluxy-app-local"
tools="$here/lib/pluxy Local/app-tools"
index="$tools/index.json"
identifier=dev.pluxy.desktop.local

[ -x "$program" ] || refuse "$program is missing: build again with make app-local"
[ -f "$index" ] || refuse "$tools is incomplete: build again with make app-local"

plain() {
  case $1 in *'"'* | *'\'*) return 1 ;; esac
  [ "$(printf '%s' "$1" | tr -d '\001-\037\177')" = "$1" ]
}

# A path as one word in single quotes, for the commands start prints for a person to run: the shell
# reads nothing in it, not `$`, a backquote or a space. Only for paths plain() let through (no
# newline, which $() would drop).
quoted() {
  printf "'%s'" "$(printf '%s' "$1" | sed "s/'/'\\\\''/g")"
}

build_path() {
  refuse "not starting: the build's path ($here) holds a quote, backslash or control character: build it into another folder with make app-local LOCAL=<folder>"
}
for p in "$here" "$program" "$index"; do
  plain "$p" || build_path
done

real=
if [ "${1-}" = --real-home ]; then
  real=1
  shift
fi

if [ -n "$real" ]; then
  home=${HOME-}
  case $home in /*) ;; *) refuse_home "your home folder ($home) is not an absolute path" ;; esac
  [ "$home" = / ] || home=${home%/}
  plain "$home" || refuse_home "the path of your home folder ($home) holds a quote, backslash or control character"
  # The app's settings and data folders are in XDG_CONFIG_HOME and XDG_DATA_HOME when they are
  # absolute paths (the app ignores a relative one, as the XDG base directory rules say).
  case ${XDG_CONFIG_HOME-} in /*) plain "$XDG_CONFIG_HOME" || refuse_home "the path in XDG_CONFIG_HOME ($XDG_CONFIG_HOME) holds a quote, backslash or control character" ;; esac
  case ${XDG_DATA_HOME-} in /*) plain "$XDG_DATA_HOME" || refuse_home "the path in XDG_DATA_HOME ($XDG_DATA_HOME) holds a quote, backslash or control character" ;; esac
  [ -d "$home" ] && [ ! -L "$home" ] || refuse_home "your home folder $home is a link or not a folder"
  [ "$(stat -c %u "$home")" = "$(id -u)" ] || refuse_home "your home folder $home belongs to another user"
else
  home="$here/home"
  [ ! -L "$home" ] || refuse "not starting: $home is a link: move it away, and start makes a new home folder there"
  mkdir -p "$home"
  chmod 700 "$home"
  # Everything the app and the tools it starts keep goes under that home, not yours.
  XDG_CONFIG_HOME="$home/.config"
  XDG_DATA_HOME="$home/.local/share"
  XDG_CACHE_HOME="$home/.cache"
  XDG_STATE_HOME="$home/.local/state"
  export XDG_CONFIG_HOME XDG_DATA_HOME XDG_CACHE_HOME XDG_STATE_HOME
fi
home=$(cd "$home" && pwd -P)
plain "$home" || refuse_home "the path of your home folder ($home) holds a quote, backslash or control character"
case ${XDG_CONFIG_HOME-} in /*) config=$XDG_CONFIG_HOME ;; *) config=$home/.config ;; esac
case ${XDG_DATA_HOME-} in /*) data=$XDG_DATA_HOME ;; *) data=$home/.local/share ;; esac
config=$config/$identifier
data=$data/$identifier

if [ -n "$real" ]; then
  cat >&2 <<EOF
start: starting pluxy (local build) on your own home folder, $home.
It writes:
  $config/
      the app's settings
  $data/
      the app's data: its pluxy, providers, installed add-ons, and the backups the tool pages keep
and, only when you confirm Connect, Disconnect or Restore backup on a tool's page, that tool's own
settings, such as ~/.claude/settings.json or ~/.codex/config.toml. Connect points that tool at
this build's pluxy, away from any other pluxy it used.
To remove it: press Disconnect on each tool page you connected (its backups are in the app's data),
quit the app, then:
  rm -rf $(quoted "$config") $(quoted "$data")
EOF
fi

HOME=$home
export HOME
exec "$program" "$@"
