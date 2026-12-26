#!/usr/bin/env bash
set -euo pipefail

archives=${1:?usage: install-check.sh <folder holding pluxy-<version>-<linux or darwin>-<amd64 or arm64>.tar.gz> | --recipes}
repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)

case $(uname -s) in
  Linux) os=linux ;;
  Darwin) os=darwin ;;
  *) echo "no pluxy build for $(uname -s)" >&2; exit 1 ;;
esac
case $(uname -m) in
  x86_64) arch=amd64 ;;
  aarch64 | arm64) arch=arm64 ;;
  *) echo "no pluxy build for $(uname -m)" >&2; exit 1 ;;
esac

work=$(mktemp -d)
server=''
core=''
cleanup() {
  [ -z "$core" ] || kill "$core" 2>/dev/null || true
  [ -z "$server" ] || kill "$server" 2>/dev/null || true
  rm -rf "$work"
}
trap cleanup EXIT

fail() {
  echo "install-check: $*" >&2
  exit 1
}

"$repo/.github/scripts/install-placement-check.sh"

(cd "$repo" && go build -o "$work/pluxy-pack" ./cmd/pluxy-pack)
"$work/pluxy-pack" -keygen "$work/release" >/dev/null

sign_site() {
  local site=$1
  (cd "$site" && shasum -a 256 -- pluxy-*.tar.gz > SHA256SUMS)
  "$work/pluxy-pack" -sign-file "$site/SHA256SUMS" -sign-key "$work/release.key" >/dev/null
}

recipe_release() {
  local site=$work/releases/download/v$1 top=pluxy-$1-$os-$arch
  mkdir -p "$site/$top/bundled"
  printf '#!/bin/sh\necho "pluxy %s"\n' "$1" >"$site/$top/pluxy"
  chmod +x "$site/$top/pluxy"
  echo '{}' >"$site/$top/bundled/index.json"
  tar -czf "$site/$top.tar.gz" -C "$site" "$top"
  sign_site "$site"
  sed "s|^release_public_key=.*|release_public_key='$(sed -n 2p "$work/release.pub")'|" "$repo/install.sh" >"$site/install.sh"
}

check_recipe() {
  local label=$1 expected=$2 latest=$3 home=$work/$1 tag=download/v$2 recipe actual
  recipe=$(awk -v label="$label" '
    /^```bash$/ { block = ""; reading = 1; next }
    /^```$/ && reading {
      reading = 0
      if (block ~ /sh install\.sh/) {
        if (block ~ /--version/) pinned = block
        else latest = block
      }
    }
    reading { block = block $0 ORS }
    END { printf "%s", (label == "Latest" || !pinned ? latest : pinned) }
  ' "$repo/docs/user/install.md")
  [ -n "$recipe" ] || fail "no install recipe in docs/user/install.md"
  recipe=${recipe/version=1.2.3-beta.1/version=$expected}
  mkdir "$home"
  (cd "$home" && env -i HOME="$home" TMPDIR="$home" PATH="$work/bin:$PATH" RELEASES="$work/releases" LATEST="$latest" \
    bash -eu -c "$recipe --no-service --bin-dir bin --data-dir share") >"$home/output"
  actual=$(jq -r .version "$home/share/pluxy-core/install.json")
  [ "$actual" = "$expected" ] || fail "$label recipe installed $actual, wanted $expected"
  {
    if [ "$label" = Latest ]; then
      echo latest/download/install.sh
      echo latest
    else
      echo "$tag/install.sh"
    fi
    echo "$tag/SHA256SUMS"
    echo "$tag/SHA256SUMS.sig"
    echo "$tag/pluxy-$expected-$os-$arch.tar.gz"
  } | diff -u - "$home/requests" || fail "wrong downloads for $label"
  echo "$label recipe installed $actual"
}

mkdir "$work/bin"
cat >"$work/bin/curl" <<'EOF'
#!/bin/sh
set -eu
while [ "$#" -gt 0 ]; do
  case $1 in
    -o | --output) shift; out=$1 ;;
    https://github.com/stdotwork/pluxy/releases/*) path=${1#*/releases/} ;;
  esac
  shift
