# kind-compose cut-over: plan and findings

> Moved here from the retired `~/.config/forever/eks/kind-compose-parity.md` (2026-12-14, ForeverDeploy #3). Written
> 2026-12-13, when the compose files lived on ForeverCore's `eks` branch; they are now `compose/` in this repo and
> `make kc-dry-run` runs the dry run. Paths below that name ForeverCore worktrees are historical. The cut-over itself
> is still undecided (README, "kind-compose").

# kind-compose → EKS parity for ForeverCore (draft, 2026-12-13)

Goal: `kcompose -target eks up -d` deploys ForeverCore from `docker/docker-compose.yml` and ends up
equivalent to `kubectl apply -k docker/k8s/overlays/eks` (branch `eks`), with `--dry-run` to test
first. Terraform keeps building the infrastructure (cluster, node groups, RDS, ECR, EIPs, buckets, pod
identity); kind-compose replaces only the kustomize workload layer.

Done so far: `--dry-run` (kind-compose worktree `../kind-compose-dry-run`, branch `dry-run`,
uncommitted). Remote `context:` targets already exist (#7) but have never run on real EKS.

## Already expressible today

| EKS overlay | compose / kind-compose today |
| --- | --- |
| ECR images, per-build tags | `registry:` on the target; tags are `kc-<image id>` instead of the commit SHA |
| arm64 nodes | images are built for the nodes' arch automatically |
| namespace `forever` | `namespace:` on the target (**use another one while testing**, see below) |
| requests/limits | `deploy.resources.reservations/limits` (mapped) |
| `terminationGracePeriodSeconds: 120` | `stop_grace_period: 2m` (mapped, already in the file) |
| PUBLIC_ADDRESS, bucket, EIPs from terraform | `terraform output -raw eks_params_env > eks.env`, then `--env-file eks.env` |
| certs Secret | compose `secrets:` from files, in an EKS override file |
| bot-chat Ollama service + model pull | ordinary services in an EKS override file (pull = one-shot with `service_completed_successfully`) |
| game-data-sync Job + wait-for-data init | a one-shot service with `depends_on: {condition: service_completed_successfully}`, which is better than the init-container poll |

## Gaps: need a kind-compose feature (decisions for you)

1. **Per-target compose files.** RDS replaces the `mysql` service, the binds (`./overrides`,
   `./mysql-init`, `./data`, `./certs`) need EKS replacements, `DB_HOST` changes. Proposal:
   `targets.eks.compose: [docker-compose.yml, docker-compose.eks.yml]`, with compose's own `!reset`
   to drop `mysql` and its `depends_on`. Small, and it is pure compose.
2. **Kubernetes-only settings per service:** nodeSelector/tolerations (bot-chat on the `ollama` node
   group), pod anti-affinity (worldserver vs mysql), `serviceAccountName` (game-data-sync's pod
   identity), CronJob (realm-keep-online). Proposal: an `x-kubernetes:` extension on a service
   (compose ignores `x-` keys, so docker compose still runs the file). Alternative: map compose's
   `deploy.placement.constraints` for node labels, which covers nodeSelector only.
3. **Published ports as a LoadBalancer.** Today a remote target port-forwards to the laptop. EKS
   needs one NLB for bnetserver (1119, 8081) and worldserver (8085), with the EIP, client-IP and
   cross-zone annotations. Proposal: target-level `publish: {type: LoadBalancer, loadBalancerClass,
   annotations}`, which makes one Service per target selecting every published service and
   targeting ports by name. That is exactly the shape `game-lb.yaml` has.
4. **Pods vs Deployments.** kind-compose runs bare Pods (faithful to compose's `restart:`), so a lost
   node is never rescheduled. On EKS with spot or upgrades that matters. Proposal: on remote targets,
   services with `restart: always|unless-stopped` become a Deployment with 1 replica (Recreate
   strategy); one-shots stay Pods/Jobs.
5. **bot-bridge as worldserver's sidecar.** They share the `bridge` volume; as two pods on a
   ReadWriteOnce gp3 claim they must land on one node. Proposal: `x-kubernetes.sidecarOf: worldserver`
   (merged into that pod), or required pod affinity derived from a shared RWO volume.
6. **Per-volume storage class and size** (`gp3-mysql` 20Gi with backup tags vs `gp3`). Today it is
   one `volumeSize`/`storageClass` per target. Proposal: `x-kubernetes: {storageClass, size}` on a
   compose volume.
7. **Secrets as Secrets.** `DB_PASSWORD` is plain env in the pod spec today. Proposal: env values that
   come from `--env-file` secret files render into a Secret plus `secretKeyRef` (or map compose
   `secrets:` with `environment` targets).

## Safety for the first real run on `forever`

- **Never point it at namespace `forever` while kustomize owns it.** kind-compose creates headless
  Services named after each service (`worldserver`, `bnetserver`, `mysql`, …) and server-side-applies
  with `force`, so it would take over the live kustomize Services' fields. Use a separate namespace
  (`forever-kc`) and no LoadBalancer until the cut-over is planned.
- `--dry-run` against a namespace that does not exist checks nothing inside it (the API server
  refuses namespaced dry runs there). For a real server-side check, create the empty namespace first
  (`kubectl --context forever create ns forever-kc`); that is the only change, and it is yours to make.
- Dry-run still reads the nodes, lists the namespace, and talks to docker (ECR login needed only for
  a real push).

## Suggested order

1. Merge `--dry-run` (PR after you read it).
2. Per-target compose files (gap 1), then `docker-compose.eks.yml` in ForeverCore's `eks` branch,
   dry-run against `forever-kc`.
3. LoadBalancer publishing (3) + `x-kubernetes` (2, 5, 6) as one design PR.
4. Deployments on remote (4), Secrets (7).
5. Cut-over plan from kustomize to kind-compose (or keep both: kind-compose for dev, kustomize for prod).

## First dry run against the live cluster (2026-12-13)

Run: compose file from `origin/eks` + a scratch `docker-compose.eks.yml` (mysql to a profile, RDS host,
named volumes instead of binds, certs as a compose secret), `--dry-run up -d`, context `forever`,
namespace `forever`. Nothing changed (worldserver Service clusterIP/resourceVersion identical after).

- The unmodified compose file is refused outright: 4 bind mounts (mysql-init, overrides, data, certs).
- With the override, 3 hard failures from the API server: Services `worldserver`, `bnetserver`,
  `ollama` exist as ClusterIP; kind-compose's are headless (`clusterIP: None`, immutable).
- Silent dangers the server cannot catch: kind-compose would start bare Pods `worldserver-1` and
  `bnetserver-1` **beside** the live Deployments (it only sees its own labeled pods), i.e. a second
  worldserver on the same RDS realm; and its volumes are new empty claims (`forever-game-data`,
  `forever-bridge`) rather than the live `game-data` / `bot-bridge`, so the realm would start with no
  game data and the bots with no memories.
- Not expressible yet: the `game` NLB (ports would be port-forwarded to the laptop), ollama's
  nodeSelector/toleration, worldserver's anti-affinity and wait-for-data init, overrides ConfigMap,
  `forever-secrets` secretKeyRefs, realm-keep-online CronJob, Recreate Deployments.
- Not in this compose project at all: `web` (ForeverCoreClient), so parity needs two projects or one
  compose file joining both.

## Status 2026-12-13 (end of day)

Done and merged: kind-compose #9–#15; ForeverCore #12 (`docker/docker-compose.eks.yml` on `eks`).
Dry run from kind-compose `main` against namespace `forever`: clean except the 3 Service clusterIP
conflicts (worldserver, bnetserver, bot-chat), which are the cut-over itself.

Remaining:
1. Release kind-compose (release-please PR #8), so `brew upgrade kind-compose` has it.
2. Cut-over, on a day you pick: check online players; delete the kustomize Deployments and Services
   (keep the claims, Secrets, ConfigMaps and the `game` Service, which kind-compose takes over with the
   same NLB and EIPs); `kcompose -c ~/.config/forever/eks/kind-compose.yml --env-file <eks.env> up -d`.
3. DB_PASSWORD as a file (needs docker-compose.yml to stop requiring it at load time).
4. The website (ForeverCoreClient) is its own compose project; not covered.
