# An example realm list

This is not a server's realm list: it is a template. Your realms live in your **site** (README, "Your realms"), in
`realms/` beside your `site.env`, and this repo reads them from there. Only when your site has no `realms/` does it
fall back to this one, so that a fresh fork renders something.

| Path | What it is |
|---|---|
| `wow-forever-live/normal/` | One realm group with one realm, named with `site.defaults.env`'s live group (`SITE_LIVE_GROUP`): `realm.env`, `overrides/` and `versions.env` |
| `wow-retail/`, `wow-cata-classic/`, `wow-wotlk-classic/`, `wow-wotlk/` | One off example realm group per upstream flavor (`ENABLED=0`): described, never rendered or applied until turned on (`flavors/<flavor>/README.md`) |

To start your own:

```sh
cp -R realms <your site>/realms
```

Then make each realm yours in the copy: rename the group if your `site.env` sets `SITE_LIVE_GROUP`, and set the realm's
name, id and port in its `realm.env`. Add rulesets with `forever realm add -site=<your site>` rather than by hand: it
chooses the realm id, the port and the database names. A group's first realm (lowest `WORLD_PORT`) gives the login and
the bots their settings.

The files here are served byte for byte (they become ConfigMaps), as yours are: keep their final newlines.
