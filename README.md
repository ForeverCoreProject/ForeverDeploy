# ForeverDeploy

Where the Forever realms are defined and launched: every **flavor** (server codebase and client), every **realm**
(PvE, PvP, RP, …), the **website**, the **launcher**
release it hands out, the **addons** it lists, the **news** in the game and the launcher, and the AWS infrastructure
under all of it. Nothing here builds an image: `ForeverCoreProject/ForeverCore` builds the server, `ForeverCoreProject/ForeverLauncher`
the website and the launcher. This repo decides **which** build runs **where**, with **what** settings.

Public. Nothing account-specific is in git: the AWS account and registry, the database host, the realm's address,
the buckets and the AWS profile live in your own `site.env`, and the passwords in `secrets.env` (see "Your site").

## Layout

| Path | What it decides |
|---|---|
| `versions.env` | Versions shared by everything: website image, launcher release (`LAUNCHER_TAG`), Ollama/MySQL/aws-cli images, the registry |
| `flavors/<flavor>/` | A server codebase and client ("Flavors"): `deploy.env` (how it is deployed: its login server and ports, data prefix, bots), `flavor.env` (client build, its own databases) and `versions.env` (its image and login server tag) |
| `realms/` | **An example** realm list: one group with one realm, and an off example realm group per upstream flavor ("Flavors"). Your own realm list lives in your site ("Your realms"); this one is used only when your site has none |
| `<realm list>/<group>/<ruleset>/realm.env` | One realm: `FLAVOR`, `REALM_ID`, `REALM_TYPE` (pve/pvp/rp/rppvp), name, address, database, bots (`BOT_*`) |
| `<realm list>/<group>/<ruleset>/versions.env` | That realm's world server and bot-bridge builds |
| `<realm list>/<group>/<ruleset>/overrides/worldserver.conf` | Every worldserver.conf setting for that realm: rates, PvP rules, bot tuning (`Playerbot.*`) |
| `website/web.env` | The website's own settings: the patch-notes and launcher repositories and the addon index, as site values (`SITE_PATCH_NOTES_REPO`, `SITE_LAUNCHER_REPO`, `SITE_ADDONS_INDEX_URL`, defaults in `site.defaults.env`) |
| `website/sources.json` | The launcher's Addons tab: each addon's repository and pinned release (`"tag"`) |
| `website/breaking-news.txt` | The game's Breaking News box on the login and character-select screens |
| `website/games.json` | The games the launcher offers (one per flavor) and how it finds each client; `enabled: false` hides one (`/api/games`) |
| `website/launcher_news.json` | *(optional, not created yet)* The launcher's and website's news cards; absent = the built-in ones (see "News") |
| `k8s/server/` | The server's manifests (`base`, generic `eks` overlay), vendored from ForeverCore's release branch (then named `eks`) |
| `build/bases/` | *(not committed)* Each realm group and realm as deployed, and the login and bots with the live group's settings: written from the realm list by `make realms` (`forever realms`) before every render, diff and apply. Your site repo's `gitops/bases/` is the same, for Argo CD |
| `k8s/web/` | The website: ForeverLauncher's `k8s/` at a pinned commit, plus everything in `website/` |
| `k8s/login/` | The central login's shared parts: `login-db-tunnel`, the way in to the auth database for realms outside the cluster |
| `k8s/jobs/` | One-shot Jobs run by hand (`rds-init`) |
| `compose/` | The realms as compose services through kind-compose: one file per piece, `project-<piece>.yml` (`project-login.yml`, `project-<group>.yml`, the LTR's `project-ltr.yml` and `project-ltr-login.yml`), *not committed*: `make kc-render` writes them from the realm list (`forever compose`) |
| `app/` | Forever Control, the desktop app for server administrators (see "Forever Control") |
| `cmd/forever/`, `command/`, `internal/` | `forever`, this checkout's own tools in Go: `realms`, `gitops`, `realm`, `authenticator`. The Makefile and Forever Control run it (`go run ./cmd/forever`); `docs/cli.md` has every command |
| `terraform/` | The cluster, node groups, RDS, ECR, data bucket, GitHub OIDC roles |
| `shared/mysql-init/` | Database bootstrap for a local MySQL (compose `local-db` profile) |
| `chaos/` | Fault tests of the website on a throwaway local kind cluster (`chaos/README.md`) |

## Your site

The repo describes the deployment; your **site** fills in what is yours: files outside git, in
`~/.config/forever/eks/` (or wherever `SITE_DIR` points). A fork of this repo needs no changes of its own: everything
specific to your server is here.

| File | Holds | Template |
|---|---|---|
| `site.env` | The registry, database host, realm address, Elastic IP allocations, data bucket, website URL, AWS profile and region | `site.env.example` (AWS), `local/site.env.example` (this machine only) |
| `secrets.env` | `MYSQL_ROOT_PASSWORD`, `DB_PASSWORD`, `SOAP_PASSWORD`, `RDS_ADMIN_PASSWORD`, `WEB_ORIGIN_SECRET` | `secrets.env.example` |
| `certs/` | The login server's certificate and your own root CA, which every launcher for your server is built with | `make certs` writes it ("Certificates") |
| `backend.hcl` | Terraform's S3 state backend (AWS only) | `backend.hcl.example` |
| `terraform.tfvars` | Terraform's variables (AWS only) | `terraform/terraform.tfvars.example` |

The repo carries tokens (`SITE_REGISTRY`, `SITE_DB_HOST`, …) where your values go; every `make` target that renders
k8s, compose or kind-compose replaces them from `site.env` and stops with "site.env is missing: …" if one is not
set, so a placeholder never reaches the cluster.

Some names have defaults: `site.defaults.env` in this repo holds this deployment's namespaces (the login's,
`SITE_LOGIN_NAMESPACE`, and the realm groups', `SITE_LIVE_GROUP`, `SITE_PTR_GROUP`, `SITE_LTR_GROUP`). A key set in
your `site.env` wins; one left out keeps the default. The Makefile, terraform (through `make tf-plan` / `tf-apply`) and
`forever gitops` all read it. So far the login, the website, the admin page, the bots' rights, `rds-init` and the
local cluster follow these names, and so do the realm groups ("Your realms") and the kind-compose projects
("kind-compose").

### Run it on this machine

With no AWS account at all, the whole server runs on a local kind cluster (`kind-compose`, which runs kind-aws's
stand-ins for RDS, S3 and the load balancers; see "kind-compose"). What you need: docker (colima on a Mac), Go,
`kubectl`, `jq`, `yq`, `brew install blairham/tap/kind-compose`, and the game data extracted from your own client
("Game data").

```sh
mkdir -p ~/.config/forever/eks
cp local/site.env.example ~/.config/forever/eks/site.env       # nothing to fill in
cp secrets.env.example ~/.config/forever/eks/secrets.env       # fill in each password (openssl rand -hex 24)
make local-up GAME_DATA=<your extracted data folder>           # makes your certificates the first time
```

The website is then on <http://127.0.0.1:8088>: sign up there. Players need a launcher built for your server: in a fork
of ForeverLauncher, set `FOREVER_CA_CERT` to your `certs/ca/forever_root_ca.crt`, `FOREVER_SERVER_ADDRESS` to
`127.0.0.1` and `FOREVER_WEBSITE` to `http://127.0.0.1:8088` (ForeverLauncher's README, "Publish the launcher for your
server"). To have the local website offer it, set `SITE_LAUNCHER_REPO` and `SITE_LAUNCHER_TAG` in your `site.env`. The game data, certificates and databases stay between runs: `make local-down` stops the server,
`make local-delete` removes everything.

### Run it on AWS

The same server on EKS in your own AWS account: `terraform/` builds the cluster, RDS, the data bucket and the
addresses, and the `make` targets deploy onto it. It costs a few hundred dollars a month, more with bigger nodes, and
the bots' GPU node adds about $0.80 an hour unless you leave it out (`gpu_node_count = 0`; `terraform/README.md`,
"Rough monthly cost" and "Node sizing"). Decide that before the first apply.
What you need besides the local list: an AWS CLI profile with admin rights in the account, Terraform 1.10 or later,
and `gh`.

1. **Your site.** A private repo of its own ("Keeping your site in a private repo") or a folder; copy
   `site.env.example`, `secrets.env.example`, `backend.hcl.example` and `terraform/terraform.tfvars.example` into it
   (as `site.env`, `secrets.env`, `backend.hcl`, `terraform.tfvars`). Fill in `secrets.env` (each password
   `openssl rand -hex 24`, `WEB_ORIGIN_SECRET` `openssl rand -hex 32`), `AWS_PROFILE` and `AWS_REGION` in `site.env`,
   and `aws_profile` in `terraform.tfvars`. Set `SITE_DIR` (and `SECRETS`, if `secrets.env` is elsewhere) on the
   command line or in `~/.config/forever/forever.mk`.
2. **Terraform's state bucket**, by hand once (versioned, private), named in `backend.hcl`. Read
   `terraform/README.md`, "Before the first apply", then:
   ```sh
   make tf-init && make tf-plan && make tf-apply       # ~20 min
   $(cd terraform && terraform output -raw kubeconfig_command)
   ```
3. **`site.env` from `terraform output`** (`terraform/README.md`, "Bring-up", has which output goes where). Each realm
   group's own address (`SITE_<GROUP>_ADDRESS`, `SITE_WOW_FOREVER_LIVE_ADDRESS` for the example realm list) is its
   load balancer's name, which AWS gives only once it exists: put `pending` for now (step 7). Without
   `enable_https_edge` there is no `website_https_url`: the website is at its Ingress's address
   (`kubectl --context forever get ingress -A` after step 7), which `SITE_WEBSITE_URL` only records.
4. **Your realm list** (`cp -R realms <site>/realms`, "Your realms"): names, rates, bots. Without it the example is used.
5. **The login's namespace and Secrets** (the namespace is `SITE_LOGIN_NAMESPACE`, `wow-forever-login` by default):
   ```sh
   ns=wow-forever-login; k="kubectl --context forever -n $ns"; set -a; . <site>/secrets.env; set +a
   kubectl --context forever create namespace $ns
   $k create secret generic forever-secrets --from-literal=DB_PASSWORD="$DB_PASSWORD"
   $k create secret generic forever-web-secrets --from-literal=SOAP_PASSWORD="$SOAP_PASSWORD"
   $k create secret generic rds-admin --from-literal=password="$RDS_ADMIN_PASSWORD"
   make web-origin-secret                              # CLIENT_IP_SECRET, which CloudFront sends too
   make certs certs-secret                             # your CA and the login's certificate ("Certificates")
   make render && kubectl --context forever apply -f build/rds-init.yaml   # the databases and the trinity user
   $k wait --for=condition=complete job/rds-init --timeout=300s
   ```
6. **The game data** ("Game data"): `make data-upload GAME_DATA=<folder>`.
7. **Deploy:** `make diff`, then `make apply` (the login, the bots, every realm group and realm, the website). Then
   `make secrets-copy` (the realms' database password into their groups' namespaces) and
   `make realm-jobs REALM=<group>` for each group (its game data onto its volume). Once a group's load balancer is up,
   put its name in `site.env` and apply the group's realms again:
   ```sh
   kubectl --context forever -n <group> get svc game -o jsonpath='{.status.loadBalancer.ingress[0].hostname}'
   make realm-apply REALM=<group>/<ruleset>            # each realm of the group
   ```
8. **Your launcher**: a fork of ForeverLauncher with `FOREVER_CA_CERT` (your `certs/ca/forever_root_ca.crt`),
   `FOREVER_SERVER_ADDRESS` (`SITE_PUBLIC_ADDRESS`) and `FOREVER_WEBSITE` (`SITE_WEBSITE_URL`), released from its
   Actions (its README, "Publish the launcher for your server"). Set `SITE_LAUNCHER_REPO` to the fork and
   `SITE_LAUNCHER_TAG` to the release in `site.env`, then `make web-diff` and `make web-apply`.
9. **Sign up** on the website, and play. To run deploys from git instead of your machine from then on, see "Deploying
   with Argo CD and Kargo".

### Certificates

The launcher logs in over TLS to the login server (bnetserver), and checks its certificate against a root CA it is
built with. `make certs` (`forever certs`) makes yours in your site's `certs/`: the root CA, restricted to
`*.actual.battle.net`, and the login server's certificate, signed by it, for 395 days (Apple refuses more than 398).
`make local-up` runs it when your site has none. Keep `certs/` out of git like `secrets.env`: the keys in it are what
let a server pass for yours.

On AWS, `make certs-secret` puts them in the login's namespace (`forever-certs`). To renew the server certificate before
it ends, `make certs RENEW=1`, `make certs-secret`, then `kubectl rollout restart deploy/bnetserver` in the login's
namespace. The CA is kept, so the launchers players have keep working; a new CA would mean a new launcher for all of
them.

### Game data

The world servers need the maps and client data extracted from your own client: the folder holding `dbc/`, `maps/`,
`vmaps/` and `mmaps/`, made with the server's extractor (ForeverCore's `docker/README.md`: `docker compose run --rm extractor`). It is never in git or in an image.