done
echo "$path" >>"$HOME/requests"
case $path in
  latest) echo "https://github.com/stdotwork/pluxy/releases/tag/v${LATEST:?}" ;;
  latest/download/install.sh) cp "$RELEASES/download/v${LATEST:?}/install.sh" "$out" ;;
  download/v*) cp "$RELEASES/$path" "$out" ;;
  *) exit 1 ;;
esac
EOF
chmod +x "$work/bin/curl"
recipe_release 1.2.2
recipe_release 1.2.3-beta.1
recipe_release 1.2.3
check_recipe Latest 1.2.2 1.2.2
check_recipe beta 1.2.3-beta.1 1.2.2
check_recipe unpromoted 1.2.3 1.2.2
check_recipe no-latest 1.2.3-beta.1 ''

check_commands() {
  local label=$1 bin=$2 path=$3 home="$work/$1" next add_path
  mkdir "$home"
  env -i HOME="$home" TMPDIR="$home" PATH="$path" sh "$repo/install.sh" --version 1.2.3 --no-service \
    --bin-dir "$bin" --data-dir "$home/data" --public-key "$work/release.pub" \
    --base-url "file://$work/releases/download/v1.2.3" >"$home/output"
  next=$(sed -n 's/^Next: run  //p' "$home/output")
  add_path=$(sed -n '/^  export PATH=/p' "$home/output")
  [ "${next% setup}" != "$next" ] || fail "$label has no setup command"
  [ "$(env -i HOME="$home" PATH="$path" sh -eu -c "$next")" = 'pluxy 1.2.3' ] || fail "$label setup ran the wrong command"
  if [ "$label" = current ]; then
    [ "$next" = "pluxy setup" ] || fail "already on PATH but got a full path"
    [ -z "$add_path" ] || fail "already on PATH but got extra instructions"
  elif [[ "$bin" == *:* ]]; then
    [ -z "$add_path" ] || fail "a folder with a colon cannot go on PATH"
  else
    [ "$(env -i HOME="$home" PATH="$path" sh -eu -c "$add_path; command -v pluxy")" = "$bin/pluxy" ] || fail "$label PATH did not find pluxy"
  fi
}

mkdir "$work/old"
ln -s "$work/Latest/bin/pluxy" "$work/old/pluxy"
check_commands current "$work/current/bin" "$work/current/bin:$PATH"
check_commands shadowed "$work/shadowed/bin" "$work/old:$work/shadowed/bin:$PATH"
check_commands quoted "$work/quoted/Work team's \$tools" "$PATH"
check_commands colon "$work/colon/my:tools" "$PATH"

mkdir "$work/invalid"
for invalid in v1.2.3 0.01.0 1.2.3-rc.01 1.2.3-rc..1; do
  if env -i HOME="$work/invalid" PATH="$work/bin:$PATH" sh "$repo/install.sh" \
    --version "$invalid" --public-key "$work/release.pub" --no-service --bin-dir "$work/invalid/bin" \
    --data-dir "$work/invalid/share" >"$work/version.out" 2>&1; then
    fail "install.sh accepted version $invalid"
  fi
  grep -q 'is not a version' "$work/version.out" || fail "wrong refusal for $invalid"
  [ ! -e "$work/invalid/requests" ] || fail "install.sh requested a download for $invalid"
done
if [ "$archives" = --recipes ]; then exit 0; fi

