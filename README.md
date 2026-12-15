# ForeverDeploy

Where the Forever realms are defined and launched: every **flavor** (server codebase and client), every **realm**
(PvE, PvP, RP, …), the **website**, the **launcher**
release it hands out, the **addons** it lists, the **news** in the game and the launcher, and the AWS infrastructure
under all of it. Nothing here builds an image: `blairham/ForeverCore` builds the server, `blairham/ForeverLauncher`
the website and the launcher. This repo decides **which** build runs **where**, with **what** settings.

Public. Nothing account-specific is in git: the AWS account and registry, the database host, the realm's address,
the buckets and the AWS profile live in your own `site.env`, and the passwords in `secrets.env` (see "Your site").

## Layout

| Path | What it decides |
|---|---|
| `versions.env` | Versions shared by everything: website image, launcher release (`LAUNCHER_TAG`), Ollama/MySQL/aws-cli images, the registry |
| `flavors/<flavor>/` | A server codebase and client: `flavor.env` (client build, …) and `versions.env` (its login server, `BNETSERVER_TAG`) |
| `realms/<realm>/realm.env` | One realm: `FLAVOR`, `REALM_ID`, `REALM_TYPE` (pve/pvp/rp/rppvp), name, address, database, bots (`BOT_*`) |
| `realms/<realm>/versions.env` | That realm's world server and bot-bridge builds |
| `realms/<realm>/overrides/worldserver.conf` | Every worldserver.conf setting for that realm: rates, PvP rules, bot tuning (`Playerbot.*`) |
| `website/web.env` | The website's own settings (patch-notes and launcher repositories) |
| `website/sources.json` | The launcher's Addons tab: each addon's repository and pinned release (`"tag"`) |
| `website/breaking-news.txt` | The game's Breaking News box on the login and character-select screens |
| `website/games.json` | The games the launcher offers (one per flavor) and how it finds each client; `enabled: false` hides one (`/api/games`) |
| `website/launcher_news.json` | *(optional, not created yet)* The launcher's and website's news cards; absent = the built-in ones (see "News") |
| `k8s/server/` | The server's manifests (`base`, generic `eks` overlay), vendored from ForeverCore's release branch (then named `eks`) |
| `k8s/realms/<realm>/` | A realm as deployed: the eks overlay plus that realm's and flavor's versions and settings |
| `k8s/web/` | The website: ForeverLauncher's `k8s/` at a pinned commit, plus everything in `website/` |
| `k8s/jobs/` | One-shot Jobs run by hand (`rds-init`) |
| `compose/` | The same realm as compose services (local) and through kind-compose onto EKS |
| `terraform/` | The cluster, node groups, RDS, ECR, data bucket, GitHub OIDC roles |
| `shared/mysql-init/` | Database bootstrap for a local MySQL (compose `local-db` profile) |

## Your site

The repo describes the deployment; your **site** fills in what is yours. Four files, all outside git, in
`~/.config/forever/eks/` (or wherever `SITE_DIR` points):

| File | Holds | Template |
|---|---|---|
| `site.env` | The registry, database host, realm address, Elastic IP allocations, data bucket, website URL, AWS profile and region | `site.env.example` |
| `secrets.env` | `MYSQL_ROOT_PASSWORD`, `DB_PASSWORD`, `SOAP_PASSWORD`, `RDS_ADMIN_PASSWORD` | (the four keys) |
| `backend.hcl` | Terraform's S3 state backend | `backend.hcl.example` |
| `terraform.tfvars` | Terraform's variables | `terraform/terraform.tfvars.example` |

The repo carries tokens (`SITE_REGISTRY`, `SITE_DB_HOST`, …) where your values go; every `make` target that renders
k8s, compose or kind-compose replaces them from `site.env` and stops with "site.env is missing: …" if one is not
set, so a placeholder never reaches the cluster. To start a new deployment: copy the templates, `make tf-init`,
`make tf-apply`, then fill `site.env` from `terraform output`.

## Everyday use

```sh
make versions                        # every pinned version, one table
make diff                            # what an apply would change (website + every realm), read-only
make web-apply                       # website: image, launcher pin, addons, news (no game impact)
make realm-apply REALM=forever       # a realm; restarting a world server kicks everyone: check who is online
make realm-pull REALM=forever        # copy edits made in the cluster (admin API, Bots tab, news) back here
make tf-plan                         # infrastructure
```

