# AGENTS.md — ForeverDeploy

The deployment of the Forever realms: which build of every component runs, with which settings, in which cluster.
README.md has the layout and the everyday commands; this file is the rules for changing it.

## Rules

- **This repo is the source of truth for what runs.** Never `kubectl set image`, `kubectl edit` or `kubectl apply`
  something that is not committed here: change the file, `make diff`, apply, commit and push. A hand change is
  reverted by the next apply.
- **Pull before you apply.** The website's admin API edits `overrides` and `forever-env`, and the launcher's Bots tab
  sets `BOT_BRIDGE_MODEL`, in the cluster. `make realm-pull REALM=<realm>` brings those edits into the repo; review
  them with `git diff` and commit them before any realm apply.
- **Read `make diff` before every apply.** Only the changes you meant should be there. A change to a world server's
  pod template (any image tag, env, resources) restarts it and **kicks every player on that realm**: check who is
  online first (bots on this realm have low account ids, so filter by character, not by account), and do it only
  when the maintainer has said to.
- **Jobs are one-shots.** The realm render includes `game-data-sync` and `bot-chat-pull`, but `make realm-apply`
  leaves them out; `make realm-jobs JOB=<name>` re-runs one deliberately (re-running game-data-sync re-copies the game
  data from S3).
- **`realms/`, `website/` and `shared/` are served byte for byte** (they become ConfigMaps). Editors and hooks must not
  add or strip a final newline there; the pre-commit fixers skip them. The same holds for the site repo's `realms/`.
- **The realm list is the site's** (README, "Your realms"). This repo's `realms/` is an example, used only when the site
  has none: never add a deployment's realm to it. The realm kustomizations are generated (`build/bases/`, the site's
  `gitops/bases/`) and never committed here; so are the kind-compose pieces (`compose/project-*.yml`,
  `forever compose`). Forever Control changes the realm list, and a realm's versions, with pull requests on the site repo.
- **Env files take no inline comments.** `KEY=value  # note` makes the comment part of the value. Comments go on their
  own line.
- **Nothing account-specific enters this repo — it is public.** Secrets live in the site folder's `secrets.env` and
  the cluster's Secrets; the AWS account id and registry, database host, realm address, Elastic IP allocations,
  bucket names, AWS profile and organization details live in the site folder's `site.env` (README, "Your site"). In
  the repo, write a `SITE_*` token (and add its key to `site.env.example`) wherever such a value is needed. Before
  every commit, `git grep` for the account id and the other site values must find nothing.
- **Forever Control (`app/`) enforces its rules in Rust** (`app/src-tauri/src/lib.rs`): every command but logging in starts
  with `admin(...)`, `To::Change` for anything that changes something. What a page hides is never the protection. Server text
  becomes text nodes, never `innerHTML`.
- **The checkout's tools are Go, and only Go**: one command, `forever` (`cmd/forever`, `command/`, `internal/`;
  `docs/cli.md`), which the Makefile and Forever Control run. No Python: what a container must work out goes in
  POSIX shell. `make docs` after changing a command's help.
- **The LTR runs through kind-compose only** (`make local-up KC_PROJECT=ltr LOCAL_SERVER_TAG=<tag>`). The kustomize
  targets with `CONTEXT=kind-forever` (and `SERVER_TAG`) are deprecated: don't suggest them or build on them.
- **No kind-compose cut-over** (`kcompose up` against the live cluster) without the maintainer's go-ahead on the day.
  `make kc-dry-run` is always safe.
- **Terraform** runs only through `make tf-plan` / `make tf-apply` (they load the RDS password; a plan without it
  wants to clear the password). The AWS organization restricts instance types to an allowlist: arm64
  Graviton, plus the GPU types g6.xlarge, g6.2xlarge and g5.2xlarge for bot chat.

## Where things are built