- **This machine:** `make local-up GAME_DATA=<folder>` puts it in the local S3 stand-in, from which each realm group's
  `game-data-sync` copies it, as on AWS. Once given, the next `local-up` needs it again only if the cluster was deleted.
- **AWS:** `make data-upload GAME_DATA=<folder>` puts it in your bucket (`SITE_DATA_BUCKET`, `data/`); then
  `make realm-jobs REALM=<group>` copies it onto each realm group's volume. A local cluster of a site with an AWS
  profile reads it from the bucket instead.

### Your realms

Your realm list is yours too: `realms/<group>/<ruleset>/` in your site folder (`realm.env`, `overrides/`,
`versions.env`). Every `make` target, `forever realms`, `forever gitops` and `forever realm` read it from there, and
the realm commands (`forever realm add`, `remove`, `make realm-pull`) change it there. When your site has no
`realms/`, this repo's `realms/` is used: an example with one group named with the defaults (`wow-forever-live`) and
one realm, and an off example realm group per upstream flavor. `forever realm add` and `remove` never change the example. To start your own list,
copy it into your site (`cp -R realms <site>/realms`) and change it there (`realms/README.md`).

A realm's server build is its `versions.env`: `WORLDSERVER_TAG` and `WORLDSERVER_INIT_TAG` (the world server,
`forever-worldserver`, ForeverCore's release tags) and `BOT_BRIDGE_TAG` (the bot bridge, `forever-bot-bridge`, BotBridge's
own releases, which need not match the world server's). This repo's `versions.env` says where a site starts:
`LIVE_SERVER_TAG`, a final release, which the example realm's world server carries (a test keeps them equal), and
`PTR_SERVER_TAG`, for a test realm group (a name ending in `-ptr`). The login server, shared by live and the PTR, is
`BNETSERVER_TAG` in `flavors/forever/versions.env` (`forever-bnetserver`, ForeverBnetServer's own releases). Your realm
files are yours and win; with Argo CD and Kargo, Kargo moves your realms' world servers after that, in your site's
`gitops/apps/`. `make gitops` warns when a realm's `WORLDSERVER_TAG` differs from what Kargo deployed, since `make realm-diff`,
kind-compose and Forever Control still read the file: set it to the deployed version.

The kustomizations a realm needs are written from the list, never by hand: into `build/bases/` by `make realms`, which
every render, diff and apply runs first, and into your site repo's `gitops/bases/` by `make gitops`.

### Keeping your site in a private repo

Your site can live in a git repository of its own instead of a home folder: one place to change it, a history of every
change, and the only way Argo CD can read it (see "Deploying with Argo CD and Kargo"). Make it **private**, because it names
your account, registry and addresses, and keep `secrets.env` out of it:

```sh
gh repo create <you>/<Name>Site --private
git clone git@github.com:<you>/<Name>Site.git && cd <Name>Site
cp ~/.config/forever/eks/{site.env,terraform.tfvars,backend.hcl} .
printf 'secrets.env\n*.secret.env\n*.tfstate*\ncerts/\n' > .gitignore
git add -A && git commit -m "site settings" && git push
```

The Makefile takes it with `SITE_DIR`, and the passwords from where they were: `make diff SITE_DIR=~/<path>/<Name>Site
SECRETS=~/.config/forever/eks/secrets.env`. To make that the default for every checkout and worktree, put it in
`~/.config/forever/forever.mk`, which the Makefile reads first, and move the copies left in `~/.config/forever/eks`
aside, so nothing falls back to them (a stale `terraform.tfvars` there plans to destroy what later changes added):

```make
SITE_DIR := $(HOME)/<path>/<Name>Site
SECRETS  := $(HOME)/.config/forever/eks/secrets.env
```

A password committed by mistake is a password to change; deleting the file does not take it out of the history. The
same goes for a key in `certs/`: a new CA means a new launcher for every player, so keep it out from the start.

## Deploying with Argo CD and Kargo

Instead of `make …-apply` from your machine, the cluster can deploy itself from git:

- **Argo CD** applies what your site repo says. It never syncs on its own: a sync restarts servers, so it happens when a
  promotion asks for one or when you press Sync.
- **Kargo** finds each new world server build (`forever-worldserver`) in your registry and makes it a **freight**. A
  **promotion** commits the freight's version to your site repo and has Argo CD sync the apps it changed. The login
  server (`forever-bnetserver`, `BNETSERVER_TAG`) and the bot bridge (`forever-bot-bridge`, a realm's `BOT_BRIDGE_TAG`)
  have versions of their own: Kargo never moves them; they change with their `versions.env` and `make gitops`.
- **Stages:** `ptr`, the realm groups whose name ends in `-ptr`, runs ForeverCore's release candidates
  (`vX.Y.Z-rc.N`, warehouse `server-rc`) and gets every new one by itself. `live`, every other realm group, runs only
  final versions (`vX.Y.Z`, warehouse `server`), and only when someone promotes one. The login, which live and the PTR
  share, is in no stage. A final version
  is the rc PTR ran, tagged again by ForeverCore's **Promote to live** workflow: the same images under a new tag, so
  its freight is new but its build is not. Without a `-ptr` group there is no `server-rc` warehouse.
- **Forever Control** will be the front end: the freight and the stages, and a promotion to live after checking who is online.

What changes, and who changes it:

| Change | How it goes out |
|---|---|
| A world server build | Kargo: automatic to the PTR, a promotion to live |
| A login server or bot bridge release | `BNETSERVER_TAG` in `flavors/forever/versions.env` (merged here) or a realm's `BOT_BRIDGE_TAG` (your site's realm list), then `make gitops` and commit the site repo; then Sync in Argo CD |
| A realm, its settings, a new realm group | change your site's realm list (`forever realm add`, `remove`, or by hand), then `make gitops` and commit the site repo; then Sync in Argo CD |
| Anything in this repo (the website or launcher version, a kustomization) | merge it here, then `make gitops` and commit the site repo; then Sync in Argo CD |
| A value in `site.env` | the same: `make gitops`, commit, Sync |

`make gitops SITE_DIR=<your site repo>` writes `gitops/` there:

- `gitops/ForeverDeploy`: this repo at a pushed commit (`GITOPS_REF`, default `origin/main`), as a git submodule that Argo
  CD checks out with your site.
- `gitops/bases/`: each realm group and realm as deployed, and the login and bots with the live group's settings,
  written from your realm list ("Your realms"); Argo CD cannot run `forever realms`, so they are committed.
- `gitops/apps/<app>/kustomization.yaml`: one per Argo CD application (the login, the website, the bots, each realm group and
  each realm). Each is a base (`gitops/bases/…`, or this repo's kustomization) plus your `site.env` values. A value is a patch that first checks the
  field still holds its `SITE_*` token, so after a change here a patch that no longer fits fails the sync instead of
  writing to the wrong field. World server versions Kargo has promoted are kept; everything else is written again.
- `gitops/argocd.yaml` and `gitops/kargo.yaml`: the applications and the Kargo project, warehouse and stages.

It then renders every app and compares it with `make render` for the same commit and site (`make gitops-check` does only
that). The game data Job is left out: run it with `make realm-jobs`, as today.

### Turning it on

1. Your site in a private repo (above).
2. `enable_gitops = true` in `terraform.tfvars`, then `make tf-plan` and `make tf-apply` (`terraform/gitops.tf`). It
   puts Argo CD, Kargo and cert-manager on **Fargate**, in namespaces of their own, so they take no room on the game
   nodes. Kargo reads your registry through an IRSA role, as Fargate has no Pod Identity.
3. A GitHub **fine-grained token** for the site repo only, with *Contents: read and write*. Kargo pushes promotions with it
   and Argo CD reads with it. Use HTTPS: Kargo drops SSH URLs in 1.13. Put it in both namespaces:
   ```sh
   url=https://github.com/<you>/<Name>Site.git
   kubectl create namespace forever-releases && kubectl label namespace forever-releases kargo.akuity.io/project=true
   for ns in argocd forever-releases; do kubectl -n $ns create secret generic site-repo --from-literal=type=git \
     --from-literal=url=$url --from-literal=repoURL=$url --from-literal=username=git --from-literal=password=<token>; done
   kubectl -n argocd label secret site-repo argocd.argoproj.io/secret-type=repository
   kubectl -n forever-releases label secret site-repo kargo.akuity.io/cred-type=git
   ```
4. `make gitops SITE_DIR=<your site repo>`, commit and push the site repo, then
   `kubectl apply -f gitops/argocd.yaml -f gitops/kargo.yaml` from it.
5. The hand-made Secrets as before ("Your site"), then Sync in this order: `login`, each realm group (`wow-forever-live`),
   then the realms, the website and the bots. Then `make secrets-copy` and `make realm-jobs REALM=<group>` for the game data.

Things to know:

- A sync puts back what the website's admin pages changed in the cluster (a realm's `worldserver.conf`, the bots' model,
  the news), as `make apply` does. Argo CD shows such an app as out of sync; `make realm-pull` copies the edits into this
  repo first.
- A stopped world server stays stopped through a sync: the apps leave a Deployment's replica count alone.
- The login moves with `live`, so the PTR runs a newer world server against the live login for a while. That is fine
  until a release changes the login database: hold such a release on the PTR until it goes live.
- Nothing has a public address: `kubectl port-forward -n argocd svc/argocd-server 8080:80` and `kubectl port-forward -n kargo
  svc/kargo-api 8081:80` open their web pages. Kargo's admin password is `terraform output -raw kargo_admin_password`.
- The `kargo` CLI: `make kargo-login`, then `tools/bin/kargo …` (for example `tools/bin/kargo get stages --project
  forever-releases`). It keeps this cluster's login in `.kargo/` (git-ignored), apart from any other Kargo's in
  `~/.config/kargo`, and opens its own port-forward to kargo-api (`make kargo-stop` closes it). With direnv, an `.envrc`
  holding `PATH_add tools/bin` makes a plain `kargo` in this folder the same.
- Fargate makes a VM per pod, sized from the pod's requests plus 256Mi and rounded up, so every container states its
  requests; the three together cost tens of dollars a month.

### The admin page

`k8s/admin` is the administrators' web page: realms, who is online, restarts, announcements and promotions
(ForeverLauncher `k8s/README.md`, "Admin page"). Argo CD deploys it as the app `admin`. It has no public address until
there is HTTPS:

```sh
kubectl --context forever -n wow-forever-login port-forward svc/forever-admin 8001   # then http://localhost:8001
```

Changing a realm's settings (rates, bots, chat model) from the page opens a pull request on your site repo:
`make gitops` writes `settings/<group>-<ruleset>/forever-env.yaml` and `overrides.yaml` there, empty until something
is changed, and names them in the realm's overlay. Your realm's own values belong there, not in a fork of this repo.
For the page to open pull requests, create a fine-grained GitHub token for the site repo alone, with **Contents** and
**Pull requests** read and write, and store it:

```sh
kubectl --context forever -n wow-forever-login create secret generic forever-admin-github --from-file=token=<file with the token>
```

Without it the Settings tab shows the settings and changes nothing. After merging, the Releases tab's Sync applies the
change and a restart makes the realm read it.

Signing in needs an account with security level 3 on all realms and an authenticator. Set one up with
`make authenticator EMAIL=<account e-mail>`. The launcher does not support authenticators, so use an account kept for
administration, not the one you play with.

### HTTPS without a domain

Until you have a domain, CloudFront can serve the website and the admin page over HTTPS on its own
`*.cloudfront.net` names (`terraform/edge.tf`). The admin page then gets an internal load balancer that only
CloudFront can reach, so it is on the internet through HTTPS alone. The website's own `http://` address keeps working
for launchers built with it.

1. In your site's `terraform.tfvars`, set `enable_https_edge = true`. Run `make tf-plan`, check it, then `make tf-apply`.
2. Put `terraform output -raw admin_alb_security_group` in `site.env` as `SITE_ADMIN_ALB_SG`, then run `make gitops`,
   merge, apply `gitops/argocd.yaml` and sync the new `admin-edge` application. That makes the internal load balancer.
3. Set `admin_alb_ready = true`, and optionally `admin_allowed_cidrs = ["<your IP>/32"]` so the page answers only you.
   Apply again. `terraform output admin_https_url` and `website_https_url` are the addresses.

CloudFront reaches the website's load balancer over plain HTTP, and the admin page's over AWS's private network. With
a domain, `dns.tf` gives the load balancers certificates of their own and this is no longer needed.

## Everyday use

```sh
make versions                        # every pinned version, one table
make diff                            # what an apply would change (website + every realm), read-only
make web-apply                       # website: image, launcher pin, addons, news (no game impact)
make realm-apply REALM=forever       # a realm; restarting a world server kicks everyone: check who is online
make realm-pull REALM=forever        # copy edits made in the cluster (admin API, Bots tab, news) back here
make login-apply                     # the central login's shared parts (no realm restarts)
make tf-plan                         # infrastructure
```

**A deploy is a commit:** bump a tag in a `versions.env`, `make diff`, `make …-apply`, commit and push. An apply
always puts this repo's state back, so settings edited live (the website's admin API edits `overrides` and
`forever-env`; the launcher's Bots tab sets `BOT_BRIDGE_MODEL`) must be pulled in with `make realm-pull` first.

Secrets stay in `secrets.env` in your site folder (`MYSQL_ROOT_PASSWORD`, `DB_PASSWORD`, `SOAP_PASSWORD`,
`RDS_ADMIN_PASSWORD`, `WEB_ORIGIN_SECRET`); the Makefile reads it for terraform and compose. In the cluster they are the
`forever-secrets`, `forever-web-secrets`, `rds-admin` and `forever-certs` Secrets, created by hand (`forever-certs`
with `make certs-secret`, "Certificates"), except
`forever-web-secrets`' `CLIENT_IP_SECRET`: `make web-origin-secret` copies `WEB_ORIGIN_SECRET` (`openssl rand -hex 32`)
there, and `make tf-apply` gives CloudFront the same value, so the website counts sign-ups per visitor (ForeverLauncher
#54). The website does not start without it.

## Forever Control

`make app` builds and opens a macOS app (Tauri, `app/`) with five pages, for the live cluster or this machine's kind one:

- **Realms:** what runs, which version, who is online; start, stop and restart; add and remove a ruleset (below).
- **Players:** who is on the live realm the website manages; kick, ban, message everyone, and restart with a countdown the
  server itself gives in chat (same version and settings: a deploy or a settings change still needs its own restart).
- **Versions:** what `origin/main` pins for each realm, the login server, the website and the launcher, next to what is
  released. Choosing other releases, newer or older, opens a pull request once their images are in the registry: on your
  site repo for a realm's (its `realms/<group>/<ruleset>/versions.env`, with `gitops/` written again), here for the
  rest. Going back
  does not undo what a newer server changed in the databases.
- **Deploy:** the make targets above. It shows a target's diff, then applies it.
- **Accounts:** find an account and set its level, on every realm or one. Needs a website with `/api/admin/accounts`
  (ForeverLauncher `docs/ADMIN_API.md`).

**Who can use it.** You log in with a Forever account that is an administrator on every realm. The app has the server
confirm that again before every change, and does nothing when the server cannot. That is the app's own door: deploys run `make`
and `kubectl` with your cluster credentials, so those credentials are what protects the cluster, with or without the app.
It reaches the website through a `kubectl port-forward`, never over its public address, which may be plain HTTP.

**What it refuses.** Applying something whose diff you have not been shown, or that changed since; applying to the live
cluster from a checkout with uncommitted changes or not at `origin/main`, or from one with realm groups while the server from
before them still runs (a second one would start on the same databases). When players are online, or nobody can say (the
website knows only the one realm it manages), it asks first.

Its look is the launcher's: `make app-shared` takes the styles and artwork from the release in `LAUNCHER_TAG`. `make app-ca`
puts the login server's public CA certificate in your site folder. `make app-test` runs the tests; `cargo test -- --ignored`
in `app/src-tauri` adds the checks against the real clusters, which only read.

### Adding and removing a ruleset

For the layout with realm groups (`realms/<group>/<ruleset>/`); a new group also needs Terraform and an address, and is
made by hand. The app does each step on **Realms** and **Deploy**; `go run ./cmd/forever realm` is the same thing in a terminal (`docs/cli.md`).

The pull request is on your **site repo** (`SITE_DIR`), since the realm list is yours: in a worktree of it at `origin/main`,
the app runs `forever realm add` or `remove -site=<worktree>`, then `forever gitops write -site=<worktree>`, both with the
ForeverDeploy commit the site already vendors (`gitops/ForeverDeploy`, which the pull request leaves where it is). It
needs `gh` signed in with rights to open pull requests there.

| | Add | Remove |
|---|---|---|
| 1. Pull request | **Add realm**: `forever realm add --type pvp --name "…" GROUP/RULESET`. It chooses the realm id, the port and the database names, and says whether the group's node has room | **Remove**: `forever realm remove GROUP/RULESET` |
| 2. After the merge | Pull your site, then **Create databases**: `forever realm databases --context … GROUP/RULESET` | Pull your site, then deploy the group (closes its port) |
| 3. In the cluster | deploy the group (opens its port), then the realm | **Delete from cluster**: `forever realm retire --context … GROUP/RULESET` (`--dry-run` only says what) |

A new realm is seen by administrators only (`REALM_SECURITY=3`) until you set it to `0`; taking the line out does not open it.
Removing a realm deletes its world server, settings and bot chat data, and **never its databases**: the characters stay. Its id
and database names are not given out again. The first realm of a group cannot be removed, and a group has one realm for each
of the game's ruleset cards (Normal, PvP, Roleplay).

## Releasing a server change

ForeverCore builds and publishes the world server image; ForeverBnetServer the login server's and BotBridge the bot
bridge's, each on its own versions. This repo decides which one a realm runs, on whichever target runs it:
docker-compose, kind-compose or AWS. A world server change reaches the game in two steps, each a merged pull request:

1. **Release it in ForeverCore.** Merge the change into ForeverCore's `release` branch with a Conventional Commit title
   (`feat(bots): …`, `fix(barrens): …`; `pr-title.yml` checks it). release-please keeps one release pull request,
   `chore(release): release X.Y.Z`, up to date with the changelog. Versions are plain semver (`0.1.45`, `0.1.46`, …).
   Merging it tags `vX.Y.Z`, and the release builds and pushes `forever-worldserver:vX.Y.Z` to
   `ghcr.io/forevercoreproject` (about 40 minutes, GitHub's arm64 runner). It deploys nothing. Check the image is there
   before going on: `crane digest $SITE_REGISTRY/forever-worldserver:vX.Y.Z`.
2. **Deploy it here.** On a branch, set `WORLDSERVER_TAG` and `WORLDSERVER_INIT_TAG` in `realms/<realm>/versions.env`
   to `vX.Y.Z`. A login server or bot bridge release moves the same way, on its own versions: `BNETSERVER_TAG` in
   `flavors/forever/versions.env` (a ForeverBnetServer release), `BOT_BRIDGE_TAG` in the realm's `versions.env` (a
   BotBridge release). Every target reads these same files (`versions.env`, the flavor's, the realm's), so the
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
   (`chore(main): release X.Y.Z`). The release's Website image job pushes `forever-web:vX.Y.Z` to `ghcr.io/forevercoreproject`, built from
   the `vX.Y.Z` tag; a version tag is never overwritten.
2. **Deploy it here**, on a branch: set `WEB_TAG` in `versions.env` **and** the `?ref=` in
   `k8s/web/kustomization.yaml` to that same `vX.Y.Z` (the manifests and the image must match).
   `make web-diff` should show the image (plus any manifest change in that release); open and merge the pull request,
   then from `main`: `make web-apply` and `kubectl --context forever -n wow-forever-login rollout status deploy/web`.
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
  ForeverCoreProject/ForeverLauncher, then `make web-diff` (the `LAUNCHER_TAG` env changes) and `make web-apply`. The
  website's downloads and self-update follow it at once. Check with `curl -sI <site>/download/macos`. A site serving
  its own launcher (`SITE_LAUNCHER_REPO`, a fork of ForeverLauncher built with its CA and address) names its release
  in its `site.env` instead, as `SITE_LAUNCHER_TAG`, and `LAUNCHER_TAG` here no longer applies to it.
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
        "url": "https://github.com/ForeverCoreProject/ForeverCore/releases", "date": "2026-12-14",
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
one, so today players see WoW Forever alone. Turn another flavor's game on only when its realm is up (see
`flavors/<flavor>/README.md`, and ForeverCoreProject/ForeverLauncher#68 for what the launcher still needs); then `make web-apply`.

## Central login

Every Forever realm logs players in through **one login**, as Battle.net does: one bnetserver and one auth database
(today the `forever` realm's, on RDS), with each realm's worldserver registering itself in that database's realm list
(`auth.realmlist`). One account works on every realm; the game's realm list shows every realm the account may enter,
and the characters stay with their realm. The live website is the only one: sign-up, the launcher's downloads,
addons and news serve every realm.

- **A realm in this cluster** uses the auth database directly (`DB_HOST`).
- **A realm elsewhere** (none today: the LTR has a login of its own) points only its auth database at the login
  (`AUTH_DB_HOST`, ForeverCore's entrypoint, "Central login") and keeps its characters, world, hotfixes and bots in its
  own database. RDS is private, so it comes in through `login-db-tunnel` (`k8s/login`, `make login-apply`) with a
  `kubectl port-forward` on your own cluster credentials: nothing is exposed outside the cluster. Such a realm applies
  no auth updates (a test build never migrates the live accounts) and runs no bnetserver of its own.
- **A test realm** sets `REALM_SECURITY` (the PTR's realm.env: 3, administrators): the login leaves it out of every other
  account's realm list. The login reads only an account's level for **all** realms (`account_access.RealmID` -1), so an
  administrator of one realm alone does not see it. Its realm list entry points at its own address (127.0.0.1 for the local realm), so only the
  machine that runs it can play on it.
- **Realm ids are unique across the login.** `forever realm` chooses them; the LTR reuses live's (70, 75, 76) only
  because it has a login of its own. Avoid 71–73, which an auth update deletes.
- Bots on a second realm reuse the bot accounts the first realm created (ForeverCore adopts them), with their
  characters on that realm.

Needs a server image with the central login (ForeverCore `AUTH_DB_HOST`, `REALM_SECURITY`); an older image ignores
those settings and runs the local realm against the local auth database, as before.

## Namespaces

With `site.defaults.env`'s names (your `site.env` may choose others, "Your site"):

| Namespace | Holds |
|---|---|
| `wow-forever-login` | the central login: bnetserver, its NLB, the website, `login-db-tunnel` (`k8s/login`, `k8s/web`) |
| `wow-forever-live`, `wow-forever-ptr` | a realm group: its world servers (`world-<ruleset>`), their NLB and the game data (`build/bases/<group>`, from the realm list) |
| `bots` | the bots' chat model (`k8s/bots`) |

The hand-made Secrets (`forever-secrets`, `forever-certs`, `forever-web-secrets`) live in `wow-forever-login`;
`make secrets-copy` puts the realms' one in each realm group.

## The LTR: trying a build on this machine

The local kind cluster (`kind-forever`) runs the **LTR**, a realm group of this machine alone: `wow-forever-ltr` in your
realm list (Normal, PvP and RP, each with `CLUSTER=local`), with its own login and website and its own databases on the
RDS stand-in. It runs through kind-compose (`KC_PROJECT=ltr`) in two pieces: its realms (`compose/project-ltr.yml`, in
the namespace `SITE_LTR_GROUP`) and its own login (`compose/project-ltr-login.yml`, in `SITE_LTR_GROUP-login`). It runs
nowhere else: the remote cluster never renders a `CLUSTER=local` realm. The live group and the PTR are live's alone.

To try a server build before it is released:

```sh
make local-down                                       # if the forever project runs: both use the same ports and databases
make local-up KC_PROJECT=ltr LOCAL_SERVER_TAG=<tag>   # its normal realm; LTR_RULESETS="normal pvp rp" for the others
                                                      # (LOCAL_BNETSERVER_TAG=<tag>: a login server build too)
make kc-ps KC_TARGET=local KC_PROJECT=ltr
```

Sign up on the LTR's website (`http://127.0.0.1:8088`) and play with a launcher built for 127.0.0.1, or with the
released one logged in to live as an administrator, which lists the LTR while it runs. See "kind-compose".

**Deprecated:** applying the kustomize objects to the kind cluster (`make login-apply realm-apply
REALM=wow-forever-ltr/<ruleset> CONTEXT=kind-forever SERVER_TAG=<tag>`, and Forever Control's local cluster). It still
works until it is removed (#98): `make` prints a warning (Forever Control shows it on an apply, not on a
diff). kind-compose is the one way to run the LTR. The remote cluster keeps its kustomize objects, deployed by Argo CD.

## The bots' namespace

`bot-chat` (Ollama on the GPU node, the bots' chat model) serves every realm in the cluster from its own namespace,
`SITE_BOTS_NAMESPACE` (`wow-forever-bots` by default; `k8s/bots`; `make bots-diff`, `make bots-apply`, `make bots-jobs`
to download the model again). A realm's bot-bridge asks it at `http://bot-chat.wow-forever-bots:11434/v1`
(`BOT_BRIDGE_URL` in its `realm.env`, which names the namespace itself: change both together); the `bot-chat` alias in
the login's namespace keeps the older `http://bot-chat:11434/v1` working. The website manages it for the launcher's
Bots tab with `BOTS_NAMESPACE`, set to `SITE_BOTS_NAMESPACE`.

Moving it to another namespace is a sync of the `bots` app: the new Deployment waits for the GPU until the old one is
pruned (the node has one), and the model volume does not move, so run `make bots-jobs` to download the model again.
Then sync `login` (the alias), `web` (`BOTS_NAMESPACE`) and the realms (`BOT_BRIDGE_URL`). Bots use their built-in
lines until the model is back.

## Adding a realm

A realm is a directory `realms/<group>/<ruleset>/` in your site (`realm.env`, `overrides/`, `versions.env`; "Your
realms"). `forever realm add -site=<site>` makes one and `forever realm remove -site=<site>` takes one away, in the site
alone; commit the site repo, then `make gitops`. Its kustomization is written from it by `forever realms`, together
with its group's namespace, game NLB (one port per realm, in `WORLD_PORT` order) and the website's rights there: into
`build/bases/`, which every render, diff and apply writes again first, and into the site's `gitops/bases/` by `make
gitops`. Never edit either by hand. Forever Control's Realms page does all of it in one pull request on the site repo
("Adding and removing a ruleset").

The history below is from the single-realm days; a second realm of the same flavor needed, in this order:

1. **Server support**: done in ForeverCore's image (`docker/README.md`, "Several realms" and "Central login"). A realm
   is configured by `REALM_ID`, `REALM_NAME`, `REALM_TYPE`, `WORLD_PORT`, its own database names (`CHARACTERS_DB`,
   `PLAYERBOT_DB`, optionally `WORLD_DB`/`HOTFIXES_DB`) and `REALM_SECURITY`, and registers itself in the login's
   `auth.realmlist` at start; bnetserver lists it within 10 seconds, without a restart. Create its databases on RDS
   first (the worldserver fills empty ones).
2. **A flavor kustomization** (`k8s/flavors/<flavor>/`): bnetserver and the NLB move out of the first
   realm into it, with the same object names so nothing is recreated.
3. **The realm**: `k8s/realms/<realm>/` (now `build/bases/<group>/<ruleset>/`) with `nameSuffix: -<realm>`, its own `forever-env`/`overrides`, its own world
   port on the NLB, and its own game data volume (the `game-data` claim is ReadWriteOnce).

**Taking a realm away**: stop its worldserver (it reads offline), set `REALM_SECURITY=3` (administrators alone see
it), or, for good, delete its `auth.realmlist` row after stopping it (ForeverCore `docker/README.md`, "Taking a realm
away"). Never reuse a deleted realm's id for another realm while players' characters still sit in its databases.

**Stubs.** A realm with `ENABLED=0` in its `realm.env` is described but never rendered, diffed or applied. The example
realms of the upstream flavors (below) are all stubs.

## Flavors

A **flavor** is one server codebase and its client: `flavors/<flavor>/`, which every realm with `FLAVOR=<flavor>` in its
`realm.env` runs (`forever` when unset). Five are described:

| Flavor | Server | Login | Login ports | Example realm (off) |
|---|---|---|---|---|
| `forever` | ForeverCoreProject/ForeverCore (release tags) | the central bnetserver (`k8s/login`) | 1119, 8081 | `wow-forever-live/normal` (on) |
| `retail` | TrinityCore `master` | its own bnetserver | 1120, 8082 | `wow-retail/normal` |
| `cata-classic` | TrinityCore `cata_classic` | its own bnetserver | 1121, 8083 | `wow-cata-classic/normal` |
| `wotlk-classic` | TrinityCore `wotlk_classic` | its own bnetserver | 1122, 8084 | `wow-wotlk-classic/normal` |
| `wotlk-335` | TrinityCore `3.3.5` | its own authserver | 3724 | `wow-wotlk/normal` |

Each flavor directory has the same three files:

- `deploy.env`: how it is deployed, which `forever realms` reads. `LOGIN=central` (forever: the central login, shared
  by its groups) or `group` (its own login server in each of its realm groups); `LOGIN_SERVER` (`bnetserver` or
  `authserver`) and its ports (`LOGIN_PORT`, `LOGIN_REST_PORT`), none of them Forever's; `DATA_PREFIX`, its game data's
  prefix in the data bucket; `BOTS` (only forever has bots).
- `flavor.env`: the server's settings, merged with each realm's `realm.env` into its `forever-env`: `CLIENT_BUILD`,
  and for an upstream flavor its own `AUTH_DB`, `WORLD_DB` and `HOTFIXES_DB` (3.3.5 has no hotfixes database). A flavor
  never shares another's auth database: the schemas differ, and each logs in on its own.
- `versions.env`: its image's ECR repository (`SERVER_IMAGE`), its login server's image when that is another
  (`LOGIN_IMAGE`: forever's `forever-bnetserver`; an upstream flavor's one image runs both), and its login server's tag
  (`BNETSERVER_TAG`, or `AUTHSERVER_TAG` for 3.3.5).

A realm group runs one flavor (its realms share its game data and, for an upstream flavor, its login server). For an
upstream flavor's group, `forever realms` writes, beside the usual group and realm kustomizations: the login server
(`login.yaml`, settings from the group's first realm) with its ports on the group's own NLB (whose address,
`SITE_<GROUP>_ADDRESS`, is also where the flavor's client logs in), the `game-data-sync` Job reading the flavor's
`DATA_PREFIX`, and world servers from the flavor's image through `k8s/world/upstream`: no bot-bridge, the flavor's
`AUTH_DB` in `realm-keep-online`. It refuses such a realm while its images have no tags. A group's name becomes its
address token, so it takes letters and hyphens only (`SITE_[A-Z_]*`): hence `wow-wotlk` for 3.3.5.

The upstream images are built by ForeverCoreProject/ForeverCore (`docker/upstream/`, workflow **Upstream images**) from
TrinityCore at a pinned commit, into the ECR repositories `trinitycore-<flavor>` that terraform makes with
`enable_<flavor> = true`; `flavor_data_groups` gives a flavor's group read access to its data prefix. Each flavor's
README lists the steps to turn it on: the client (yours), the image, extracting and uploading the game data, the
databases, the realm, and the launcher (ForeverCoreProject/ForeverLauncher#68). kind-compose (`forever compose`) runs forever's
realms only.

## kind-compose

The realms also run as compose services, through [kind-compose](https://github.com/blairham/kind-compose), in
**pieces**: each is a kind-compose project of its own, in a namespace of its own, which comes up, changes and goes down
without touching the others. `KC_PROJECT` names a set of pieces, `PIECE` one of them:

| Project | Pieces (`PIECE=`), in the order they come up | Namespaces on this machine | Targets |
|---|---|---|---|
| `KC_PROJECT=forever`, the default | `live`, `ptr` (each a realm group: `compose/project-<group>.yml`, locally the PTR's normal alone), `login` (`compose/project-login.yml`: bnetserver, keep-online) | the groups' names (`SITE_LIVE_GROUP`, `SITE_PTR_GROUP`), `SITE_LOGIN_NAMESPACE` | `eks` (the remote cluster, namespaces `forever-compose-<piece>`), `local` |
| `KC_PROJECT=ltr` | `ltr` (the LTR group, its normal realm; pvp, rp on request), `login` (its own, `compose/project-ltr-login.yml`) | `SITE_LTR_GROUP`, `SITE_LTR_GROUP-login` | `local` only |
| `KC_PROJECT=bots` | the bots' model (`compose/bots.yml`): `bot-chat` (Ollama, the model store), `llama-gpu` (this Mac's GPU) and `model-pull` | `bots`, as k8s/bots on EKS | `local` only |

Every `kc-*` and `local-*` target runs each piece of the project in turn, or the one `PIECE` names: `make local-up
KC_PROJECT=ltr PIECE=login` restarts the LTR's login alone, `make local-down PIECE=ptr` stops the PTR and leaves live
and the login running. A login starts once the auth database has its updates, which its main group's first realm
applies (live's normal; the LTR's own): its `wait-auth` one-shot waits for that world server to listen, in its own
namespace, since `depends_on` cannot reach another project. The PTR's first realm waits for it the same way. A group's
piece has its own game data (`shared.yml`: the volume and `game-data-sync`) and its own Pod Identity association
(`local/kind-aws.yml`). On this machine the website runs in the login's namespace and manages the main group's first
realm in that group's namespace (`make local-web` also grants the website's Role there).

**The bots' model is its own project.** Every realm group's bot-bridge reaches it in the bots' namespace,
`SITE_BOTS_NAMESPACE` (`bot-chat.wow-forever-bots`, or `llama-gpu.wow-forever-bots` on this machine, `local/local.env`), so it comes up, changes model and goes down
without touching a realm: `make local-up KC_PROJECT=bots`, `make local-down KC_PROJECT=bots`. `make local-up` of a
realm-group project brings it up too, unless `LOCAL_MODEL=0`; `make local-down` of one leaves it running.
`model-pull` puts `BOT_BRIDGE_MODEL` into bot-chat's store, and llama-gpu starts once it has.

**Rulesets.** On this machine the PTR and the LTR run their normal realm alone; their pvp and rp are for testing more
than one realm, and are compose profiles (`ptr-pvp`, `ptr-rp`, `ltr-pvp`, `ltr-rp`) that `PTR_RULESETS` and
`LTR_RULESETS` turn on: `make local-up PTR_RULESETS="normal pvp rp"`, `make local-up KC_PROJECT=ltr LTR_RULESETS="normal
pvp"`. On the remote cluster the PTR runs all three (`PTR_RULESETS` defaults to `normal pvp rp` there). Each list must
include `normal`, which the group's other realms wait for. Live always runs all three. `keep-online` marks only the
realms that run.

So with no remote deployment, `make local-up` runs everything on this machine; with one, `make local-up KC_PROJECT=ltr`
runs the LTR beside it. Both projects publish the same ports on 127.0.0.1 and use the same RDS stand-in's databases,
so run one of them at a time (`make local-down` first).

Every group's piece puts `compose/shared.yml` (game data and its sync) first, and each realm's two services (world
server, bot-bridge) extend `compose/templates.yml`. Nothing about a realm is copied into compose: its settings are its
`realm.env` (`env_file`, rendered with your site's values into `build/env/`), its `worldserver.conf` a config of its
own, and its image tags its `versions.env` (as `<GROUP>_<RULESET>_WORLDSERVER_TAG`, `build/env/realm-tags.env`).
A group's other world servers start once its first one (in `WORLD_PORT` order, `normal` here) is listening, so they
never race it for the shared databases' updates (#53). The compose files are written from your realm list by
`make kc-render` (`forever compose`), so a ruleset added with `forever realm` is in them at the next render. A realm's
services and keys are named for its group less the prefix the groups share and its ruleset (`world-ptr-pvp`,
`PTR_PVP_WORLDSERVER_TAG`). `PTR_RULESETS` and `LTR_RULESETS` still expect the first realm to be named `normal`.

The **eks** target is for `make kc-dry-run` alone: moving the remote deployment from the kustomize objects to compose
is not decided, so `kc-up` and `kc-down` refuse it. Each piece's load balancer is a new one (`forever-compose-<piece>`),
never an address players use. The cut-over notes from the single-realm days are in `docs/kind-compose-cutover.md`.

The **local** target is the same cluster's shape on this machine: `local/kind-aws.yml` describes it for
[kind-aws](https://github.com/blairham/kind-aws) — the node groups, `gp3`, the NLB class, the RDS endpoint, the data
bucket, the ECR registry (only when `SITE_REGISTRY` is ECR), the website's ALB Ingress and game-data-sync's Pod Identity association, each served by a
local stand-in, with your site's values filled in from `site.env` and this machine's addresses from `local/site.env`.
What else differs is in `local/local.env`: the bots' model on this Mac's GPU, and smaller world server reservations, so
six fit the colima VM.

```sh
brew install blairham/tap/kind-compose   # once (0.14.1 or later: brew upgrade kind-compose); it runs kind-aws
make kc-config                       # the project fully resolved (KC_PROJECT=ltr: the LTR's); changes nothing
make local-up                        # cluster, images, objects, game data, databases, kind-compose up, website, the bots' project
make local-up KC_PROJECT=ltr         # the LTR instead
make local-up KC_PROJECT=ltr PIECE=login   # one piece of it: its login (or PIECE=ltr, its realms)
make local-up KC_PROJECT=bots        # the bots' model alone (make local-down KC_PROJECT=bots to stop it)
make kc-ps KC_TARGET=local
make local-down                      # the project's services; the cluster, databases and data stay
make local-delete                    # everything
```

Each project's login has its own accounts: sign up on the local website (`http://127.0.0.1:8088`), and play with a
launcher built for `127.0.0.1` (ForeverLauncher's `FOREVER_SERVER_ADDRESS`, `FOREVER_WEBSITE` and `FOREVER_PROFILE`), or
with the released one logged in to live as an administrator, which also lists the LTR while it runs. The login API is on
127.0.0.1:8081 and also on `LOCAL_LOGIN_PORT` (18081), for a machine where another tool holds 8081 (kind-aws cannot
tell, blairham/kind-aws#11).

`LOCAL_SERVER_TAG=<tag>`, `LOCAL_BNETSERVER_TAG=<tag>` and `LOCAL_WEB_TAG=<tag>` run another world server
(`forever-worldserver`), login server (`forever-bnetserver`) or website image, from the registry or from docker (a
branch's build): the login keeps its pinned `BNETSERVER_TAG` unless `LOCAL_BNETSERVER_TAG` names another, and `LOCAL_MODEL=0` leaves out the bots' model. `local-up` needs no AWS: the game data comes
from `GAME_DATA` ("Game data"), and the certificates from your site's `certs/` ("Certificates"). A site with an AWS
profile reads the game data from its bucket instead, the images from ECR when its registry is ECR, and, when its site
has no `certs/`, `forever-certs` from the remote cluster (`REMOTE_CONTEXT`, `forever`). Every step re-runs safely.

kind-aws is a kind-compose plugin: the root `kind-compose.yml` requires it, `kind-compose.lock` pins its version, and the
Makefile runs it as `kind-compose plugin exec kind-aws --`, which fetches it and checks its signature the first time.
`make kind-compose-version` checks kind-compose and that the lock answers the requirement; to move kind-aws to a newer
release, change the constraint, run `kind-compose update` and commit the lock. kind-aws pulls its own image
(`ghcr.io/blairham/kind-aws`, at the locked version) the first time it needs it, and adds the `kind-forever` context to
your kubeconfig without changing your current one. To run a kind-aws checkout instead: `kind-compose dev link
kind-compose/provider/kind-aws <its build>` (`kind-compose dev unlink` to go back), and build its image there first
(`make image`).

The images reach the cluster as they do on EKS. With a public registry (GHCR) every node pulls them from it directly,
and `local-images` only checks they are there. With ECR, `local-images` copies them, registry to registry, into the
cluster's ECR stand-in, and every node pulls them from it by their ECR names; an image that was never pushed fails to
pull. Either way an image only in docker, a branch's build, is `kind-aws load`ed into every node (`push`ed with ECR).

**Coming from kind-eks.** kind-aws was called kind-eks before its 0.4.0, and `KIND_EKS` / `local/kind-eks.yml` are
now `local/kind-aws.yml` (and `KIND_AWS`, now a command prefix, `kind-compose plugin exec kind-aws --`). A cluster that a kind-eks before 0.4.0 created cannot be managed by kind-aws
(every in-cluster name moved): `make local-delete` (with kind-aws: it also clears kind-eks's containers), then
`make local-up`, then `kind-aws trust` again, since the new cluster has a new CA.

## Infrastructure

`terraform/` is the AWS side: the cluster and its node groups, RDS, the data bucket, the game addresses, the website's
CloudFront edge, the launcher downloads, backups, and, with `enable_gitops`, Argo CD and Kargo. Its README has what
each file creates, the outputs, sizing, cost and teardown. Run it only through `make tf-init`, `make tf-plan` and
`make tf-apply`, which read your site's `backend.hcl`, `terraform.tfvars` and passwords.
