# Command reference

<!-- Generated from the commands' own help by `make docs`. Do not edit by hand. -->

```
go run ./cmd/forever <command> [options] [args]
```

Options take one dash or two (`-site`, `--site`). Errors go to standard error and the exit code is 1.

| Command | What it does |
| --- | --- |
| [`authenticator`](#authenticator) | Set up an authenticator on an administrator's account |
| [`gitops`](#gitops) | Write or check a site repo's Argo CD and Kargo files |
| [`gitops check`](#gitops-check) | Render every overlay and compare it with make render |
| [`gitops write`](#gitops-write) | Write the site repo's gitops/ |
| [`realm`](#realm) | Add a ruleset to a realm group, or take one away |
| [`realm add`](#realm-add) | Add a ruleset: write its files |
| [`realm databases`](#realm-databases) | Create a realm's databases, before its first deploy |
| [`realm plan`](#realm-plan) | Say what adding a ruleset would choose |
| [`realm remove`](#realm-remove) | Take a ruleset's files out |
| [`realm retire`](#realm-retire) | Delete what still runs of a removed realm |
| [`realms`](#realms) | Write or check k8s/realms/ from the realm list |
| [`realms check`](#realms-check) | Say whether k8s/realms/ is what write would make |
| [`realms write`](#realms-write) | Write k8s/realms/ from realms/ |

## authenticator

Set up an authenticator on an administrator's account.

```text
Usage: forever authenticator -context=<context> [options] EMAIL

  Sets up an authenticator on an administrator's account, which the admin page
  (k8s/admin) requires. 'make authenticator EMAIL=<account e-mail>' runs it.

  Needs access to the cluster, so a password alone can never add one. It prints
  a key for an authenticator app, asks for the app's code, and only then saves
  the key. It refuses an account that is not an administrator on all realms,
  and one that already has an authenticator. The key goes to the database
  through the website's pod on stdin: it is in no Kubernetes object, no command
  line and no log.

  An account with an authenticator cannot sign in to the launcher: use an
  account kept for administration.

Options:

  -context=<context>
    The cluster. Required.

  -namespace=<namespace>
    The login's namespace, where the website runs. Defaults to
    wow-forever-login.
```

## gitops

Write or check a site repo's Argo CD and Kargo files.

```text
Usage: forever gitops <subcommand> [options]

  Writes what Argo CD and Kargo read into your private site repo (README,
  "Deploying with Argo CD and Kargo"). An overlay is one of this repo's
  kustomizations, from the submodule, plus your values for its SITE_* tokens.
  Each value is a patch that first tests for the token: a patch that no longer
  fits fails the build instead of writing to the wrong field.

Subcommands:

    write    Write the site repo's gitops/
    check    Render every overlay and compare it with make render
```

## gitops check

Render every overlay and compare it with make render.

```text
Usage: forever gitops check -site=<dir>

  Renders every overlay in DIR/gitops/apps/ and compares it with what
  'make render' gives for the same commit and site.env (server versions
  apart), one line each. Exits 1 when any differs. 'make gitops-check' runs it.

Options:

  -site=<dir>
    Your private site repo. Required.
```

## gitops write

Write the site repo's gitops/.

```text
Usage: forever gitops write -site=<dir> [options]

  Writes DIR/gitops/: this repo at a commit (a submodule), an overlay per app,
  the Argo CD applications and the Kargo project. Run it again after a change
  to this repo or to site.env. Server versions already in the overlays are
  kept (Kargo moves those); everything else is written again. 'make gitops'
  runs it, then check.

Options:

  -site=<dir>
    Your private site repo. Required.

  -ref=<commit>
    The commit of this repo to deploy; it must be pushed. Defaults to
    origin/main.
```

## realm

Add a ruleset to a realm group, or take one away.

```text
Usage: forever realm <subcommand> [options] GROUP/RULESET

  Adds a ruleset to a realm group, or takes one away (README, "Adding and
  removing a ruleset"). plan, add and remove work in the checkout: then commit,
  open a pull request and deploy as usual. databases and retire work in a
  cluster. Forever Control runs these same commands.

  plan, add and remove print what they did as one line of JSON. What any of
  them refuses, it says in one sentence on stderr, and exits 1.

Subcommands:

    plan         Say what adding a ruleset would choose
    add          Add a ruleset: write its files
    remove       Take a ruleset's files out
    databases    Before a realm's first deploy: create its databases
    retire       After its removal is merged: delete what still runs
```

## realm add

Add a ruleset: write its files.

```text
Usage: forever realm add -type=<type> -name=<name> [options] GROUP/RULESET

  Plans it, then writes it: realms/GROUP/RULESET/, copied from -from and
  renamed, with its own id, port and databases, and its kustomization and port
  in k8s/realms/ ('forever realms write'). Then commit, open a pull request
  and deploy as usual.

Options:

  -type=<pve|pvp|rp|rppvp>
    Its ruleset. Required. A group shows one realm per ruleset card (Normal,
    PvP, Roleplay).

  -name=<name>
    Its name in the realm list: up to 32 letters, digits, spaces and hyphens.
    Required.

  -from=<ruleset>
    The ruleset of the group whose settings it starts with. Defaults to the
    group's first.

  -open
    For every player at once, not only administrators.

  -context=<context>
    Also say whether this cluster has room for it.
```

## realm databases

Create a realm's databases, before its first deploy.

```text
Usage: forever realm databases -context=<context> [options] GROUP/RULESET

  Creates the databases realms/GROUP/RULESET/realm.env names, with a one-shot
  Job in the login's namespace that has the database's admin secret. Run it
  before the realm's first deploy.

Options:

  -context=<context>
    The cluster. Required.

  -dry-run
    Only say what it would do: the cluster checks it, and nothing changes.
```

## realm plan

Say what adding a ruleset would choose.

```text
Usage: forever realm plan -type=<type> -name=<name> [options] GROUP/RULESET

  Says, as JSON, what adding GROUP/RULESET would choose: its realm id and port
  (never one a removed realm had: its characters are still in its databases),
  its database names, and, with -context, whether the group's node has room.
  Changes nothing.

Options:

  -type=<pve|pvp|rp|rppvp>
    Its ruleset. Required. A group shows one realm per ruleset card (Normal,
    PvP, Roleplay).

  -name=<name>
    Its name in the realm list: up to 32 letters, digits, spaces and hyphens.
    Required.

  -from=<ruleset>
    The ruleset of the group whose settings it starts with. Defaults to the
    group's first.

  -open
    For every player at once, not only administrators.

  -context=<context>
    Also say whether this cluster has room for it.
```

## realm remove

Take a ruleset's files out.

```text
Usage: forever realm remove GROUP/RULESET

  Takes realms/GROUP/RULESET/ out, and its kustomization and port. It refuses
  the first realm (it keeps the accounts database up to date), a group's last,
  and the realm a group is named after. It stops nothing: after the merge,
  deploy the group, then 'forever realm retire'.
```

## realm retire

Delete what still runs of a removed realm.

```text
Usage: forever realm retire -context=<context> [options] GROUP/RULESET

  After the realm's removal is merged: stops its world server, takes it off the
  realm list, and deletes what still runs of it. Its databases, with the
  characters, stay.

Options:

  -context=<context>
    The cluster. Required.

  -dry-run
    Only say what it would do: the cluster checks it, and nothing changes.
```

## realms

Write or check k8s/realms/ from the realm list.

```text
Usage: forever realms <subcommand> [options]

  Each realm group's and each realm's kustomization (k8s/realms/) follows from
  the realm list (realms/): its group (the namespace) and ruleset from its
  directory, its world port from WORLD_PORT, and its name and id (for the
  comment) from REALM_NAME and REALM_ID. A group's game load balancer has one
  port per realm, in WORLD_PORT order. Stubs (ENABLED=0, or a realm.env not two
  levels down) get nothing. 'forever realm add' and 'remove' run write.

Subcommands:

    write    Write k8s/realms/ from realms/
    check    Say whether k8s/realms/ is what write would make
```

## realms check

Say whether k8s/realms/ is what write would make.

```text
Usage: forever realms check [options]

  Prints one line for each file write would write or remove, and exits 1 when
  there is any. 'make realms-check' runs it before every render, diff and
  apply, so a stale kustomization never reaches the cluster.

Options:

  -realms=<dir>
    The realm list. Defaults to the checkout's realms/.

  -out=<dir>
    Where the kustomizations go. Defaults to the checkout's k8s/realms/.
```

## realms write

Write k8s/realms/ from realms/.

```text
Usage: forever realms write [options]

  Writes OUT/<group>/ and OUT/<group>/<ruleset>/ for every realm in
  REALMS/<group>/<ruleset>/realm.env, and removes what no realm needs. A file
  that is already right is left alone. 'make realms' runs it.

Options:

  -realms=<dir>
    The realm list. Defaults to the checkout's realms/.

  -out=<dir>
    Where the kustomizations go. Defaults to the checkout's k8s/realms/.
```
