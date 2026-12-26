#!/bin/sh
set -eu

repo=stdotwork/pluxy
release_public_key=''

version=''
bin_dir=''
data_dir=''
base_url=''
public_key=''
service=ask
assume_yes=0
work=''
previous=''

usage() {
  cat <<'EOF'
Install pluxy for your user on Linux or macOS, with no administrator rights.

usage: sh install.sh [options]

  --version <version>   install X.Y.Z or X.Y.Z-suffix without the leading v (default: the release marked latest)
  --bin-dir <folder>    where the pluxy command is linked (default: $XDG_BIN_HOME, else ~/.local/bin)
  --data-dir <folder>   where the program is kept, in the folder pluxy-core (default: $XDG_DATA_HOME, else ~/.local/share)
  --service             also run pluxy as a background service that starts at boot (on macOS, when you sign in)
  --no-service          do not ask about the background service
  --yes                 ask nothing; the background service is installed only with --service
  --base-url <url>      download from <url>/<file> instead of the GitHub release (for a mirror)
  --public-key <key>    the release public key, a .pub file or its second line (default: the key in this script)
  --help                show this text

It downloads pluxy-<version>-<linux or darwin>-<amd64 or arm64>.tar.gz and SHA256SUMS with its signature, checks the
signature and the archive's SHA-256, and puts the files in <data-dir>/pluxy-core with a pluxy link in
<bin-dir>. It changes no shell file. Run pluxy setup afterwards. pluxy uninstall removes what this script
placed. Run it again to update.
EOF
}

warn() {
  printf 'install.sh: %s\n' "$*" >&2
}

die() {
  warn "$*"
  exit 1
}

usage_error() {
  warn "$*"
  warn "run sh install.sh --help for the options"
  exit 2
}

plain() {
  case $1 in
    *\"* | *\\*) return 1 ;;
  esac
  [ "$(printf '%s' "$1" | tr -d '\001-\037\177')" = "$1" ]
}

absolute() {
  case $1 in
    /*) printf '%s\n' "$1" ;;
    *) printf '%s/%s\n' "$PWD" "$1" ;;
  esac
}

have() {
  command -v "$1" >/dev/null 2>&1
}

have_terminal() {
  [ -r /dev/tty ] && [ -w /dev/tty ] && (: </dev/tty) 2>/dev/null
}

parse_arguments() {
  while [ $# -gt 0 ]; do
    case $1 in
      --version | --bin-dir | --data-dir | --base-url | --public-key)
        [ $# -ge 2 ] || usage_error "$1 needs a value"
        case $1 in
          --version) version=$2 ;;
          --bin-dir) bin_dir=$2 ;;
          --data-dir) data_dir=$2 ;;
          --base-url) base_url=$2 ;;
          --public-key) public_key=$2 ;;
        esac
        shift 2
        ;;
      --service)
        service=yes
        shift
        ;;
      --no-service)
        service=no
        shift
        ;;
      --yes | -y)
        assume_yes=1
        shift
        ;;
      --help | -h)
        usage
        exit 0
        ;;
      *) usage_error "unknown option $1" ;;
    esac
  done
}

detect_platform() {
  case $(uname -s) in
    Linux) os=linux ;;
    Darwin) os=darwin ;;
    *) die "this script installs pluxy on Linux and macOS only; $(uname -s) is not supported" ;;
  esac
  case $(uname -m) in
    x86_64 | amd64) arch=amd64 ;;
    aarch64 | arm64) arch=arm64 ;;
    *) die "there is no pluxy build for $(uname -m): only x86_64 and aarch64 are released" ;;
  esac
}

choose_folders() {
  if [ "$(id -u)" = 0 ] && { [ -z "$bin_dir" ] || [ -z "$data_dir" ]; }; then
    die "this installs for one user, and you are root: run it as your own user, or pass --bin-dir and --data-dir to choose where it goes"
  fi
  if [ -z "${HOME:-}" ]; then
    if [ -z "$bin_dir" ] && [ -z "${XDG_BIN_HOME:-}" ]; then
      die "HOME is not set: pass --bin-dir and --data-dir"
    fi
    if [ -z "$data_dir" ] && [ -z "${XDG_DATA_HOME:-}" ]; then
      die "HOME is not set: pass --bin-dir and --data-dir"
    fi
  fi
  [ -n "$bin_dir" ] || bin_dir=${XDG_BIN_HOME:-$HOME/.local/bin}
  [ -n "$data_dir" ] || data_dir=${XDG_DATA_HOME:-$HOME/.local/share}
  bin_dir=$(absolute "$bin_dir")
  data_dir=$(absolute "$data_dir")
  plain "$bin_dir" || die "the folder $bin_dir has a quote, backslash or control character in its name: choose another with --bin-dir"
  plain "$data_dir" || die "the folder $data_dir has a quote, backslash or control character in its name: choose another with --data-dir"
}

scheme_of() {
  case $1 in
    https://*) printf 'https\n' ;;
    http://*) printf 'http\n' ;;
    file://*) printf 'file\n' ;;
    *) die "$1 is not an https://, http:// or file:// address" ;;
  esac
}

fetch() {
  url=$1
  destination=$2
  scheme=$(scheme_of "$url")
  progress=--silent
  if [ -t 2 ]; then
    progress=--progress-bar
  fi
  if [ "$scheme" = https ]; then
    curl --fail --show-error "$progress" --location --retry 2 --connect-timeout 20 \
      --proto '=https' --proto-redir '=https' --output "$destination" "$url" || die "could not download $url"
  else
    curl --fail --show-error "$progress" --retry 2 --connect-timeout 20 \
      --proto "=$scheme" --output "$destination" "$url" || die "could not download $url"
  fi
}

latest_version() {
  location=$(curl --silent --show-error --connect-timeout 20 --proto '=https' --output /dev/null \
    --write-out '%{redirect_url}' "https://github.com/$repo/releases/latest") || die "could not ask GitHub which release is the latest"
  case $location in
    */releases/tag/v*) printf '%s\n' "${location##*/v}" ;;
    *) die "no pluxy release is marked latest on GitHub yet: pass --version without the leading v" ;;
  esac
}