archive=$(find "$archives" -maxdepth 1 -name "pluxy-*-$os-$arch.tar.gz" | head -n 1)
[ -f "$archive" ] || { echo "no pluxy-*-$os-$arch.tar.gz in $archives" >&2; exit 1; }
name=$(basename "$archive")
version=${name#pluxy-}
version=${version%-"$os"-"$arch".tar.gz}
"$work/pluxy-pack" -keygen "$work/other" >/dev/null

mkdir -p "$work/sites/good" "$work/sites/tampered-archive" "$work/sites/tampered-sums" "$work/sites/unsigned"
cp "$archive" "$work/sites/good/"
sign_site "$work/sites/good"
cp "$work/sites/good/"* "$work/sites/tampered-archive/"
printf 'x' >> "$work/sites/tampered-archive/$name"
cp "$work/sites/good/"* "$work/sites/tampered-sums/"
echo '0000 evil' >> "$work/sites/tampered-sums/SHA256SUMS"
cp "$work/sites/good/$name" "$work/sites/good/SHA256SUMS" "$work/sites/unsigned/"

port=$(python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
python3 -m http.server "$port" --bind 127.0.0.1 --directory "$work/sites" >/dev/null 2>&1 &
server=$!
for _ in $(seq 1 50); do
  curl -fsS -o /dev/null "http://127.0.0.1:$port/good/SHA256SUMS" 2>/dev/null && break
  sleep 0.1
done
curl -fsS -o /dev/null "http://127.0.0.1:$port/good/SHA256SUMS" || fail "the local release server did not start"
base=http://127.0.0.1:$port

fresh_home() {
  home=$work/home-$1
  mkdir -p "$home" "$work/tmp"
}

run_install() {
  env -i HOME="$home" PATH="$PATH" TMPDIR="$work/tmp" sh "$repo/install.sh" "$@"
}

refuses() {
  label=$1
  shift
  fresh_home "$label"
  if run_install "$@" >"$work/refused.out" 2>&1; then
    cat "$work/refused.out" >&2
    fail "install.sh installed from $label"
  fi
  grep -q 'install.sh:' "$work/refused.out" || fail "install.sh said nothing for $label"
  [ ! -e "$home/.local/share/pluxy-core" ] || fail "$label left the program behind"
  [ ! -e "$home/.local/bin/pluxy" ] || fail "$label left the link behind"
  echo "refused $label: $(grep 'install.sh:' "$work/refused.out" | head -n 1)"
}

refuses "a tampered archive" --version "$version" --base-url "$base/tampered-archive" --public-key "$work/release.pub" --no-service
refuses "tampered checksums" --version "$version" --base-url "$base/tampered-sums" --public-key "$work/release.pub" --no-service
refuses "an unsigned release" --version "$version" --base-url "$base/unsigned" --public-key "$work/release.pub" --no-service
refuses "another key's signature" --version "$version" --base-url "$base/good" --public-key "$work/other.pub" --no-service
refuses "a release with no key to check it" --version "$version" --base-url "$base/good" --no-service
refuses "the wrong version" --version 9.9.9 --base-url "$base/good" --public-key "$work/release.pub" --no-service

fresh_home foreign
mkdir -p "$home/.local/bin"
echo "somebody's program" > "$home/.local/bin/pluxy"
if run_install --version "$version" --base-url "$base/good" --public-key "$work/release.pub" --no-service >"$work/refused.out" 2>&1; then
  fail "install.sh replaced a pluxy it did not put there"
fi
[ "$(cat "$home/.local/bin/pluxy")" = "somebody's program" ] || fail "install.sh changed a file it did not place"
[ ! -e "$home/.local/share/pluxy-core" ] || fail "install.sh left files after refusing a foreign pluxy"
echo "refused a pluxy it did not place"

fresh_home main
run_install --version "$version" --base-url "$base/good" --public-key "$work/release.pub" --no-service | tee "$work/install.out"
install_dir=$(cd "$home/.local/share" && pwd -P)/pluxy-core
link=$home/.local/bin/pluxy
[ "$(readlink "$link")" = "$install_dir/pluxy" ] || fail "the link is not $install_dir/pluxy"
grep -q "Installed pluxy $version" "$work/install.out" || fail "install.sh did not say it installed $version"
grep -Eq "is not on your PATH|command still runs" "$work/install.out" || fail "install.sh did not explain why pluxy needs a full path"
[ "$("$link" --version | cut -d ' ' -f 1,2)" = "pluxy $version" ] || fail "the installed program reports another version"
[ -f "$install_dir/bundled/index.json" ] || fail "the bundled registry is not beside the program"
jq -e --arg v "$version" --arg d "$install_dir" --arg l "$link" \
  '.format == 1 and .version == $v and .dir == $d and .program == ($d + "/pluxy") and .link == $l and (.files | index("pluxy")) and (.files | index("bundled"))' \
  "$install_dir/install.json" >/dev/null || fail "install.json does not describe the install"
for rc in .bashrc .profile .zshrc .bash_profile .zprofile; do
  [ ! -e "$home/$rc" ] || fail "install.sh wrote $rc"
done

pluxy_env=(env -i HOME="$home" PATH="$home/.local/bin:$PATH" TMPDIR="$work/tmp" PLUXY_HOME="$home/pluxy-home" XDG_CONFIG_HOME="$home/.config" XDG_DATA_HOME="$home/.local/share" XDG_STATE_HOME="$home/.local/state" XDG_CACHE_HOME="$home/.cache")
"${pluxy_env[@]}" pluxy init -port 0 >/dev/null
listen=$(jq -r .listen "$home/pluxy-home/config.json")
"${pluxy_env[@]}" pluxy serve >"$work/serve.log" 2>&1 &
core=$!
for _ in $(seq 1 100); do
  curl -fsS -o /dev/null "http://$listen/healthz" 2>/dev/null && break
  kill -0 "$core" 2>/dev/null || { cat "$work/serve.log" >&2; fail "the installed pluxy exited"; }
  sleep 0.1
done
curl -fsS "http://$listen/healthz" >/dev/null || fail "the installed pluxy did not answer /healthz"
available=$("${pluxy_env[@]}" pluxy ext available --json)
echo "$available" | jq -e 'tostring | contains("pluxy/openai-compatible")' >/dev/null || fail "the installed pluxy offers no providers: $available"
echo "the installed pluxy serves on $listen and offers its bundled providers"

run_install --version "$version" --base-url "$base/good" --public-key "$work/release.pub" --no-service | tee "$work/update.out"
grep -q "Updated pluxy to $version" "$work/update.out" || fail "a second run did not say it updated"
[ "$(readlink "$link")" = "$install_dir/pluxy" ] || fail "the update moved the link"
[ -z "$(find "$home/.local/share" -maxdepth 1 -name '.pluxy-core.*')" ] || fail "the update left a staging folder"
[ "$(find "$home/.local/share" -maxdepth 1 -name 'pluxy-core*' | wc -l | tr -d ' ')" = 1 ] || fail "the update left a copy of the old program"

if [ "$os" = darwin ]; then
  unit_dir=$home/Library/LaunchAgents
  unit=$unit_dir/dev.pluxy.core.plist
else
  unit_dir=$home/.config/systemd/user
  unit=$unit_dir/pluxy.service
fi
mkdir -p "$unit_dir"
printf '[Service]\nExecStart=%s serve\n' "$install_dir/pluxy" > "$unit"
update_on_terminal="sh '$repo/install.sh' --version '$version' --base-url '$base/good' --public-key '$work/release.pub'"
if [ "$os" = darwin ]; then
  on_terminal=(script -q /dev/null sh -c "$update_on_terminal")
else
  on_terminal=(script -qec "$update_on_terminal" /dev/null)
fi
env -i HOME="$home" PATH="$PATH" TMPDIR="$work/tmp" "${on_terminal[@]}" \
  </dev/null >"$work/service-update.out" 2>&1 || { cat "$work/service-update.out" >&2; fail "an update on a terminal failed"; }
if grep -q 'Run pluxy in the background' "$work/service-update.out"; then
  fail "an update asked whether to run pluxy in the background when its service is installed already"
fi
grep -q 'pluxy service restart' "$work/service-update.out" || fail "an update did not say to restart the installed service"
rm "$unit"
if [ "$os" = darwin ]; then
  rmdir "$unit_dir" "$home/Library"
else
  rmdir "$unit_dir" "$home/.config/systemd"
fi
echo "an update on a terminal leaves an installed service alone and says to restart it"

"${pluxy_env[@]}" pluxy uninstall --yes
kill -0 "$core" 2>/dev/null && fail "pluxy uninstall left the core running"
core=''
[ ! -e "$install_dir" ] || fail "pluxy uninstall left $install_dir"
if [ -e "$link" ] || [ -L "$link" ]; then fail "pluxy uninstall left $link"; fi
[ ! -e "$home/pluxy-home" ] || fail "pluxy uninstall left pluxy's home"
left=$(find "$home" \( -type f -o -type l \) | head -n 5)
[ -z "$left" ] || fail "files are left in the home after uninstalling: $left"
echo "pluxy uninstall removed everything install.sh and pluxy placed"
