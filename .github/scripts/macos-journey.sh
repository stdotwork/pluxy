#!/usr/bin/env bash
set -euo pipefail

repo=$(cd "$(dirname "${BASH_SOURCE[0]}")/../.." && pwd)
work=$(mktemp -d)
uid=$(id -u)
agent="gui/$uid/dev.pluxy.core"
plist="$HOME/Library/LaunchAgents/dev.pluxy.core.plist"
upstream=''
cleanup() {
  [ -z "$upstream" ] || kill "$upstream" 2>/dev/null || true
}
trap cleanup EXIT

step() { printf '\n=== %s\n' "$*"; }
fail() { printf 'journey: FAIL: %s\n' "$*" >&2; exit 1; }
[ "${GITHUB_ACTIONS:-}" = true ] && [ "$(uname -s)" = Darwin ] || fail "this installs pluxy, its launch agent and coding-tool settings for the signed-in user, so it runs only on a disposable macOS CI runner"
snapshot() {
  for d in "$HOME/Library/LaunchAgents" "$HOME/Library/Application Support" "$HOME/Library/Caches" "$HOME/.local" "$HOME/.config" "$HOME/.claude" "$HOME/.codex" "$HOME/.claude.json"; do
    [ -e "$d" ] || continue
    find "$d" -maxdepth 4 \( -type f -o -type l \) 2>/dev/null | grep -v -E '/(go-build|Homebrew|pip|node-gyp|ms-playwright|com\.apple|Caches/(go|bun|cargo))' || true
  done | sort
}

step "the Mac"
sw_vers
uname -m
launchctl print "gui/$uid" >/dev/null && echo "gui/$uid exists"
security list-keychains || true

step "build the darwin archive with its add-ons"
archives=$work/archives
(cd "$repo/next" && go generate ./internal/panel >/dev/null && go run ./cmd/pluxy-pack -out "$work/dist" -platforms "darwin/$(go env GOARCH)" -core -core-archive 0.0.1)
mkdir -p "$archives"
mv "$work"/dist/pluxy-0.0.1-darwin-*.tar.gz "$archives/"
ls -l "$archives"

snapshot >"$work/before.txt"

step "install.sh, update and uninstall in a throwaway home (install-check.sh)"
bash "$repo/.github/scripts/install-check.sh" "$archives"