check_version() {
  number='(0|[1-9][0-9]*)'
  identifier="($number|[0-9]*[A-Za-z-][0-9A-Za-z-]*)"
  pattern="^${number}[.]${number}[.]$number(-$identifier([.]$identifier)*)?$"
  if ! plain "$1" || ! printf '%s\n' "$1" | LC_ALL=C grep -Eq "$pattern"; then
    die "$1 is not a version like 1.2.3 or 1.2.3-rc.1"
  fi
}

sha256_of() {
  if have sha256sum; then
    sha256sum "$1" | cut -d ' ' -f 1
  elif have shasum; then
    shasum -a 256 "$1" | cut -d ' ' -f 1
  else
    die "sha256sum is needed to check the download: install coreutils"
  fi
}

openssl_checks_ed25519() {
  have openssl && openssl pkeyutl -help 2>&1 | grep -q -- '-rawin'
}

verify_with_openssl() {
  file=$1
  sigfile=$2
  key=$3
  printf '%s' "$key" | base64 -d >"$work/key.bin" 2>/dev/null || return 1
  sed -n 2p "$sigfile" | base64 -d >"$work/sig.bin" 2>/dev/null || return 1
  [ "$(wc -c <"$work/key.bin" | tr -d ' ')" = 42 ] || return 1
  [ "$(wc -c <"$work/sig.bin" | tr -d ' ')" = 74 ] || return 1
  [ "$(head -c 2 "$work/key.bin")" = Ed ] || return 1
  [ "$(head -c 2 "$work/sig.bin")" = Ed ] || return 1
  tail -c +3 "$work/key.bin" | head -c 8 >"$work/key.id"
  tail -c +3 "$work/sig.bin" | head -c 8 >"$work/sig.id"
  cmp -s "$work/key.id" "$work/sig.id" || return 1
  tail -c 64 "$work/sig.bin" >"$work/sig.raw"
  {
    printf '\060\052\060\005\006\003\053\145\160\003\041\000'
    tail -c 32 "$work/key.bin"
  } >"$work/key.der"
  openssl pkeyutl -verify -pubin -inkey "$work/key.der" -keyform DER -rawin -in "$file" -sigfile "$work/sig.raw" >/dev/null 2>&1
}

verify_signature() {
  file=$1
  sigfile=$2
  key=$3
  if have minisign; then
    printf 'untrusted comment: pluxy release key\n%s\n' "$key" >"$work/release.pub"
    minisign -V -q -p "$work/release.pub" -x "$sigfile" -m "$file" >/dev/null 2>&1
  elif openssl_checks_ed25519; then
    verify_with_openssl "$file" "$sigfile" "$key"
  else
    if [ "$os" = darwin ]; then
      die "a signature check needs minisign, which macOS does not come with: install it (brew install minisign), then run this again"
    fi
    die "a signature check needs minisign or OpenSSL 3 or newer, and neither is here: install one of them"
  fi
}

