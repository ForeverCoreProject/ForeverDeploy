# Command reference

<!-- Generated from the commands' own help by `make docs`. Do not edit by hand. -->

```
go run ./cmd/forever <command> [options] [args]
```

Options take one dash or two (`-site`, `--site`). Errors go to standard error and the exit code is 1.

| Command | What it does |
| --- | --- |
| [`authenticator`](#authenticator) | Set up an authenticator on an administrator's account |
| [`certs`](#certs) | Make the login server's certificates and their CA in your site |
| [`compose`](#compose) | Write the kind-compose projects that follow from the realm list |
| [`gitops`](#gitops) | Write or check a site repo's Argo CD and Kargo files |
| [`gitops check`](#gitops-check) | Render every overlay and compare it with make render |
| [`gitops write`](#gitops-write) | Write the site repo's gitops/ |
| [`realm`](#realm) | Add a ruleset to a realm group, or take one away |
| [`realm add`](#realm-add) | Add a ruleset: write its files |
| [`realm databases`](#realm-databases) | Create a realm's databases, before its first deploy |
| [`realm plan`](#realm-plan) | Say what adding a ruleset would choose |
| [`realm remove`](#realm-remove) | Take a ruleset's files out |
| [`realm retire`](#realm-retire) | Delete what still runs of a removed realm |
| [`realms`](#realms) | Write or check the kustomizations that follow from the realm list |
| [`realms check`](#realms-check) | Say whether the kustomizations are what write would make |
| [`realms write`](#realms-write) | Write the kustomizations from the realm list |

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
    SITE_LOGIN_NAMESPACE: your site's (SITE_DIR), else site.defaults.env's.
```

## certs

Make the login server's certificates and their CA in your site.

```text
Usage: forever certs [options]

  Makes your server's own root CA, restricted to *.actual.battle.net, and the
  login server's (bnetserver's) certificate for trinity.actual.battle.net,
  signed by it, in your site folder. 'make certs' runs it, and 'make local-up'
  does when your site has none.

    certs/forever.cert.pem         the forever-certs Secret (make certs-secret)
    certs/forever.key.pem          the forever-certs Secret
    certs/ca/forever_root_ca.crt   the launcher's FOREVER_CA_CERT
    certs/ca/forever_root_ca.key   the CA's key: keep it, never share it

  An existing CA is kept: every launcher is built with it, so a new one means a
  new launcher for every player. An existing server certificate is kept too,
  unless it ends within 30 days or -renew is given. Keep the certs/ folder out
  of git, like secrets.env.

Options:

  -site=<dir>
    Your site folder. Defaults to SITE_DIR, else ~/.config/forever/eks.

  -days=<n>
    The server certificate's lifetime in days. Defaults to 395; at most 398,
    as macOS and the Mac client refuse a longer one.

  -renew
    A new server certificate even when the current one is good.
```

## compose

Write the kind-compose projects that follow from the realm list.

```text
Usage: forever compose [options]

  Writes the kind-compose projects (README, "kind-compose") from your site's
  realm list, one per piece, each deployable on its own: OUT/project-login.yml,
  the login of the live group (SITE_LIVE_GROUP) and the PTR group
  (SITE_PTR_GROUP); OUT/project-<group>.yml for each of them (live's is
  project-live.yml); and, when the realm list has an LTR group
  (SITE_LTR_GROUP), OUT/project-ltr-login.yml, its own login, and its group's
  file. A realm's services, image tag names and profile are named by its key:
  its group less what the groups' names share, a dash, its ruleset (ptr-pvp).
  A group's first realm in WORLD_PORT order starts first; its others wait for
  it. A login and the PTR wait for the auth database's updates (wait-auth:
  live's first realm listening). 'make kc-render' runs it.

Options:

  -site=<dir>
    Your site: its realms/ is the realm list, and its site.env names the live
    group. Defaults to SITE_DIR from the environment; without either, this
    checkout's example realm list and site.defaults.env.

  -realms=<dir>
    The realm list, instead of the site's.

  -out=<dir>
    Where the projects go. Defaults to the checkout's compose/, beside the
    files they extend.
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
  'make render' gives for the same commit and site.env (world server versions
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
  to this repo or to site.env. World server versions already in the overlays
  are kept (Kargo moves those); everything else, the login's and the bot
  bridges' versions too, is written again. 'make gitops' runs it, then check.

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
  removing a ruleset"). plan, add and remove work in your site's realm list
  (-site, or SITE_DIR: its realms/): then commit, open a pull request on the
  site repo, 'make gitops', and deploy as usual. They refuse this checkout's
  example realm list. databases and retire work in a cluster. Forever Control
  runs these same commands.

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

  Plans it, then writes it into your site's realm list: realms/GROUP/RULESET/,
  copied from -from and renamed, with its own id, port and databases. Then it
  writes the kustomizations ('forever realms write', into build/bases/) to see
  that the group and the realm render. Then commit, open a pull request on the
  site repo, 'make gitops', and deploy as usual.

Options:

  -site=<dir>
    Your site: its realms/ is the realm list, and its site.env names the live
    group. Defaults to SITE_DIR from the environment; without either, this
    checkout's example realm list and site.defaults.env.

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

  Creates the databases realms/GROUP/RULESET/realm.env names, and those of
  its flavor's flavor.env (an upstream flavor's own AUTH_DB, WORLD_DB and
  HOTFIXES_DB), with a one-shot Job in the login's namespace that has the
  database's admin secret. Run it before the realm's first deploy.

Options:

  -site=<dir>
    Your site: its realms/ is the realm list, and its site.env names the live
    group. Defaults to SITE_DIR from the environment; without either, this
    checkout's example realm list and site.defaults.env.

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

  -site=<dir>
    Your site: its realms/ is the realm list, and its site.env names the live
    group. Defaults to SITE_DIR from the environment; without either, this
    checkout's example realm list and site.defaults.env.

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
Usage: forever realm remove [options] GROUP/RULESET

  Takes realms/GROUP/RULESET/ out of your site's realm list, and checks that
  its group still renders without it. It refuses the first realm (it keeps the
  accounts database up to date), a group's last, and the realm a group is named
  after. It stops nothing: after the merge and 'make gitops', deploy the group,
  then 'forever realm retire'.

Options:

  -site=<dir>
    Your site: its realms/ is the realm list, and its site.env names the live
    group. Defaults to SITE_DIR from the environment; without either, this
    checkout's example realm list and site.defaults.env.
```

## realm retire

Delete what still runs of a removed realm.

```text
Usage: forever realm retire -context=<context> [options] GROUP/RULESET

  After the realm's removal is merged: stops its world server, takes it off the
  realm list, and deletes what still runs of it. Its databases, with the
  characters, stay.

Options:

  -site=<dir>
    Your site: its realms/ is the realm list, and its site.env names the live
    group. Defaults to SITE_DIR from the environment; without either, this
    checkout's example realm list and site.defaults.env.

  -context=<context>
    The cluster. Required.

  -dry-run
    Only say what it would do: the cluster checks it, and nothing changes.
```

## realms

Write or check the kustomizations that follow from the realm list.

```text
Usage: forever realms <subcommand> [options]

  The realm list is your site's realms/ (README, "Your realms"), or this
  checkout's example realms/ when your site has none. From it follow each realm
  group's and each realm's kustomization: its group (the namespace) and ruleset
  from its directory, its world port from WORLD_PORT, and its name and id (for
  the comment) from REALM_NAME and REALM_ID. A group's game load balancer has
  one port per realm, in WORLD_PORT order. Stubs (ENABLED=0, or a realm.env not
  two levels down) get nothing. So do the login's and the bots', which take the
  settings of the live group's (SITE_LIVE_GROUP's) first realm. The Makefile
  writes them into build/bases/ before every render, diff and apply; 'forever
  gitops write' writes them into the site repo's gitops/bases/.

  A realm runs its FLAVOR (flavors/<flavor>/, forever when unset), and every
  realm of a group the same one. A flavor whose deploy.env says LOGIN=group
  (the upstream TrinityCore flavors) gets its own login server in each of its
  groups, on the group's game load balancer, its own game data prefix, its own
  image and no bots; such a realm is refused until its images have tags.

Subcommands:

    write    Write the kustomizations from the realm list
    check    Say whether they are what write would make
```

## realms check

Say whether the kustomizations are what write would make.

```text
Usage: forever realms check [options]

  Prints one line for each file write would write or remove, and exits 1 when
  there is any.

Options:

  -site=<dir>
    Your site: its realms/ is the realm list, and its site.env names the live
    group. Defaults to SITE_DIR from the environment; without either, this
    checkout's example realm list and site.defaults.env.

  -realms=<dir>
    The realm list, instead of the site's.

  -out=<dir>
    Where the kustomizations go. Defaults to the checkout's build/bases/.
```

## realms write

Write the kustomizations from the realm list.

```text
Usage: forever realms write [options]

  Writes OUT/<group>/ and OUT/<group>/<ruleset>/ for every realm in
  REALMS/<group>/<ruleset>/realm.env, OUT/login/ and OUT/bots/, and removes
  what no realm needs. A file that is already right is left alone. 'make
  realms' runs it, and so does every render, diff and apply.

Options:

  -site=<dir>
    Your site: its realms/ is the realm list, and its site.env names the live
    group. Defaults to SITE_DIR from the environment; without either, this
    checkout's example realm list and site.defaults.env.

  -realms=<dir>
    The realm list, instead of the site's.

  -out=<dir>
    Where the kustomizations go. Defaults to the checkout's build/bases/.
```
