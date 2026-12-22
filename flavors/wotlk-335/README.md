# Flavor: wotlk-335

Wrath of the Lich King 3.3.5a, from upstream TrinityCore's `3.3.5` branch, beside the `forever` flavor. It is described here but not
live: its example realm, `realms/wow-wotlk/normal` (copy it into your site's realm list to use it), is `ENABLED=0`, so
`make render`, `diff` and `apply` skip it.

| File | What it says |
|---|---|
| `deploy.env` | How it is deployed: its own `authserver` in each of its realm groups, its ports, the bucket prefix of its game data, no bots |
| `flavor.env` | The server's settings for every realm of the flavor: `CLIENT_BUILD`, and its own `AUTH_DB`, `WORLD_DB` |
| `versions.env` | Its image's ECR repository (`SERVER_IMAGE=trinitycore-wotlk-335`) and its login server's tag (`AUTHSERVER_TAG`) |

To make it live, in order:

1. **The client.** A Wrath of the Lich King 3.3.5a client of the build in `flavor.env` (`CLIENT_BUILD`), which you must already have. It has no Battle.net login: the client finds `authserver` through its `realmlist.wtf` (`set realmlist <address>`, port 3724), and accounts are `account create`, not `bnetaccount`.
2. **The image.** `enable_wotlk_335 = true` in your site's `terraform.tfvars`, `make tf-plan` (it adds the ECR repository
   `trinitycore-wotlk-335` and lets the push role write to it), `make tf-apply`. Then ForeverCoreProject/ForeverCore's workflow **Upstream
   images** with flavor `wotlk-335` builds TrinityCore at the commit `docker/upstream/flavors/wotlk-335.env` pins and pushes
   `trinitycore-wotlk-335:<commit>`. Set `AUTHSERVER_TAG` here and `WORLDSERVER_TAG` and `WORLDSERVER_INIT_TAG` in the realm's
   `versions.env` to that tag; until then `forever realms` refuses the realm.
3. **The game data.** Extracted from your client with the image's own extractors, on the machine that has it:
   `docker run --rm -v "<client folder>:/wow:ro" -v "$PWD/data:/opt/trinitycore/data" <image> extract`
   (ForeverCore `docker/upstream/extract.sh`). Upload `data/` to the data bucket under the prefix in `deploy.env`
   (`DATA_PREFIX=data-wotlk-335`), never under `data/`, which is Forever's. Then let the group's `game-data-sync` read it:
   `flavor_data_groups = { "wow-wotlk" = "data-wotlk-335" }` in `terraform.tfvars`, `make tf-plan`, `make tf-apply`.
4. **Its databases and login server.** `forever realm databases -context=<context> -site=<site> wow-wotlk/normal` creates
   the flavor's own databases (`flavor.env`) and the realm's characters on the RDS instance; the world server fills
   them at its first start. Its `authserver` comes with the realm group (`login.yaml` in its kustomization), on the
   group's own NLB.
5. **No bots.** Playerbots are ForeverCore's; upstream TrinityCore has none, so the realm has no bot-bridge and the
   bots' chat model is not used.
6. **The realm.** In your site: copy `realms/wow-wotlk/`, set `SITE_WOW_WOTLK_ADDRESS` in `site.env` to the address of the group's NLB (the
   `game` Service's load balancer, after the first apply), then `ENABLED=1` in its `realm.env`. `make
   secrets-copy` (the database password into the new namespace), `make realm-diff REALM=wow-wotlk` and
   `REALM=wow-wotlk/normal`, apply both, then `make realm-jobs REALM=wow-wotlk` copies the game data. Commit the site, and `make
   gitops` where Argo CD deploys it.
7. **The launcher.** `website/games.json` lists the games the launcher offers. What the launcher needs for this
   flavor's client (its own address and login, accounts on its own auth database) is ForeverCoreProject/ForeverLauncher#68; add
   the entry, `"enabled": true`, only once that is done and the realm is up.