release_key() {
  key=$release_public_key
  if [ -n "$public_key" ]; then
    if [ -f "$public_key" ]; then
      key=$(sed -n 2p "$public_key")
    else
      key=$public_key
    fi
  fi
  [ -n "$key" ] || die "this install.sh holds no release key, so it cannot check a download: use the install.sh published with a release, or pass --public-key <file>"
  printf '%s\n' "$key"
}

check_link() {
  link=$bin_dir/pluxy
  if [ -L "$link" ]; then
    [ "$(readlink "$link")" = "$install_dir/pluxy" ] || die "$link already points to $(readlink "$link"), not to the pluxy this installs: remove it, or choose another folder with --bin-dir"
  elif [ -e "$link" ]; then
    die "$link already exists and is not a link this script made: remove it, or choose another folder with --bin-dir"
  fi
  if [ -e "$install_dir" ] && [ ! -f "$install_dir/install.json" ]; then
    die "$install_dir exists and install.sh did not put it there: remove it, or choose another folder with --data-dir"
  fi
}

top_level_names() {
  for entry in "$1"/* "$1"/.[!.]*; do
    [ -e "$entry" ] || [ -L "$entry" ] || continue
    name=${entry##*/}
    case $name in
      *[!A-Za-z0-9._-]*) die "the archive holds a file whose name has a character other than letters, digits, dot, dash and underscore" ;;
    esac
    printf '%s\n' "$name"
  done
}

write_receipt() {
  folder=$1
  files=''
  for name in $(top_level_names "$folder"); do
    files="$files${files:+,}\"$name\""
  done
  printf '{"format":1,"version":"%s","platform":"%s/%s","dir":"%s","program":"%s","link":"%s","files":[%s]}\n' \
    "$version" "$os" "$arch" "$install_dir" "$install_dir/pluxy" "$bin_dir/pluxy" "$files" >"$folder/install.json"
}

restore_previous() {
  if [ -n "$previous" ] && { [ -e "$previous" ] || [ -L "$previous" ]; }; then
    if [ -e "$install_dir" ] || [ -L "$install_dir" ] || ! mv "$previous" "$install_dir"; then
      warn "the earlier install is in $previous"
    fi
    previous=''
  fi
}

check_contents() {
  [ -d "$install_dir" ] || return 0
  [ -r "$install_dir" ] || die "cannot check the files in $install_dir: nothing was installed"
  for entry in "$install_dir"/* "$install_dir"/.[!.]* "$install_dir"/..?*; do
    [ -e "$entry" ] || [ -L "$entry" ] || continue
    case ${entry##*/} in
      pluxy | install.json | THIRD_PARTY_NOTICES.md | .pluxy-pending.json) [ -f "$entry" ] && continue ;;
      bundled) [ -f "$entry/index.json" ] && continue ;;
      previous) [ -f "$entry/pluxy" ] && continue ;;
    esac
    die "updating would delete $entry. Move it outside $install_dir and run the installer again. Nothing was changed."
  done
}

put_in_place() {
  check_contents
  swap=$(mktemp -d "$data_dir/.pluxy-core.XXXXXX")
  staging=$swap/new
  mv "$unpacked" "$staging"
  write_receipt "$staging"
  if [ -e "$install_dir" ]; then
    previous=$swap/previous
    mv "$install_dir" "$previous"
  fi
  if ! mv "$staging" "$install_dir"; then
    restore_previous
    die "could not put the new files in $install_dir"
  fi
  if [ ! -L "$bin_dir/pluxy" ]; then
    ln -s "$install_dir/pluxy" "$bin_dir/pluxy"
  fi
  if [ -n "$previous" ]; then
    rm -rf "$previous"
    previous=''
  fi
  rmdir "$swap"
}

want_service() {
  case $service in
    yes) return 0 ;;
    no) return 1 ;;
  esac
  [ "$assume_yes" = 0 ] || return 1
  [ ! -f "$service_unit" ] || return 1
  have_terminal || return 1
  printf 'Run pluxy in the background, starting it %s? [y/N] ' "$service_starts" >/dev/tty
  answer=''
  read -r answer </dev/tty || return 1
  case $answer in
    y | Y | yes | YES | Yes) return 0 ;;
    *) return 1 ;;
  esac
}

