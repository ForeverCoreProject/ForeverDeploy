# Flavor: retail

Retail World of Warcraft, from upstream TrinityCore's `master` branch, beside the `forever` flavor. It is described here but not
live: its example realm, `realms/wow-retail/normal` (copy it into your site's realm list to use it), is `ENABLED=0`, so
`make render`, `diff` and `apply` skip it.

| File | What it says |
|---|---|
| `deploy.env` | How it is deployed: its own `bnetserver` in each of its realm groups, its ports, the bucket prefix of its game data, no bots |
| `flavor.env` | The server's settings for every realm of the flavor: `CLIENT_BUILD`, and its own `AUTH_DB`, `WORLD_DB`, `HOTFIXES_DB` |
| `versions.env` | Its image's ECR repository (`SERVER_IMAGE=trinitycore-retail`) and its login server's tag (`BNETSERVER_TAG`) |

To make it live, in order:

1. **The client.** A Retail World of Warcraft client of the build in `flavor.env` (`CLIENT_BUILD`), which you must already have. `master` follows retail patches, so the build moves with every pin.
2. **The image.** `enable_retail = true` in your site's `terraform.tfvars`, `make tf-plan` (it adds the ECR repository
   `trinitycore-retail` and lets the push role write to it), `make tf-apply`. Then ForeverCoreProject/ForeverCore's workflow **Upstream
   images** with flavor `retail` builds TrinityCore at the commit `docker/upstream/flavors/retail.env` pins and pushes
   `trinitycore-retail:<commit>`. Set `BNETSERVER_TAG` here and `WORLDSERVER_TAG` and `WORLDSERVER_INIT_TAG` in the realm's
   `versions.env` to that tag; until then `forever realms` refuses the realm.
3. **The game data.** Extracted from your client with the image's own extractors, on the machine that has it:
   `docker run --rm -v "<client folder>:/wow:ro" -v "$PWD/data:/opt/trinitycore/data" <image> extract`
   (ForeverCore `docker/upstream/extract.sh`). Upload `data/` to the data bucket under the prefix in `deploy.env`
   (`DATA_PREFIX=data-retail`), never under `data/`, which is Forever's. Then let the group's `game-data-sync` read it:
   `flavor_data_groups = { "wow-retail" = "data-retail" }` in `terraform.tfvars`, `make tf-plan`, `make tf-apply`.
4. **Its databases and login server.** `forever realm databases -context=<context> -site=<site> wow-retail/normal` creates
   the flavor's own databases (`flavor.env`) and the realm's characters on the RDS instance; the world server fills
   them at its first start. Its `bnetserver` comes with the realm group (`login.yaml` in its kustomization), on the
   group's own NLB. bnetserver uses the site's own certificate where the group has a copy of the
   login's `forever-certs` Secret (`kubectl get secret forever-certs -n <login namespace> -o json`, stripped of its
   metadata, applied in `wow-retail`), else the self-signed one upstream ships; the launcher trusts only the former.
5. **No bots.** Playerbots are ForeverCore's; upstream TrinityCore has none, so the realm has no bot-bridge and the
   bots' chat model is not used.
6. **The realm.** In your site: copy `realms/wow-retail/`, set `SITE_WOW_RETAIL_ADDRESS` in `site.env` to the address of the group's NLB (the
   `game` Service's load balancer, after the first apply), then `ENABLED=1` in its `realm.env`. `make
   secrets-copy` (the database password into the new namespace), `make realm-diff REALM=wow-retail` and
   `REALM=wow-retail/normal`, apply both, then `make realm-jobs REALM=wow-retail` copies the game data. Commit the site, and `make
   gitops` where Argo CD deploys it.
7. **The launcher.** `website/games.json` lists the games the launcher offers. What the launcher needs for this
   flavor's client (its own address and login, accounts on its own auth database) is ForeverCoreProject/ForeverLauncher#68; add
   the entry, `"enabled": true`, only once that is done and the realm is up.
