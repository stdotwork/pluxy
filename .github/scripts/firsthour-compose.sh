set -euo pipefail
export COMPOSE_PROJECT_NAME=firsthour
sed 's|image: ghcr.io/stdotwork/pluxy:latest|build: .|' compose.example.yaml > compose.yaml
docker compose config -q
cp .agents/skills/verify-pluxy/scripts/fake-upstream.py "$HOME/server.py"
sed -i 's/("127.0.0.1", port)/("0.0.0.0", port)/' "$HOME/server.py"
run() { docker compose exec -T core pluxy "$@"; }
cleanup() {
  docker compose logs --tail 12 core
  docker rm -f trial-fake || true
  docker compose down -v
}
trap cleanup EXIT
answer() {
  run status
  run model list
  key=$(docker compose exec -T core cat /config/config.json | jq -er '.client_keys[0]')
  echo "::add-mask::$key"
  curl -fsS -H "Authorization: Bearer $key" -H 'Content-Type: application/json' http://127.0.0.1:8400/v1/chat/completions -d '{"model":"fake-gpt","messages":[{"role":"user","content":"hello"}]}' | jq -e '.choices[0].message.content | startswith("ok from")'
  run usage events
}
if [[ $1 = restore ]]; then
  docker load -i "$HOME/image.tar.gz"
  docker compose run --rm --no-deps -T --entrypoint tar core -xzf - -C /config < "$HOME/trial.tgz"
fi
docker compose up -d --wait
docker run -d --name trial-fake --network firsthour_default --network-alias fake -v "$HOME/server.py:/server.py:ro" python:3-alpine python /server.py /tmp 9123
sleep 2
if [[ $1 = install ]]; then
  run status
  run key rotate-management --yes --show-key >/dev/null
  run ext install pluxy/openai-compatible
  openssl rand -hex 24 | run account add pluxy/openai-compatible --input base_url=http://fake:9123/v1
  answer
  echo "First answer after ${SECONDS}s"
  docker compose build --build-arg VERSION=0.0.2
  docker compose up -d --wait
  run --version | grep 0.0.2
  answer
  docker compose stop core
  umask 077
  docker compose run --rm --no-deps -T --entrypoint tar core -czf - -C /config . > "$HOME/trial.tgz"
  tar -tzf "$HOME/trial.tgz" | grep -E 'config.json|credentials/|packages.json' | head -10
  docker save firsthour-core | gzip -1 > "$HOME/image.tar.gz"
else
  answer
  echo "Restored on a new runner in ${SECONDS}s"
fi
