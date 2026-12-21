# Fault tests of the website

The website and an empty MySQL 8.4, on a kind cluster of their own that the run creates and deletes, with
[chaos-lab](https://github.com/blairham/chaos-lab) injecting faults through Chaos Mesh. Nothing here reads your
site folder, your secrets or your kubeconfig, and the passwords in `compose.yaml` are throwaway ones.

- **web** is ForeverLauncher's `web/` at its checked-out commit, with the world server and bnetserver at names
  that do not resolve (`*.invalid`) and WowUp Hub off, so it calls nothing outside the cluster.
- **mysql** has the `auth` and `characters` schemas from ForeverCore's `sql/base` and their static rows, with
  no accounts or characters.

```sh
chaos/run.sh                              # both scenarios below
chaos/run.sh DependencyOutageDegrades     # one
```

It needs `chaos-lab` (v0.6.1 or newer), `kind-compose`, `kind-compose-provider`, kind and Docker on `PATH`, and
ForeverLauncher, ForeverCore and chaos-lab checked out beside this repository (`FOREVER_LAUNCHER`, `FOREVER_CORE`,
`CHAOS_LAB_PLUGINS` say otherwise), chaos-lab with `make examples` run. Each scenario takes about four minutes.

| Scenario | Passes when |
|---|---|
| `HardKillRecovery` | the website's container, killed, restarts in place and is ready again within a minute |
| `DependencyOutageDegrades` | cut off from MySQL, the website stays ready and is not restarted, `/api/status` answers `players: null`, and the count is back within a minute of the revert |

`DependencyOutageDegrades` also times `/api/status` and `/` before and during the outage. Those timings are
the point: before ForeverLauncher#55 both took 5 s per request while MySQL was unreachable, and the scenario
still passed.

Not covered yet: the world server and bnetserver, sign-up (it needs the world server's SOAP), and a MySQL that
is down rather than unreachable.

## The world server without MySQL

`chaos/world/run.sh` cuts the world server off from its MySQL for each length given, on a kind cluster of its
own per length, and prints what followed: when the website (`/api/status`, `online`) saw it go down and come back,
and each restart, in seconds since the cut. It runs the released server image with the game data, its own empty
databases (the server fills them on first start, about 4 minutes), and the website.

```sh
chaos/world/run.sh 20s 90s            # bots on: the live realm's settings (REALM in REALMS_DIR; default the example's)
BOTS=off chaos/world/run.sh 90s       # bots off
```

It needs, besides what the website's tests need:

- **The server image in local docker**, `forever-trinitycore:<the realm's WORLDSERVER_TAG>` (`SERVER_IMAGE` names
  another). Pull it from your registry once and tag it without the registry:
  ```sh
  aws ecr get-login-password | docker login --username AWS --password-stdin <registry>
  docker pull <registry>/forever-trinitycore:<tag> && docker tag <registry>/forever-trinitycore:<tag> forever-trinitycore:<tag>
  docker logout <registry>
  ```
- **The game data** in `build/game-data` (`GAME_DATA` says otherwise): `dbc`, `maps`, `vmaps`, and `mmaps` for the bots.
- **About 10 GB for docker**: the world server takes 5.2 GB with bots off and 6.7 GB with them on, MySQL 1.4 GB.

Measured with v0.1.43-rc.5 (#49):

| Cut off | Bots | Crashed at | Offline |
|---|---|---|---|
| 20 s | off | no | never |
| 90 s | off | t+80 s | 20 s |
| 20 s | on | no | never |
| 45 s | on | no | never |
| 90 s | on | t+61 s | 62 s |

The world thread blocks on its first query after the cut, and after `MaxCoreStuckTime` (60 s) the freeze detector
crashes the server on purpose (`World Thread hangs for 60054 ms, forcing a crash!`). With bots on it queries almost at
once, so the limit is between 45 s and a minute from the start of an outage, then about a minute down. The bots
here had no players to follow; the server held no players either.
