#!/bin/bash
# Fault tests of the website on a throwaway local kind cluster (chaos/README.md).
#   chaos/run.sh [scenario ...]    default: HardKillRecovery DependencyOutageDegrades
# Reads nothing from your site folder, secrets or kubeconfig.
set -euo pipefail
here=$(cd "$(dirname "$0")" && pwd)
repos=$(cd "$here/../.." && pwd)
launcher=${FOREVER_LAUNCHER:-$repos/ForeverLauncher}
core=${FOREVER_CORE:-$repos/ForeverCore}
plugins=${CHAOS_LAB_PLUGINS:-$repos/chaos-lab/bin/plugins}
for tool in chaos-lab kind-compose kind-compose-provider kind docker; do
  command -v "$tool" >/dev/null || { echo "$tool is not on PATH" >&2; exit 1; }
done
[ -x "$plugins/dependencyoutage-scenario" ] || { echo "no dependencyoutage-scenario in $plugins (chaos-lab: make examples)" >&2; exit 1; }

# The build contexts, from the committed trees only: nothing untracked, no .env.
rm -rf "$here/build"; mkdir -p "$here/build/web" "$here/build/db"
git -C "$launcher" archive HEAD:web | tar -x -C "$here/build/web"
cp "$here/db/Dockerfile" "$here/db/10-load.sh" "$here/build/db/"
git -C "$core" show HEAD:sql/base/auth_database.sql > "$here/build/db/auth.sql"
git -C "$core" show HEAD:sql/base/characters_database.sql > "$here/build/db/characters.sql"
echo "website: ForeverLauncher $(git -C "$launcher" rev-parse --short HEAD); schema: ForeverCore $(git -C "$core" rev-parse --short HEAD)"

state=$(mktemp -d); trap 'rm -rf "$state"' EXIT
export KUBECONFIG=$state/kubeconfig XDG_STATE_HOME=$state/state XDG_CACHE_HOME=$state/cache KIND_COMPOSE_STATE_DIR=$state/kc
[ $# -gt 0 ] || set -- HardKillRecovery DependencyOutageDegrades
rc=0
for sc in "$@"; do
  chaos-lab run -s "$sc" --set component=web --set dependency=mysql --set path=/api/status --set field=players --set page=/ \
    -provider kind-compose -plugin-dir "$plugins" -no-history \
    -provider-opt project-directory="$here" -provider-opt target=ephemeral \
    -provider-opt ready-path.web=/healthz -provider-opt http-port.web=8000 || rc=1
done
exit $rc