**A deploy is a commit:** bump a tag in a `versions.env`, `make diff`, `make …-apply`, commit and push. An apply
always puts this repo's state back, so settings edited live (the website's admin API edits `overrides` and
`forever-env`; the launcher's Bots tab sets `BOT_BRIDGE_MODEL`) must be pulled in with `make realm-pull` first.

Secrets stay in `secrets.env` in your site folder (`MYSQL_ROOT_PASSWORD`, `DB_PASSWORD`, `SOAP_PASSWORD`,
`RDS_ADMIN_PASSWORD`); the Makefile reads it for terraform and compose. In the cluster they are the
`forever-secrets`, `forever-web-secrets`, `rds-admin` and `forever-certs` Secrets, created by hand.

## Releasing a server change

ForeverCore builds and publishes the server images; this repo decides which one a realm runs, on whichever target
runs it: docker-compose, kind-compose or AWS. A change reaches the game in two steps, each a merged pull request:

1. **Release it in ForeverCore.** Merge the change into ForeverCore's `release` branch with a Conventional Commit title
   (`feat(bots): …`, `fix(barrens): …`; `pr-title.yml` checks it). release-please keeps one release pull request,
   `chore(release): release X.Y.Z`, up to date with the changelog. Versions are semver release candidates of upstream's
   next release (upstream is at 0.1.42.1, so ours are `0.1.43-rc.1`, `0.1.43-rc.2`, …), published as prereleases named
   "Forever X.Y.Z". Merging it tags `vX.Y.Z`, and `release.yml` builds and
   pushes `forever-trinitycore:vX.Y.Z` and `forever-bot-bridge:vX.Y.Z` to ECR (about 40 minutes, GitHub's arm64
   runner). It deploys nothing. Check the images are there before going on:
   `aws ecr describe-images --repository-name forever-trinitycore --image-ids imageTag=vX.Y.Z`.
2. **Deploy it here.** On a branch, set `WORLDSERVER_TAG`, `WORLDSERVER_INIT_TAG` and `BOT_BRIDGE_TAG` in
   `realms/<realm>/versions.env` to `vX.Y.Z`, and `BNETSERVER_TAG` in `flavors/<flavor>/versions.env` when the login
   server should move too. Every target reads these same files (`versions.env`, the flavor's, the realm's), so the
   bump is the whole change; then apply it on the target that runs the realm:

   | Target | Check | Apply |
   |---|---|---|
   | AWS (`terraform/` + the `k8s/` kustomizations) | `make realm-pull REALM=<realm>` (commit what it brings back), then `make realm-diff REALM=<realm>`: only the image tags should change | `make realm-apply REALM=<realm>` |
   | docker-compose, on one machine | `make compose-config REALM=<realm>` | `make compose-up REALM=<realm>` (`COMPOSE_PROFILES=local-db` for a local MySQL) |
   | kind-compose, onto a cluster | `make kc-dry-run REALM=<realm>` | none yet: the cut-over from the kustomize objects is not decided (see "kind-compose") |

   A world server restart kicks everyone on the realm, so check who is online before you apply. Open the pull request
   with what the check showed, and merge it.

Going back is the same step with the previous tag. Every published release is still in ECR.

## Releasing a website change

The website (`SITE_WEBSITE_URL` in your site.env) is built from ForeverLauncher's
`web/`. Deploying it restarts only the `web` pod; no game server, no player is affected.

1. **Merge the change in ForeverLauncher** (CI runs the website tests), then **merge its release PR**
   (`chore(main): release X.Y.Z`). The release's Website image job pushes `forever-web:vX.Y.Z` to ECR, built from
   the `vX.Y.Z` tag; a version tag is never overwritten.
2. **Deploy it here**, on a branch: set `WEB_TAG` in `versions.env` **and** the `?ref=` in
   `k8s/web/kustomization.yaml` to that same `vX.Y.Z` (the manifests and the image must match).
   `make web-diff` should show the image (plus any manifest change in that release); open and merge the pull request,
   then from `main`: `make web-apply` and `kubectl --context forever -n forever rollout status deploy/web`.