step "install for this user with install.sh"
(cd "$repo/next" && go build -o "$work/pluxy-pack" ./cmd/pluxy-pack)
"$work/pluxy-pack" -keygen "$work/release" >/dev/null
site=$work/site
mkdir -p "$site"
cp "$archives"/*.tar.gz "$site/"
(cd "$site" && shasum -a 256 -- pluxy-*.tar.gz >SHA256SUMS)
"$work/pluxy-pack" -sign-file "$site/SHA256SUMS" -sign-key "$work/release.key" >/dev/null
port=$(python3 -c 'import socket; s = socket.socket(); s.bind(("127.0.0.1", 0)); print(s.getsockname()[1])')
python3 -m http.server "$port" --bind 127.0.0.1 --directory "$site" >/dev/null 2>&1 &
server=$!
for _ in $(seq 1 50); do curl -fsS -o /dev/null "http://127.0.0.1:$port/SHA256SUMS" 2>/dev/null && break; sleep 0.2; done
sh "$repo/install.sh" --version 0.0.1 --base-url "http://127.0.0.1:$port" --public-key "$work/release.pub" --no-service
kill "$server"
export PATH="$HOME/.local/bin:$PATH"
command -v pluxy
pluxy --version

step "pluxy init and pluxy service install"
pluxy init -port 0 --json | tee "$work/init.json"
config=$(jq -r .config "$work/init.json")
listen=$(jq -r .listen "$work/init.json")
case $config in "$HOME/Library/Application Support/pluxy/config.json") ;; *) fail "pluxy's home is $config" ;; esac
pluxy service install
[ -f "$plist" ] || fail "no launch agent at $plist"
plutil -lint "$plist"
cat "$plist"
launchctl print "$agent" | head -30
for _ in $(seq 1 100); do curl -fsS -o /dev/null "http://$listen/healthz" 2>/dev/null && break; sleep 0.2; done
curl -fsS "http://$listen/healthz" >/dev/null || fail "core did not answer after service install"
pluxy service status --json | tee "$work/status.json"
jq -e '.installed and .state == "active"' "$work/status.json" >/dev/null || fail "status is not active"
core_pid=$(jq -r .pid "$work/status.json")

step "core killed: the supervisor starts it again"
kill -9 "$core_pid"
for _ in $(seq 1 60); do
  pid=$(pluxy service status --json 2>/dev/null | jq -r '.pid // 0' || true)
  [ "$pid" != 0 ] && [ "$pid" != "$core_pid" ] && break
  sleep 0.5
done
[ "$pid" != "$core_pid" ] && [ "$pid" != 0 ] || fail "core was not started again"
echo "core came back as $pid"

step "supervisor killed: launchd starts it again"
sup=$(launchctl print "$agent" | awk '/^\tpid = /{print $3}')
[ -n "$sup" ] || fail "launchctl shows no pid"
kill -9 "$sup"
for _ in $(seq 1 60); do
  now=$(launchctl print "$agent" 2>/dev/null | awk '/^\tpid = /{print $3}')
  [ -n "$now" ] && [ "$now" != "$sup" ] && curl -fsS -o /dev/null "http://$listen/healthz" 2>/dev/null && break
  sleep 0.5
done
[ -n "$now" ] && [ "$now" != "$sup" ] || fail "launchd did not start the service again"
echo "supervisor came back as $now"

step "service stop, start, restart"
pluxy service stop
if launchctl print "$agent" >/dev/null 2>&1; then fail "the agent is still loaded after stop"; fi
if curl -fsS -o /dev/null "http://$listen/healthz" 2>/dev/null; then fail "core still answers after stop"; fi
pluxy service status --json | jq -c '{installed, state, detail}' || true
pluxy service start
for _ in $(seq 1 100); do curl -fsS -o /dev/null "http://$listen/healthz" 2>/dev/null && break; sleep 0.2; done
curl -fsS -o /dev/null "http://$listen/healthz" || fail "core did not come back after start"
pluxy service restart
for _ in $(seq 1 100); do curl -fsS -o /dev/null "http://$listen/healthz" 2>/dev/null && break; sleep 0.2; done
curl -fsS -o /dev/null "http://$listen/healthz" || fail "core did not come back after restart"
pluxy stop
if curl -fsS -o /dev/null "http://$listen/healthz" 2>/dev/null; then fail "core still answers after pluxy stop"; fi
pluxy service start
for _ in $(seq 1 100); do curl -fsS -o /dev/null "http://$listen/healthz" 2>/dev/null && break; sleep 0.2; done

step "a fake upstream, a provider, an account, requests"
(sleep 3600 | (cd "$repo/next" && go run ./e2e/panelcore) >"$work/upstream.json" 2>"$work/upstream.err") &
upstream=$!
for _ in $(seq 1 600); do [ -s "$work/upstream.json" ] && break; sleep 0.5; done
up_base=$(head -n 1 "$work/upstream.json" | jq -r .base)
up_key=$(head -n 1 "$work/upstream.json" | jq -r .client_key)
pluxy setup apply --pick pluxy/openai-compatible
printf '%s\n' "$up_key" | pluxy account add pluxy/openai-compatible --input base_url="$up_base/v1"
pluxy model list
client_key=$(jq -r '.client_keys[0]' "$config")
curl -sS -D "$work/chat.h" "http://$listen/v1/chat/completions" -H "Authorization: Bearer $client_key" -H 'Content-Type: application/json' \
  -d '{"model":"fake-model","messages":[{"role":"user","content":"hi"}]}' | tee "$work/chat.json"
grep -q '200' "$work/chat.h" || fail "the chat request did not answer 200"

step "connect coding tools"
for tool in claude-code codex opencode gemini-cli crush; do
  pluxy client connect "$tool" || echo "connect $tool failed"
done
pluxy client list
find "$HOME/.claude" "$HOME/.codex" "$HOME/.config/opencode" "$HOME/.gemini" "$HOME/.config/crush" -type f 2>&1 | head -40
grep -n "127.0.0.1" "$HOME/.claude/settings.json" "$HOME/.codex/config.toml" || fail "the tools do not point at core"

step "the service sees this user's PATH"
plutil -extract EnvironmentVariables.PATH raw "$plist"

step "pluxy uninstall"
pluxy uninstall --yes
[ ! -e "$plist" ] || fail "the launch agent is left"
if launchctl print "$agent" >/dev/null 2>&1; then fail "the agent is still loaded"; fi
if curl -fsS -o /dev/null "http://$listen/healthz" 2>/dev/null; then fail "core still answers after uninstall"; fi
kill "$upstream" 2>/dev/null || true
upstream=''
sleep 2
pgrep -fl "\.local/(bin|share/pluxy-core)/pluxy|pluxy service run|pluxy serve" && fail "pluxy processes are left" || true
snapshot >"$work/after.txt"
echo "--- left behind (after minus before):"
comm -13 "$work/before.txt" "$work/after.txt" | tee "$work/left.txt"
security find-generic-password -l pluxy 2>/dev/null && fail "a keychain item named pluxy is left" || true
[ ! -s "$work/left.txt" ] || fail "files are left behind"
echo "journey: OK"
