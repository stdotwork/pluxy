#!/usr/bin/env bash
set -euo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
root=$(mktemp -d)
trap 'rm -rf "$root"' EXIT
shell=("$@")
if [ "$#" = 0 ]; then shell=(sh); fi

sed -n '
  /^previous=/p
  /^warn() {$/,/^}$/p
  /^die() {$/,/^}$/p
  /^check_contents() {$/,/^}$/p
  /^check_link() {$/,/^}$/p
  /^top_level_names() {$/,/^}$/p
  /^write_receipt() {$/,/^}$/p
  /^restore_previous() {$/,/^}$/p
  /^put_in_place() {$/,/^}$/p
  /^  trap /p
' "$repo/install.sh" >"$root/placement"

cat >"$root/run" <<'SH'
set -eu
base=$1 mode=$2 version=$3 bin_dir=$4
os=linux arch=amd64
data_dir=$base/data
install_dir=$data_dir/pluxy-core
work=$base/work
unpacked=$work/unpacked
mkdir -p "$data_dir" "$bin_dir" "$unpacked/bundled"
printf '%s\n' "$version" >"$unpacked/pluxy"
chmod +x "$unpacked/pluxy"
printf '%s\n' "$version" >"$unpacked/bundled/index.json"

. "$5"
check_link

mv() {
  case $1 in
    "$unpacked") step=stage ;;
    "$install_dir") step=backup ;;
    "$staging") step=promote ;;
    *) step=restore ;;
  esac
  if [ "$mode" = "before-$step" ]; then kill -TERM "$$"; fi
  if [ "$mode" = "fail-$step" ] || [ "$mode:$step" = fail-restore:promote ]; then
    set -- "$1" "$base/missing/target"
  fi
  command mv "$@" || return 1
  if [ "$mode" = "after-$step" ]; then kill -TERM "$$"; fi
}

ln() {
  if [ -L "$bin_dir/pluxy" ]; then die "replacing a working link"; fi
  if [ "$mode" = before-link ]; then kill -TERM "$$"; fi
  if [ "$mode" = fail-link ]; then set -- "$1" "$2" "$base/missing/link"; fi
  command ln "$@" || return 1
  if [ "$mode" = after-link ]; then kill -TERM "$$"; fi
}

put_in_place
SH

check() {
  local mode=$1 expected=$2 version=$3 base="$root/$1 install" rc=0
  local active=$base/data/pluxy-core bin=$base/bin other=$base/data/.pluxy-core.unused/previous
  local run=("${shell[@]}" "$root/run" "$base")
  "${run[@]}" normal 1.0.0 "$bin" "$root/placement"
  cp "$active/install.json" "$base/receipt"
  mkdir -p "$other"
  echo keep >"$other/file"
  mkdir "$active/previous"
  cp "$active/pluxy" "$active/previous/pluxy"
  touch "$active/.pluxy-pending.json" "$active/THIRD_PARTY_NOTICES.md"
  case $mode in *-link) bin=$base/other-bin ;; esac
  "${run[@]}" "$mode" 2.0.0 "$bin" "$root/placement" 2>"$base/log" || rc=$?
  if [ "$rc" != "$expected" ]; then
    cat "$base/log" >&2
    echo "$mode returned $rc, expected $expected" >&2
    exit 1
  fi
  [ ! -e "$base/work" ]
  if [ "$mode" = fail-restore ]; then
    local saved=("$base"/data/.pluxy-core.*/previous/install.json)
    [ ! -e "$active" ]
    grep -Fq "the earlier install is in ${saved[0]%/*}" "$base/log"
    mv "${saved[0]%/*}" "$active"
  fi
  [ "$(readlink "$base/bin/pluxy")" = "$active/pluxy" ]
  [ -x "$base/bin/pluxy" ]
  [ "$(cat "$base/bin/pluxy")" = "$version" ]
  [ "$(cat "$active/bundled/index.json")" = "$version" ]
  jq -e --arg v "$version" --arg d "$active" '.version == $v and .dir == $d' "$active/install.json" >/dev/null
  case $mode in
    normal) [ "$(find "$base/data" -name '.pluxy-core.*' | wc -l)" -eq 1 ] ;;
    before-link|fail-link) [ ! -L "$bin/pluxy" ] ;;
    after-link) [ "$(cat "$bin/pluxy")" = "$version" ] ;;
  esac
  if [ "$version" = 1.0.0 ]; then
    cmp "$base/receipt" "$active/install.json"
  elif [ "$mode" != normal ]; then
    cmp "$base/receipt" "$base"/data/.pluxy-core.*/previous/install.json
  fi
  "${run[@]}" normal 3.0.0 "$bin" "$root/placement"
  [ "$(cat "$bin/pluxy")" = 3.0.0 ]
  jq -e --arg l "$bin/pluxy" '.version == "3.0.0" and .link == $l' "$active/install.json" >/dev/null
  [ "$(cat "$other/file")" = keep ]
  echo "$mode returned $rc, active $version, retry 3.0.0"
}

check normal 0 2.0.0
for step in stage backup promote; do
  check "fail-$step" 1 1.0.0
  check "before-$step" 143 1.0.0
  if [ "$step" = promote ]; then
    check after-promote 143 2.0.0
  else
    check "after-$step" 143 1.0.0
  fi
done
check fail-link 1 2.0.0
check before-link 143 2.0.0
check after-link 143 2.0.0
check fail-restore 1 1.0.0

check_extra() {
  local name=$1 base="$root/extra $1"
  local active=$base/data/pluxy-core bin=$base/bin
  local run=("${shell[@]}" "$root/run" "$base" normal)
  "${run[@]}" 1.0.0 "$bin" "$root/placement"
  if [ "$name" = "saved-link" ]; then
    ln -s missing "$active/$name"
  else
    mkdir "$active/$name"
    echo keep >"$active/$name/file"
  fi
  if "${run[@]}" 2.0.0 "$bin" "$root/placement" 2>"$base/log"; then
    echo "installer replaced a folder containing $name" >&2
    exit 1
  fi
  grep -Fq "$active/$name" "$base/log"
  [ "$(cat "$bin/pluxy")" = 1.0.0 ]
  if [ "$name" = "saved-link" ]; then
    [ "$(readlink "$active/$name")" = missing ]
  else
    [ "$(cat "$active/$name/file")" = keep ]
  fi
  mv "$active/$name" "$base/saved"
  "${run[@]}" 2.0.0 "$bin" "$root/placement"
  [ "$(cat "$bin/pluxy")" = 2.0.0 ]
}

check_extra 'my files'
check_extra .settings
check_extra ..backup
check_extra saved-link
check_extra previous
