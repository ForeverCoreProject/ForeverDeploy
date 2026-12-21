# Flavor: cata-classic (stub)

TrinityCore's `cata_classic` branch, for the Cataclysm Classic client, beside the `forever` flavor. It is a stub:
it describes the flavor but has no image, no data and no running server. Its only realm, `realms/classic`, is
`ENABLED=0`, so `make diff` and `make apply` skip it.

To make it live, in order:

1. **The client.** A Cataclysm Classic client of the build in `flavor.env` (`CLIENT_BUILD`). Blizzard's Classic
   progression has moved on, so check that the build TrinityCore supports can still be installed.
2. **The image.** TrinityCore `cata_classic` built with a self-contained multi-stage Dockerfile, the same way as
   ForeverCore's `docker/Dockerfile` (arm64, the nodes are Graviton), pushed to ECR `trinitycore-cata-classic`
   (`enable_cata_classic = true` in `terraform/terraform.tfvars` creates the repository). Set `BNETSERVER_TAG` here
   and `WORLDSERVER_TAG` in the realm.
3. **The game data.** Extracted from that client with the image's extractor, uploaded to the data bucket under its
   own prefix (not `data/`, which is Forever's).
4. **Its own databases and login server.** A flavor does not share `auth` with another: the realm needs database
   names of its own on the RDS instance (ForeverDeploy #1: the server image must take them from env) and its own
   bnetserver on ports that do not collide with Forever's 1119/8081 on the `game` NLB (or a second NLB/IP).
5. **No bots.** Playerbots are ForeverCore's; upstream TrinityCore has none, so the realm runs `BOT_BRIDGE=0` and
   needs no bot-chat.
6. **The k8s realm.** the realm kustomization (`build/bases/classic/`), from the forever realm with `nameSuffix: -classic`, its own game-data
   claim and the image above; then `ENABLED=1` in `realms/classic/realm.env`.
7. **The launcher.** `website/games.json` lists the game for the launcher's game picker (ForeverLauncher);
   `"enabled": true` there once the realm is up.