3. **A fix that cannot wait for a release:** every ForeverLauncher `main` commit is also pushed as
   `forever-web:<short SHA>`. Pin `WEB_TAG` to that short SHA and the `?ref=` to the full SHA of the same commit, and
   go back to a version at the next release.
4. **Check it live**: `curl -s <site>/api/games`, `<site>/api/news`, and `curl -sI <site>/download/macos` (the
   redirect names the launcher version). `make web-diff` afterwards shows nothing.

Going back is the same steps with the previous `WEB_TAG` and ref; every image stays in ECR.

## Releasing a launcher or addon version

Nothing is built here: the launcher is released by ForeverLauncher's release-please, each addon by its own
repository. This repo only says which release players get.

- **Launcher:** set `LAUNCHER_TAG` in `versions.env` (e.g. `v1.7.0`) to a published release of
  blairham/ForeverLauncher, then `make web-diff` (the `LAUNCHER_TAG` env changes) and `make web-apply`. The
  website's downloads and self-update follow it at once. Check with `curl -sI <site>/download/macos`.
- **An addon:** set its `"tag"` in `website/sources.json` to a published release of that repository (an entry with
  no `"tag"` follows the latest release), then `make web-diff` and `make web-apply`. A tag GitHub does not know drops
  the addon from the list (the website logs `no release <tag> (404)`).
- **A new addon:** add an entry to `website/sources.json` (`repo`, optional `asset` prefix when one repository holds
  several addons, `tag`, `tags`, `featured`).

`make versions` lists every pin. Two limits that need launcher (app) changes: installed addons are still offered
their repository's latest release, and the launcher never self-updates to an older version than the one installed.

## News

There are two kinds, both served by the website, both changed with `make web-apply` and no restart of anything (the
website reads them on every request).

- **In game, the Breaking News box** (login and character-select screens): `website/breaking-news.txt`, plain text,
  paragraphs split by blank lines. It becomes the `forever-breaking-news` ConfigMap. An empty file means no box.
  Keep the file byte for byte as you want it shown (the pre-commit fixers leave `website/` alone).
- **The launcher's and the website's News cards**: `website/launcher_news.json`. Today there is no such file, so both
  show their built-in cards. To publish news:
  1. Create `website/launcher_news.json`, a list, newest first, of posts; only `title` is required:
     ```json
     [
       {"tag": "Server", "title": "Patch 0.1 is live", "body": "Bots now answer in the Barrens.",
        "url": "https://github.com/blairham/ForeverCore/releases", "date": "2026-12-14",
        "locales": {"fr": {"title": "Le patch 0.1 est en ligne"}}}
     ]
     ```
     `url` and `image` must start with `https://`, `http://` or `/`. `locales` (fr, en, es, pt) override any field
     for that language; the launcher itself asks for the base language only.
  2. The first time only, add it to the `forever-breaking-news` generator in `k8s/web/kustomization.yaml`:
     `files: [breaking_news.txt=../../website/breaking-news.txt, launcher_news.json=../../website/launcher_news.json]`.
  3. `make web-diff` (the ConfigMap gains `launcher_news.json`), `make web-apply`, then `curl -s <site>/api/news`.

  Malformed JSON, an empty list or no post with a title falls back to the built-in cards rather than breaking them.

## Games in the launcher

`website/games.json` is the list of games the launcher offers (served at `/api/games`, mounted at `/games`): one
entry per flavor, with how the launcher finds that game's client (`products`, `gameDirs`, `exes`, `macApp`) and its
`portal`. Only `"enabled": true` entries reach the launcher, and its game picker appears only when there is more than
one, so today players see WoW Forever alone. Turn Cataclysm Classic on only when its realm is up (see
`flavors/cata-classic/README.md`); then `make web-apply`.

## Adding a realm

A realm is a directory under `realms/` plus a kustomization under `k8s/realms/`. The first realm, `forever`, still
carries what its flavor shares (bnetserver, the `game` NLB, `bot-chat`) and keeps the unsuffixed object names. A
second realm of the same flavor needs, in this order:

