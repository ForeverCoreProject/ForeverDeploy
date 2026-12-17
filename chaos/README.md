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
