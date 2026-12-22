# Flavor: wotlk-classic

Wrath of the Lich King Classic, from upstream TrinityCore's `wotlk_classic` branch, beside the `forever` flavor. It is described here but not
live: its example realm, `realms/wow-wotlk-classic/normal` (copy it into your site's realm list to use it), is `ENABLED=0`, so
`make render`, `diff` and `apply` skip it.

Upstream's `wotlk_classic` has had no commit since 2025-07-02, and its sources name the same TDB release series as
`cata_classic` (`TDB_full_world_442.25051`): treat it as the least maintained of the four.

| File | What it says |
|---|---|
| `deploy.env` | How it is deployed: its own `bnetserver` in each of its realm groups, its ports, the bucket prefix of its game data, no bots |
| `flavor.env` | The server's settings for every realm of the flavor: `CLIENT_BUILD`, and its own `AUTH_DB`, `WORLD_DB`, `HOTFIXES_DB` |
| `versions.env` | Its image's ECR repository (`SERVER_IMAGE=trinitycore-wotlk-classic`) and its login server's tag (`BNETSERVER_TAG`) |

To make it live, in order:

1. **The client.** A Wrath of the Lich King Classic client of the build in `flavor.env` (`CLIENT_BUILD`), which you must already have. Blizzard's Classic progression has moved on, so check that a client of this build still runs.
2. **The image.** `enable_wotlk_classic = true` in your site's `terraform.tfvars`, `make tf-plan` (it adds the ECR repository
   `trinitycore-wotlk-classic` and lets the push role write to it), `make tf-apply`. Then ForeverCoreProject/ForeverCore's workflow **Upstream
   images** with flavor `wotlk-classic` builds TrinityCore at the commit `docker/upstream/flavors/wotlk-classic.env` pins and pushes
   `trinitycore-wotlk-classic:<commit>`. Set `BNETSERVER_TAG` here and `WORLDSERVER_TAG` and `WORLDSERVER_INIT_TAG` in the realm's
   `versions.env` to that tag; until then `forever realms` refuses the realm.
3. **The game data.** Extracted from your client with the image's own extractors, on the machine that has it:
   `docker run --rm -v "<client folder>:/wow:ro" -v "$PWD/data:/opt/trinitycore/data" <image> extract`
   (ForeverCore `docker/upstream/extract.sh`). Upload `data/` to the data bucket under the prefix in `deploy.env`
   (`DATA_PREFIX=data-wotlk-classic`), never under `data/`, which is Forever's. Then let the group's `game-data-sync` read it:
   `flavor_data_groups = { "wow-wotlk-classic" = "data-wotlk-classic" }` in `terraform.tfvars`, `make tf-plan`, `make tf-apply`.
4. **Its databases and login server.** `forever realm databases -context=<context> -site=<site> wow-wotlk-classic/normal` creates
   the flavor's own databases (`flavor.env`) and the realm's characters on the RDS instance; the world server fills
   them at its first start. Its `bnetserver` comes with the realm group (`login.yaml` in its kustomization), on the
   group's own NLB. bnetserver uses the site's own certificate where the group has a copy of the
   login's `forever-certs` Secret (`kubectl get secret forever-certs -n <login namespace> -o json`, stripped of its
   metadata, applied in `wow-wotlk-classic`), else the self-signed one upstream ships; the launcher trusts only the former.
5. **No bots.** Playerbots are ForeverCore's; upstream TrinityCore has none, so the realm has no bot-bridge and the
   bots' chat model is not used.
6. **The realm.** In your site: copy `realms/wow-wotlk-classic/`, set `SITE_WOW_WOTLK_CLASSIC_ADDRESS` in `site.env` to the address of the group's NLB (the
   `game` Service's load balancer, after the first apply), then `ENABLED=1` in its `realm.env`. `make
   secrets-copy` (the database password into the new namespace), `make realm-diff REALM=wow-wotlk-classic` and
   `REALM=wow-wotlk-classic/normal`, apply both, then `make realm-jobs REALM=wow-wotlk-classic` copies the game data. Commit the site, and `make
   gitops` where Argo CD deploys it.
7. **The launcher.** `website/games.json` lists the games the launcher offers. What the launcher needs for this
   flavor's client (its own address and login, accounts on its own auth database) is ForeverCoreProject/ForeverLauncher#68; add
   the entry, `"enabled": true`, only once that is done and the realm is up.
