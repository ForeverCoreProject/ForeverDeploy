# Changelog

## [0.5.0](https://github.com/ForeverCoreProject/ForeverDeploy/compare/v0.4.1...v0.5.0) (2026-12-28)


### Added

* **website:** list the WoW Forever addon index in the launcher's Addons tab ([#121](https://github.com/ForeverCoreProject/ForeverDeploy/issues/121)) ([3962a04](https://github.com/ForeverCoreProject/ForeverDeploy/commit/3962a04fec07c1f7543dc164a78bb760cd925592))


### Fixed

* **website:** pass ADDONS_INDEX_URL to the website ([#123](https://github.com/ForeverCoreProject/ForeverDeploy/issues/123)) ([fd9b530](https://github.com/ForeverCoreProject/ForeverDeploy/commit/fd9b5306d7ec298d70f7766468f73b27eb138256))

## [0.4.1](https://github.com/ForeverCoreProject/ForeverDeploy/compare/v0.4.0...v0.4.1) (2026-12-26)


### Fixed

* **login:** the login server at forever-bnetserver v0.1.1 ([#119](https://github.com/ForeverCoreProject/ForeverDeploy/issues/119)) ([ff5321d](https://github.com/ForeverCoreProject/ForeverDeploy/commit/ff5321d6341bb65f5d2f6bc08329adba2aca8585))

## [0.4.0](https://github.com/ForeverCoreProject/ForeverDeploy/compare/v0.3.0...v0.4.0) (2026-12-25)


### ⚠ BREAKING CHANGES

* sites must run forever-worldserver and forever-bnetserver. The next `make gitops` moves the login to BNETSERVER_TAG and every bot bridge to its realm's BOT_BRIDGE_TAG, and the login's Argo CD application loses its Kargo stage.

### Added

* the world server, login server and bot bridge as images with their own versions ([#116](https://github.com/ForeverCoreProject/ForeverDeploy/issues/116)) ([b459ea2](https://github.com/ForeverCoreProject/ForeverDeploy/commit/b459ea2f7c09e21d2f3e0f57b8725d677d391a0d))

## [0.3.0](https://github.com/ForeverCoreProject/ForeverDeploy/compare/v0.2.1...v0.3.0) (2026-12-25)


### Added

* **website:** the website, admin page and launcher at v2.5.0 ([#115](https://github.com/ForeverCoreProject/ForeverDeploy/issues/115)) ([bf77a41](https://github.com/ForeverCoreProject/ForeverDeploy/commit/bf77a415704b4a21942adbcc7206db3d70bd941f))

## [0.2.1](https://github.com/ForeverCoreProject/ForeverDeploy/compare/v0.2.0...v0.2.1) (2026-12-25)


### Fixed

* **local:** forever-certs carries the CA certificate the website mounts ([#113](https://github.com/ForeverCoreProject/ForeverDeploy/issues/113)) ([577bd19](https://github.com/ForeverCoreProject/ForeverDeploy/commit/577bd199d7391e9f7a8a8915d5017d274b0a522f))

## [0.2.0](https://github.com/ForeverCoreProject/ForeverDeploy/compare/v0.1.0...v0.2.0) (2026-12-25)


### ⚠ BREAKING CHANGES

* bot-chat moves namespace. A realm's BOT_BRIDGE_URL names it literally, so a site changes its realm.env files to http://bot-chat.wow-forever-bots:11434/v1 with it. The model volume does not move: run make bots-jobs after syncing the bots app. make bots-move (the one-time move from forever) is gone.
* **local:** the local projects forever and forever-ltr, and their namespaces, are gone; the LTR now runs in wow-forever-ltr and wow-forever-ltr-login (its game data syncs again there).

### Added

* **gitops:** PTR takes release candidates and live final versions ([#101](https://github.com/ForeverCoreProject/ForeverDeploy/issues/101)) ([e2fa30f](https://github.com/ForeverCoreProject/ForeverDeploy/commit/e2fa30f9d90bceca29d4de6cf90e8821055b0aeb))
* **local:** run the server on a local cluster with no AWS account ([#102](https://github.com/ForeverCoreProject/ForeverDeploy/issues/102)) ([1d8f594](https://github.com/ForeverCoreProject/ForeverDeploy/commit/1d8f594d92457e8310f7c9bca8eac602c05157d3))
* **local:** the bots' model as a kind-compose project of its own ([#96](https://github.com/ForeverCoreProject/ForeverDeploy/issues/96)) ([2a67984](https://github.com/ForeverCoreProject/ForeverDeploy/commit/2a6798403d13de96bac162d0223c3340b26788fe))
* **local:** the login and each realm group as kind-compose pieces ([#97](https://github.com/ForeverCoreProject/ForeverDeploy/issues/97)) ([60ea06c](https://github.com/ForeverCoreProject/ForeverDeploy/commit/60ea06cc6f96ec3da9a1cc79f253d4edfd20b4ca))
* **realms:** default live and PTR server tags, and warn when a realm's versions differ from Kargo ([#108](https://github.com/ForeverCoreProject/ForeverDeploy/issues/108)) ([9ca2254](https://github.com/ForeverCoreProject/ForeverDeploy/commit/9ca225433965d315e2b4558480f1fa455ae7378c))
* run the bots' chat model in SITE_BOTS_NAMESPACE (wow-forever-bots) ([#110](https://github.com/ForeverCoreProject/ForeverDeploy/issues/110)) ([d58797a](https://github.com/ForeverCoreProject/ForeverDeploy/commit/d58797ad763ae12f9f918baa5ff4f6d4be57a752))
* **website:** offer ForeverGMPanel v0.3.1 ([#111](https://github.com/ForeverCoreProject/ForeverDeploy/issues/111)) ([9dc4bf6](https://github.com/ForeverCoreProject/ForeverDeploy/commit/9dc4bf6d6a5a0440ce96c54b64181fc39e54ab4d))
* **website:** offer launcher v2.4.0 ([#103](https://github.com/ForeverCoreProject/ForeverDeploy/issues/103)) ([8d04213](https://github.com/ForeverCoreProject/ForeverDeploy/commit/8d0421335049e3ce37dd62c5402b8d6e67c70170))
* **website:** the launcher and patch-notes repositories as site values ([#104](https://github.com/ForeverCoreProject/ForeverDeploy/issues/104)) ([452d740](https://github.com/ForeverCoreProject/ForeverDeploy/commit/452d7409b7399ab1dcecd75cc3c9e50d205742dc))
* **website:** the website and admin page at v2.1.0 ([#93](https://github.com/ForeverCoreProject/ForeverDeploy/issues/93)) ([dd6478f](https://github.com/ForeverCoreProject/ForeverDeploy/commit/dd6478f4881264c4263c547c7db504e342dfe0bd))


### Fixed

* **gitops:** PTR never takes a release candidate older than 0.1.47 ([#107](https://github.com/ForeverCoreProject/ForeverDeploy/issues/107)) ([21ba398](https://github.com/ForeverCoreProject/ForeverDeploy/commit/21ba398e8cedbc7386a3f2af79f1039d4e15723c))
* **local:** run kind-aws as a kind-compose plugin ([#95](https://github.com/ForeverCoreProject/ForeverDeploy/issues/95)) ([0772f57](https://github.com/ForeverCoreProject/ForeverDeploy/commit/0772f574551aaec7e4679cb5855e34b6cf0a9fe7))
* **website:** read server patch notes from ForeverCoreProject/ForeverCore ([#100](https://github.com/ForeverCoreProject/ForeverDeploy/issues/100)) ([feba0b8](https://github.com/ForeverCoreProject/ForeverDeploy/commit/feba0b8a05262af80be23a6ed3212177684a5d0a))

## [0.1.0](https://github.com/ForeverCoreProject/ForeverDeploy/compare/v0.0.0...v0.1.0) (2026-12-22)


### Added

* **website:** settings for the website's Copy to PTR page ([#91](https://github.com/ForeverCoreProject/ForeverDeploy/issues/91)) ([e5172a8](https://github.com/ForeverCoreProject/ForeverDeploy/commit/e5172a8ed8db698c6ba33ca1cbf20ce49f927653))

## 0.0.0 (2026-12-22)


### Added

* **images:** pull the server, bridge and website images from GHCR ([#87](https://github.com/ForeverCoreProject/ForeverDeploy/issues/87)) ([57b57ce](https://github.com/ForeverCoreProject/ForeverDeploy/commit/57b57ceb9ac749fe02e1606ee3d112b7456a3efe))