1. **Server support** (ForeverCore issues, linked from this repo's issues): the entrypoint must honor `REALM_ID`
   (today `RealmID 70` is written into worldserver.conf), take per-realm database names (`characters`, `playerbot`),
   a world port, and `REALM_TYPE` (`GameType` and `realmlist.icon`).
2. **A flavor kustomization** (`k8s/flavors/<flavor>/`): bnetserver, the NLB and `bot-chat` move out of the first
   realm into it, with the same object names so nothing is recreated.
3. **The realm**: `k8s/realms/<realm>/` with `nameSuffix: -<realm>`, its own `forever-env`/`overrides`, its own world
   port on the NLB, and its own game data volume (the `game-data` claim is ReadWriteOnce).

**Stubs.** A realm with `ENABLED=0` in its `realm.env` is described but never rendered, diffed or applied.
`flavors/cata-classic` with its realm `realms/classic` is one: Cataclysm Classic, from TrinityCore's `cata_classic`
branch, with no image, data or server yet. Its README lists what it needs to go live.

A new **flavor** (retail master, 3.3.5, cata_classic, …) is a new image from its own TrinityCore branch, its own
client build and game data, and its own login server (3.3.5 uses `authserver`, not `bnetserver`): a
`flavors/<flavor>/` directory and its own kustomization.

## kind-compose

`compose/kind-compose.yml` has two targets that run the same compose files with the same settings:

- **eks**, the live cluster. `make kc-dry-run` is a server-side dry run and changes nothing; today it is clean except
  three Service `clusterIP` conflicts (worldserver, bnetserver, bot-chat), which are the cut-over from the kustomize
  objects. That cut-over is not decided, so `kc-up` and `kc-down` refuse this target; the plan and what was found
  so far are in `docs/kind-compose-cutover.md`.
- **local**, the same cluster's shape on this machine: `local/kind-eks.yml` describes it for
  [kind-eks](https://github.com/blairham/kind-eks) — the node groups, `gp3`, the NLB class, the RDS endpoint, the data bucket,
  the ECR registry and game-data-sync's Pod Identity association, each served by a local stand-in, with your site's values filled in from
  `site.env`. The only setting that differs is `PUBLIC_ADDRESS` (`local/local.env`).

```sh
brew install blairham/tap/kind-eks   # once (0.1.0 or later: brew upgrade kind-eks)
make local-up       # cluster, ECR images, external objects, game data, databases, then kind-compose up
make kc-ps KC_TARGET=local
make local-down     # the services; the cluster, databases and data stay
make local-delete   # everything
```

The game client connects to `127.0.0.1` (1119, 8081, 8085). `local-up` also starts the website on
`http://localhost:8088` (sign-up, and the launcher's Server and Bots tabs) and pulls the bots' model.

To play on it with the launcher (1.10.0 or later): Settings > Server (advanced) > **Add realm**, server address
`127.0.0.1`, website `http://localhost:8088`, then pick the realm in the game version list. Its login API port is
8081; if another program on your machine holds 8081, use **18081**, which `local-up` publishes too (kind-eks cannot
see a port another program holds: blairham/kind-eks#11). The local realm's account database is its own: sign up on
the local website.

`local-up` only reads from AWS: the images from ECR, the
game data from the bucket and `forever-certs` from the live cluster. Every step re-runs safely. kind-eks pulls its own
image (`ghcr.io/blairham/kind-eks`, at the installed version) the first time it needs it, and adds the
`kind-forever` context to your kubeconfig without changing your current one. To run a kind-eks checkout instead, pass
`KIND_EKS=<path to its build/kind-eks>` and build its image there first (`make image`).

The realm's images reach the cluster as they do on EKS: `local-up` pulls them from ECR into docker and `kind-eks push`es
them into the cluster's ECR stand-in, from which every node pulls them by their ECR names; an image that was never
pushed fails to pull. A cluster created by kind-eks before 0.1.0 cannot use the stand-in (`create` says so):
`make local-delete`, then `make local-up`.

## Infrastructure

`terraform/` was moved here from ForeverCore's release branch (then `eks`, `docker/terraform`) with its state unchanged
(the same S3 backend, configured in `terraform/`): `make tf-plan` reports no changes. Its own
README still describes the old paths.
ForeverCore no longer carries any of it (ForeverCore #25): it builds and publishes the images, and everything about
running them is here.

**Local files.** Only `~/.config/forever/eks/secrets.env` is still used (the Makefile reads it). The rest of that
folder was superseded by this repo and moved to `~/.config/forever/eks/retired-2026-12-14/` as a fallback; delete
it once nothing needs it.
