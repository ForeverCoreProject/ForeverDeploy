#!/bin/bash
# How long the world server holds out without MySQL, on a throwaway local kind cluster (chaos/README.md).
#   chaos/world/run.sh <outage> [<outage> ...]     e.g. 20s 90s
# BOTS=off turns the bots off; the default is the live realm's own settings, bots on.
# Reads nothing from your site folder, secrets or kubeconfig.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
deploy=$(cd "$here/../.." && pwd)
repos=$(cd "$deploy/.." && pwd)
launcher=${FOREVER_LAUNCHER:-$repos/ForeverLauncher}
plugins=${CHAOS_LAB_PLUGINS:-$repos/chaos-lab/bin/plugins}
# the realm list: this repo's example unless REALMS_DIR names another (your site's realms/), and its live group's first
# realm unless REALM names another
realms=${REALMS_DIR:-$deploy/realms}
realm=${REALM:-$(sed -n 's/^SITE_LIVE_GROUP=//p' "$deploy/site.defaults.env")/normal}
tag=$(sed -n 's/^WORLDSERVER_TAG=//p' "$realms/$realm/versions.env")
image=${SERVER_IMAGE:-forever-worldserver:$tag}
data=${GAME_DATA:-$deploy/build/game-data}
[ $# -gt 0 ] || { echo "usage: chaos/world/run.sh <outage> [<outage> ...]" >&2; exit 2; }
for tool in chaos-lab kind-compose kind-compose-provider kind docker; do
  command -v "$tool" >/dev/null || { echo "$tool is not on PATH" >&2; exit 1; }
done
[ -x "$plugins/outageduration-scenario" ] || { echo "no outageduration-scenario in $plugins (chaos-lab: make examples)" >&2; exit 1; }
docker image inspect "$image" >/dev/null 2>&1 || { echo "no $image in docker: pull it first (chaos/README.md)" >&2; exit 1; }
for d in dbc maps vmaps; do [ -d "$data/$d" ] || { echo "no $d in $data (GAME_DATA)" >&2; exit 1; }; done

b=$here/build; rm -rf "$b"; mkdir -p "$b/web" "$b/db" "$b/overrides"
git -C "$launcher" archive HEAD:web | tar -x -C "$b/web"
cp "$deploy/shared/mysql-init/01-trinity.sh" "$b/db/"
printf 'FROM mysql:8.4\nCOPY 01-trinity.sh /docker-entrypoint-initdb.d/\n' > "$b/db/Dockerfile"
if [ "${BOTS:-on}" = off ]; then
  echo 'Playerbot.Enable = 0' > "$b/overrides/worldserver.conf"
else
  cp "$realms/$realm/overrides/worldserver.conf" "$b/overrides/"
fi
sed -e "s#\./build/#./#" -e "s#@SERVER_IMAGE@#$image#" -e "s#@GAME_DATA@#$data#" -e "s#@OVERRIDES@#$b/overrides#" \
  "$here/compose.yaml" > "$b/compose.yaml"
sed 's#^compose: .*#compose: compose.yaml#' "$here/kind-compose.yml" > "$b/kind-compose.yml"
cp -R "$here/worldserver" "$b/"
echo "server: $image, bots ${BOTS:-on} ($realm), website: ForeverLauncher $(git -C "$launcher" rev-parse --short HEAD)"

state=$(mktemp -d); trap 'rm -rf "$state"' EXIT
export KUBECONFIG=$state/kubeconfig XDG_STATE_HOME=$state/state XDG_CACHE_HOME=$state/cache KIND_COMPOSE_STATE_DIR=$state/kc
rc=0
for outage in "$@"; do
  chaos-lab run -s DependencyOutageDuration --set component=worldserver --set dependency=mysql \
    --set observer=web --set path=/api/status --set field=online --set outage="$outage" --set settle="${SETTLE:-3m}" \
    -provider kind-compose -plugin-dir "$plugins" -no-history \
    -provider-opt project-directory="$b" -provider-opt target=ephemeral \
    -provider-opt ready-path.web=/healthz -provider-opt http-port.web=8000 || rc=1
done
exit $rc