main() {
  parse_arguments "$@"
  detect_platform
  choose_folders
  have curl || die "curl is needed to download pluxy: install it"
  have tar || die "tar is needed to unpack pluxy: install it"
  key=$(release_key)

  if [ -z "$version" ]; then
    version=$(latest_version)
  fi
  check_version "$version"
  if [ -z "$base_url" ]; then
    base_url=https://github.com/$repo/releases/download/v$version
  fi
  base_url=${base_url%/}
  archive=pluxy-$version-$os-$arch.tar.gz
  top=pluxy-$version-$os-$arch

  mkdir -p "$data_dir" "$bin_dir"
  data_dir=$(cd "$data_dir" && pwd -P)
  install_dir=$data_dir/pluxy-core
  plain "$install_dir" || die "the folder $install_dir has a quote, backslash or control character in its name"
  check_link

  work=$(mktemp -d "${TMPDIR:-/tmp}/pluxy-install.XXXXXX")
  trap 'restore_previous; rm -rf "$work"' EXIT
  trap 'exit 130' INT
  trap 'exit 143' TERM HUP

  printf 'Downloading pluxy %s for %s/%s\n' "$version" "$os" "$arch"
  fetch "$base_url/SHA256SUMS" "$work/SHA256SUMS"
  fetch "$base_url/SHA256SUMS.sig" "$work/SHA256SUMS.sig"
  verify_signature "$work/SHA256SUMS" "$work/SHA256SUMS.sig" "$key" || die "the signature of SHA256SUMS is not from the pluxy release key: nothing was installed"
  expected=$(awk -v name="$archive" '$2 == name || $2 == "*" name { print $1 }' "$work/SHA256SUMS")
  if [ -z "$expected" ] || [ "$(printf '%s\n' "$expected" | wc -l | tr -d ' ')" != 1 ]; then
    die "the signed SHA256SUMS does not list $archive exactly once"
  fi
  fetch "$base_url/$archive" "$work/$archive"
  [ "$(sha256_of "$work/$archive")" = "$expected" ] || die "$archive does not match the SHA-256 in the signed SHA256SUMS: nothing was installed"

  tar -tzf "$work/$archive" >"$work/listing" || die "$archive is not a readable archive"
  if grep -Eq '(^/|(^|/)\.\.(/|$))' "$work/listing" || grep -Evq "^$top(/|\$)" "$work/listing"; then
    die "$archive holds files outside the folder $top: nothing was installed"
  fi
  mkdir "$work/unpack"
  tar -xzf "$work/$archive" -C "$work/unpack"
  unpacked=$work/unpack/$top
  if [ ! -x "$unpacked/pluxy" ] || [ ! -f "$unpacked/bundled/index.json" ]; then
    die "$archive does not hold pluxy and its bundled folder"
  fi
  said=$("$unpacked/pluxy" --version 2>&1) || die "the downloaded pluxy does not run on this computer: $said"
  case $said in
    "pluxy $version" | "pluxy $version "*) ;;
    *) die "the downloaded program says '$said', not pluxy $version: nothing was installed" ;;
  esac

  replaced=0
  if [ -e "$install_dir" ]; then
    replaced=1
  fi
  put_in_place

  if [ "$replaced" = 1 ]; then
    printf 'Updated pluxy to %s in %s\n' "$version" "$install_dir"
  else
    printf 'Installed pluxy %s in %s\n' "$version" "$install_dir"
  fi
  printf 'The command is %s\n' "$bin_dir/pluxy"

  status=0
  if [ "$os" = darwin ]; then
    service_unit=${HOME:-/nonexistent}/Library/LaunchAgents/dev.pluxy.core.plist
    service_starts='when you sign in'
  else
    service_unit=${XDG_CONFIG_HOME:-${HOME:-/nonexistent}/.config}/systemd/user/pluxy.service
    service_starts='at boot'
  fi
  if want_service; then
    if "$install_dir/pluxy" service install; then
      printf 'pluxy now runs in the background.\n'
    else
      warn "the background service was not installed: see the message above, then run pluxy service install"
      status=1
    fi
  elif [ "$replaced" = 1 ] && [ -f "$service_unit" ]; then
    printf 'pluxy runs as a background service: restart it to use this version with pluxy service restart\n'
  fi

  found=$(command -v pluxy || true)
  if [ "$found" = "$bin_dir/pluxy" ]; then
    next=pluxy
  else
    quoted_bin=$(printf '%s\n' "$bin_dir" | sed "s/'/'\\\\''/g")
    next="'$quoted_bin/pluxy'"
    if [ -n "$found" ]; then
      printf '\nThe pluxy command still runs %s. Use the full path below for this install.\n' "$found"
    else
      printf '\n%s is not on your PATH.\n' "$bin_dir"
    fi
    case $bin_dir in
      *:*) printf 'A folder with a colon in its name cannot go on PATH. Use the full path below.\n' ;;
      *)
        printf 'To use this pluxy in new terminals, add this line to your shell startup file (this script changes none):\n'
        printf "  export PATH='%s':\"\$PATH\"\n" "$quoted_bin"
        ;;
    esac
  fi
  printf '\nNext: run  %s setup\n' "$next"
  exit "$status"
}

main "$@"