| Component | Built by | Pinned here |
|---|---|---|
| world server image (`forever-worldserver`) | ForeverCoreProject/ForeverCore (release tags, `images.yml`); Kargo moves it | the site's `realms/*/*/versions.env` (`WORLDSERVER_TAG`, `WORLDSERVER_INIT_TAG`); where a site starts: `LIVE_SERVER_TAG` / `PTR_SERVER_TAG` in `versions.env` (the example realm equals `LIVE_SERVER_TAG`, `TestServerDefaultsInStep`) |
| login server image (`forever-bnetserver`) | ForeverCoreProject/ForeverBnetServer (its own releases, from `v0.1.0`); in no Kargo stage, shared by live and PTR | `BNETSERVER_TAG` (and `LOGIN_IMAGE`) in `flavors/forever/versions.env` (a final release, `TestServerDefaultsInStep`) |
| bot bridge image (`forever-bot-bridge`) | ForeverCoreProject/BotBridge (its own releases, from `v1.0.0`; the `v0.1.x` tags were ForeverCore's); not Kargo's | each realm's `BOT_BRIDGE_TAG` in the site's `realms/*/*/versions.env` (need not match the world server's) |
| an upstream flavor's image (`trinitycore-<flavor>`: world server, its bnetserver or authserver) | ForeverCoreProject/ForeverCore (`docker/upstream/`, workflow "Upstream images", TrinityCore at the commit `docker/upstream/flavors/<flavor>.env` pins) | `flavors/<flavor>/versions.env` and its realms' `versions.env` |
| website image | ForeverCoreProject/ForeverLauncher (`web-image.yml`, `forever-web:vX.Y.Z` on each release) | `WEB_TAG`, and the `k8s/web` remote ref (move together, both `vX.Y.Z`) |
| desktop launcher | ForeverCoreProject/ForeverLauncher (release-please) | `LAUNCHER_TAG` (a site's `SITE_LAUNCHER_REPO` / `SITE_LAUNCHER_TAG` override it) |
| addons | ForeverGMPanel, Passport, ForeverBinds, Sellswords, ForeverBotsAddon, ForeverBotsPanel, ForeverDots, ForeverCombatNameplates | `website/sources.json` `"tag"` |

## Commits and PRs

The shared agreements in the parent `AGENTS.md` apply: work on a branch in a sibling worktree, squash-merge PRs, no
AI-attribution trailers, signed commits. A PR that changes what runs says in its body what `make diff` showed.

- **PR titles and commit subjects are [Conventional Commits](https://www.conventionalcommits.org/en/v1.0.0/)**:
  `type(scope): summary`, with `type` one of `feat fix perf revert docs ci build refactor test chore style` and an
  optional scope (`website`, `realms`, `flavors`, `terraform`, `gitops`, …); `!` after it marks a breaking change. A
  squash merge makes the title the commit subject on `main`, and the **PR title** check
  (`.github/workflows/pr-title.yml`) fails one that is not. "Accept client build 71542" is
  `fix(flavors): accept client build 71542`.
- **PR bodies follow `.github/PULL_REQUEST_TEMPLATE.md`**: *What this changes*, *Why*, *How it was verified*, then
  `Closes #N`.
- This checkout lives under `ForeverCoreProject/`, outside the `blairham/` tree, so the parent `AGENTS.md` (`~/Developer/github.com/blairham/AGENTS.md`) is **not**
  loaded here automatically: read it.

## Release

- **Releasing is release-please's.** Every push to `main` updates one standing pull request, `chore(main): release
  X.Y.Z`, with the bump and the CHANGELOG.md section worked out from the Conventional Commit subjects since the last
  release. **Merging it is the release, and only the maintainer merges it**: release-please tags `vX.Y.Z` and creates
  the GitHub release with those notes; nothing is built or attached. A site vendors a release's tag under its
  `gitops/ForeverDeploy`. The first release is `v0.0.0` (`initial-version`), and the history before release-please was
  set up (`bootstrap-sha`) is not in any changelog.
- In a release, `feat` is a minor bump while below 1.0, `fix` a patch and `!` breaking; `docs`/`ci`/`build`/`refactor`/
  `test`/`chore`/`style` are left out of the changelog. A commit that reached `main` with another subject can be named for
  release-please by a `BEGIN_COMMIT_OVERRIDE` … `END_COMMIT_OVERRIDE` block in its merged PR's body (messages
  separated by a blank line; never write the opening marker anywhere else in a body).
- Release-please runs as the organization's release GitHub App: `RELEASE_APP_CLIENT_ID` (variable) and
  `RELEASE_APP_PRIVATE_KEY` (secret), both organization-wide, so its pull request triggers the checks.

## Verifying a change

`make diff` against the live cluster is the test. Before trusting an empty diff, prove it can fire: change one value
(a tag, a line of news), see it in the diff, and put it back.
