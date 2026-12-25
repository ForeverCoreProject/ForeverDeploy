# Forever deploy: every flavor, realm, website and launcher version, from this repo.
# Nothing here builds images (ForeverCore and ForeverLauncher do); everything here deploys them.
#
#   make diff            what an apply would change: the login, bots, every realm group and realm, the website
#   make apply           diff, confirm, apply all of it (CONTEXT=kind-forever, deprecated: use make local-up KC_PROJECT=ltr)
#   make realm-diff      one realm (REALM=<live group>/normal by default) or one realm group's shared parts (REALM=<group>)
#   make realm-apply     one realm; a world server restart kicks its players: check who is online first
#   make realm-jobs      a realm group's one-shot Jobs (REALM=<group>: game-data-sync)
#   make realm-pull      copy settings edited in the cluster (admin API, Bots tab, news) back into the repo
#   SERVER_TAG=<tag>     deprecated (CONTEXT=kind-forever only): use make local-up KC_PROJECT=ltr LOCAL_SERVER_TAG=<tag>
#   make certs           your own login certificates and their CA in your site (certs/; RENEW=1: a new server certificate)
#   make certs-secret    forever-certs in the login's namespace from your site's certs/
#   make data-upload     the game data extracted from your client (GAME_DATA=<dir>) into your bucket
#   make secrets-copy    the realms' Secret (forever-secrets) from the login's namespace into each realm namespace
#   make web-origin-secret  secrets.env's WEB_ORIGIN_SECRET into forever-web-secrets (CLIENT_IP_SECRET), as CloudFront sends it
#   make web-diff        the website only
#   make web-apply
#   make login-diff      the central login's shared parts (k8s/login: the way in for realms outside the cluster)
#   make login-apply
#   make bots-diff       the bots' chat model, shared by every realm (k8s/bots, namespace bots)
#   make bots-apply
#   make bots-jobs       re-run bot-chat-pull (downloads the model)
#   make bots-move       one time: bot-chat from the forever namespace to bots
#   make versions        every pinned version in one table
#   make tf-plan         terraform (AWS_PROFILE is set for you; TARGET=<address>: only that resource)
#   make compose-config  the realm as compose services, fully resolved
#   make kc-dry-run      login, live and PTR through kind-compose onto EKS, server-side dry run (KC_TARGET=local: this
#                        machine; KC_PROJECT=ltr: the LTR's project)
#   make kc-config       the same project fully resolved by docker compose
#   make gitops          write what Argo CD and Kargo read into your site repo (SITE_DIR), then check it against make render
#   make gitops-check    only the check
#   make kargo-login     the kargo CLI for this cluster (tools/bin/kargo, config in .kargo/), logged in as the Kargo admin
#   make kargo-stop      close its port-forward to kargo-api
#   make app             Forever Control (app/): realms, deploys and accounts in a window, for server administrators
#   make local-up        everything (login, live, PTR) on an EKS-shaped kind cluster on this machine (local/kind-aws.yml)
#                        KC_PROJECT=ltr: the LTR there instead, beside a remote deployment; LOCAL_SERVER_TAG=<tag>:
#                        try a server build. This is how to test a change before it is released.

SHELL        := /bin/bash
.SHELLFLAGS  := -eu -o pipefail -c
# kind-compose (README, "kind-compose"): KC_PROJECT=forever (the login, live and the PTR), ltr (the LTR, local only) or
# bots (the bots' model, local only);
# KC_TARGET=eks (the remote cluster) or local (this machine's kind cluster, as every local-* target is). A local target
# is CONTEXT=kind-forever, so its site values are this machine's (local/site.env). Set before CONTEXT is first read.
KC_PROJECT   ?= forever
ifeq ($(filter forever ltr bots,$(KC_PROJECT)),)
$(error KC_PROJECT must be forever, ltr or bots, not "$(KC_PROJECT)")
endif
ifneq ($(filter local-%,$(MAKECMDGOALS)),)
KC_TARGET    := local
endif
KC_TARGET    ?= $(if $(filter ltr bots,$(KC_PROJECT)),local,eks)
ifeq ($(KC_PROJECT)-$(KC_TARGET),ltr-eks)
$(error the LTR (KC_PROJECT=ltr) runs on this machine's kind cluster only: KC_TARGET=local)
endif
ifeq ($(KC_PROJECT)-$(KC_TARGET),bots-eks)
$(error KC_PROJECT=bots is this machine's kind cluster only (KC_TARGET=local); on EKS the bots are k8s/bots, make bots-apply)
endif
ifeq ($(KC_TARGET),local)
CONTEXT      := kind-forever
endif
CONTEXT      ?= forever
# Your site: the account-specific values (site.env), the passwords (secrets.env) and terraform's backend and
# variables (backend.hcl, terraform.tfvars), all outside git. Templates: *.example in this repo (README, "Your site").
# ~/.config/forever/forever.mk, if there, says where they are for every checkout and worktree (a site repo:
# SITE_DIR := <its checkout>, SECRETS := ~/.config/forever/eks/secrets.env); SITE_DIR=… on the command line still wins.
-include $(HOME)/.config/forever/forever.mk
SITE_DIR     ?= $(HOME)/.config/forever/eks
SITE         := $(SITE_DIR)/site.env
SECRETS      ?= $(SITE_DIR)/secrets.env
# The names a site may choose (the login's namespace, the realm groups'), this repo's own unless site.env says otherwise
-include site.defaults.env
-include $(SITE)
# The realm list (README, "Your realms"): your site's realms/, or this repo's example (realms/) when your site has none.
# Every realm's settings are read from there; what follows from it (each realm group's, realm's, the login's and the
# bots' kustomization) is written into $(BASES) by `make realms`, which every render, diff and apply runs first.
REALMS_DIR   ?= $(if $(wildcard $(SITE_DIR)/realms/.),$(SITE_DIR)/realms,realms)
BASES        := build/bases
# the login's namespace: bnetserver, the website, the login database tunnel (k8s/login, k8s/web)
NAMESPACE    ?= $(SITE_LOGIN_NAMESPACE)
REALM        ?= $(if $(filter kind-forever,$(CONTEXT)),$(SITE_LTR_GROUP)/normal,$(SITE_LIVE_GROUP)/normal)
FLAVOR       := $(shell sed -n 's/^FLAVOR=//p' $(REALMS_DIR)/$(REALM)/realm.env 2>/dev/null)
# Every SITE_* token in the repo is replaced with its site.env value on the way out (site.defaults.env's for the
# names site.env leaves out); a token left over is an error
SUBST        := sed -f build/site.sed
NO_TOKENS    := { o=$$(cat); if printf '%s' "$$o" | grep -qo 'SITE_[A-Z_]*'; then \
                  echo "site.env is missing: $$(printf '%s' "$$o" | grep -o 'SITE_[A-Z_]*' | sort -u | tr '\n' ' ')" >&2; exit 1; fi; \
                  printf '%s\n' "$$o"; }
KUSTOMIZE    = kubectl kustomize --load-restrictor LoadRestrictionsNone
# SERVER_TAG=<tag>: every world server and bnetserver image at that tag instead of versions.env's, to try a build on
# this machine's kind cluster (CONTEXT=kind-forever only: what runs live is what versions.env says)
SERVER_TAG   ?=
ifneq ($(SERVER_TAG),)
ifneq ($(CONTEXT),kind-forever)
$(error SERVER_TAG is for CONTEXT=kind-forever only; live versions come from versions.env)
endif
endif
# Deprecated: the kustomize targets on this machine's kind cluster. The LTR runs through kind-compose
# (`make local-up KC_PROJECT=ltr LOCAL_SERVER_TAG=<tag>`; README, "The LTR"); these still work until they are removed.
KUSTOMIZE_GOALS := render diff apply realm-diff realm-apply realm-jobs realm-pull secrets-copy web-diff web-apply \
                   login-diff login-apply bots-diff bots-apply bots-jobs bots-move web-origin-secret authenticator
ifeq ($(CONTEXT)-$(MAKELEVEL),kind-forever-0)
ifneq ($(filter $(KUSTOMIZE_GOALS),$(MAKECMDGOALS)),)
$(warning deprecated: $(filter $(KUSTOMIZE_GOALS),$(MAKECMDGOALS)) with CONTEXT=kind-forever (the kustomize objects on this machine). Run the LTR through kind-compose instead: make local-up KC_PROJECT=ltr$(if $(SERVER_TAG), LOCAL_SERVER_TAG=$(SERVER_TAG)) (README, "The LTR"))
endif
endif
RENDER       = render_() { $(KUSTOMIZE) "$$1" | $(SUBST) | $(NO_TOKENS) $(if $(SERVER_TAG),| sed -E 's\#(/forever-trinitycore):[^ "]+\#\1:$(SERVER_TAG)\#'); }; render_
KUBECTL      := kubectl --context $(CONTEXT) -n $(NAMESPACE)
# the old namespace, where the live bot-chat and world server are until the realms move
OLD_KUBECTL  := kubectl --context $(CONTEXT) -n forever
# Jobs are one-shots (immutable, and re-running game-data-sync re-copies the game data): never in a normal apply
NO_JOBS      := yq 'select(.kind != "Job")'
ONLY_JOBS    := yq 'select(.kind == "Job")'
# compose and kind-compose read the env files with their tokens already replaced (build/env/)
# (the realm's own two by the names they have under realms/: build/env/realms_<group>_<ruleset>_realm.env)
ENV_SOURCES  := versions.env flavors/$(FLAVOR)/versions.env flavors/$(FLAVOR)/flavor.env \
                realms/$(REALM)/versions.env realms/$(REALM)/realm.env
ENV_FILES    = $(foreach f,$(ENV_SOURCES),--env-file build/env/$(subst /,_,$(f))) --env-file $(SITE) --env-file $(SECRETS)
# A realm is <group>/<ruleset>/ in the realm list (realm.env, overrides/, versions.env): world server world-<ruleset>
# in the namespace <group>. Realms with ENABLED=0 in their realm.env are stubs: described, never rendered or applied.
# CLUSTER=local in a realm.env: a realm of this machine's kind cluster alone (the LTR). With CONTEXT=kind-forever only
# those realms are rendered and applied; on any other cluster never.
REALMS_ALL   := $(foreach f,$(wildcard $(REALMS_DIR)/*/*/realm.env),$(if $(shell grep -qx 'ENABLED=0' $(f) && echo off),,$(patsubst $(REALMS_DIR)/%/realm.env,%,$(f))))
REALMS_LOCAL := $(foreach r,$(REALMS_ALL),$(if $(shell grep -qx 'CLUSTER=local' $(REALMS_DIR)/$(r)/realm.env && echo on),$(r)))
REALMS       := $(if $(filter kind-forever,$(CONTEXT)),$(REALMS_LOCAL),$(filter-out $(REALMS_LOCAL),$(REALMS_ALL)))
GROUPS       := $(sort $(foreach r,$(REALMS),$(firstword $(subst /, ,$(r)))))
STUBS        := $(patsubst $(REALMS_DIR)/%/realm.env,%,$(foreach f,$(wildcard $(REALMS_DIR)/*/realm.env $(REALMS_DIR)/*/*/realm.env),$(if $(shell grep -qx 'ENABLED=0' $(f) && echo on),$(f))))
# the realms' objects carry their own namespaces
RKUBECTL     := kubectl --context $(CONTEXT)
REALM_GROUP   = $(firstword $(subst /, ,$(REALM)))
REALM_RULESET = $(word 2,$(subst /, ,$(REALM)))

export AWS_PROFILE AWS_REGION SITE_LOGIN_NAMESPACE

# Rebuilt on every run: with CONTEXT=kind-forever, local/site.env's addresses (127.0.0.1) come first and win;
# site.defaults.env comes next, so it fills in only the names site.env leaves out; last, SITE_LAUNCHER_TAG is
# versions.env's LAUNCHER_TAG unless the site names one (repo.FillDerived does the same for the forever command). A site
# serving its own launcher (another SITE_LAUNCHER_REPO) must name its release: LAUNCHER_TAG is this repo's launcher's.
DEFAULT_LAUNCHER_REPO := $(shell sed -n 's/^SITE_LAUNCHER_REPO=//p' site.defaults.env)
build/site.sed: $(SITE) site.defaults.env versions.env FORCE
	@test -f $(SITE) || { echo "no $(SITE): copy site.env.example there and fill it in" >&2; exit 1; }
	@[ -n "$(SITE_LAUNCHER_TAG)" ] || [ "$(SITE_LAUNCHER_REPO)" = "$(DEFAULT_LAUNCHER_REPO)" ] || \
	  { echo "site.env sets SITE_LAUNCHER_REPO=$(SITE_LAUNCHER_REPO) but no SITE_LAUNCHER_TAG: name its release" >&2; exit 1; }
	@mkdir -p build && { $(if $(filter kind-forever,$(CONTEXT)),sed -n 's/^\(SITE_[A-Z_]*\)=\(.*\)$$/s|\1|\2|g/p' local/site.env;) \
	  sed -n 's/^\(SITE_[A-Z_]*\)=\(.*\)$$/s|\1|\2|g/p' $(SITE) site.defaults.env; \
	  sed -n 's/^LAUNCHER_TAG=\(.*\)$$/s|SITE_LAUNCHER_TAG|\1|g/p' versions.env; } > $@.tmp && \
	  { cmp -s $@.tmp $@ && rm $@.tmp || mv $@.tmp $@; }

.PHONY: FORCE
FORCE:

# Argo CD and Kargo (README, "Deploying with Argo CD and Kargo"): SITE_DIR must be your private site repo. GITOPS_REF: the
# commit of this repo it deploys (pushed; default origin/main).
GITOPS_REF ?= origin/main
# This checkout's own tools (cmd/forever; docs/cli.md has every command)
FOREVER := go run ./cmd/forever
.PHONY: gitops gitops-check
gitops:
	@git fetch -q origin
	@$(FOREVER) gitops write --site $(SITE_DIR) --ref $(GITOPS_REF)
	@$(FOREVER) gitops check --site $(SITE_DIR)
	@git -C $(SITE_DIR) status --short gitops .gitmodules realms

gitops-check:
	@$(FOREVER) gitops check --site $(SITE_DIR)

# The kargo CLI keeps one login, in ~/.config/kargo; tools/bin/kargo gives this cluster's its own under .kargo/ and opens
# the port-forward to kargo-api. The admin password is terraform's output, read here and never printed or stored.
.PHONY: kargo-login kargo-stop
kargo-login:
	@pw=$$(terraform -chdir=terraform output -raw kargo_admin_password) && [ -n "$$pw" ] || { echo "no kargo_admin_password in terraform's output: make tf-init" >&2; exit 1; }; \
	  KARGO_CONTEXT=$(CONTEXT) tools/bin/kargo login "http://127.0.0.1:$${KARGO_PORT:-18089}" --admin --password "$$pw" >/dev/null && \
	  echo "kargo is logged in to $(CONTEXT)'s Kargo: tools/bin/kargo, or kargo in this folder with direnv (.envrc)"

kargo-stop:
	@if [ -f .kargo/port-forward.pid ]; then p=$$(cat .kargo/port-forward.pid); pkill -P $$p 2>/dev/null || true; \
	  kill $$p 2>/dev/null || true; rm -f .kargo/port-forward.pid; echo "kargo port-forward stopped"; fi

.PHONY: site-env
site-env: build/site.sed
	@mkdir -p build/env
	@for f in $(ENV_SOURCES); do s=$$f; case $$f in realms/*) s=$(REALMS_DIR)/$${f#realms/};; esac; \
	  $(SUBST) $$s > build/env/$$(echo $$f | tr / _); done

.PHONY: help render diff apply realm-diff realm-apply realm-jobs realm-pull secrets-copy certs certs-secret data-upload web-diff web-apply versions \
        tf-init tf-plan tf-apply compose-config compose-up compose-down kc-dry-run login-diff login-apply bots-diff bots-apply bots-jobs bots-move

help:
	@sed -n 's/^#   //p' Makefile

render: realms build/site.sed
	@mkdir -p build
	@for r in $(GROUPS) $(REALMS); do f=build/realm-$$(echo $$r | tr / -).yaml; $(RENDER) $(BASES)/$$r > $$f; echo $$f; done
	@$(WEB_RENDER) > build/web.yaml; echo build/web.yaml
	@$(LOGIN_RENDER) > build/login.yaml; echo build/login.yaml
	@$(RENDER) $(BASES)/bots > build/bots.yaml; echo build/bots.yaml
	@$(SUBST) k8s/jobs/rds-init.yaml | $(NO_TOKENS) > build/rds-init.yaml; echo build/rds-init.yaml

# kubectl diff against the login's namespace, or the list of what an apply creates while that does not exist yet
define diff_or_list_login
if kubectl --context $(CONTEXT) get namespace $(NAMESPACE) >/dev/null 2>&1; then \
	  $(LOGIN_RENDER) | $(KUBECTL) diff -f - || [ $$? -eq 1 ]; \
	else echo "namespace $(NAMESPACE) does not exist yet; an apply creates all of:"; \
	  $(LOGIN_RENDER) | yq '"  " + .kind + " " + .metadata.name' | grep -v '^---$$'; fi
endef

define diff_or_list_web
if kubectl --context $(CONTEXT) get namespace $(NAMESPACE) >/dev/null 2>&1; then \
	  $(WEB_RENDER) | $(KUBECTL) diff -f - || [ $$? -eq 1 ]; \
	else echo "namespace $(NAMESPACE) does not exist yet; an apply creates all of:"; \
	  $(WEB_RENDER) | yq '"  " + .kind + " " + .metadata.name' | grep -v '^---$$'; fi
endef

define diff_or_list
if kubectl --context $(CONTEXT) get namespace $(NAMESPACE) >/dev/null 2>&1; then \
	  $(RENDER) $(1) | $(KUBECTL) diff -f - || [ $$? -eq 1 ]; \
	else echo "namespace $(NAMESPACE) does not exist yet; an apply creates all of:"; \
	  $(RENDER) $(1) | yq '"  " + .kind + " " + .metadata.name' | grep -v '^---$$'; fi
endef

diff: login-diff bots-diff
	@for r in $(GROUPS) $(REALMS); do $(MAKE) --no-print-directory realm-diff REALM=$$r; done
	@$(MAKE) --no-print-directory web-diff

apply: no-old-layout diff
	@read -r -p "Apply all of the above to $(CONTEXT)? [y/N] " a; [ "$$a" = y ]
	@$(MAKE) --no-print-directory login-apply CONFIRMED=1
	@$(MAKE) --no-print-directory bots-apply CONFIRMED=1
	@for r in $(GROUPS) $(REALMS); do $(MAKE) --no-print-directory realm-apply REALM=$$r CONFIRMED=1; done
	@$(MAKE) --no-print-directory web-apply CONFIRMED=1

# Refuses an apply while the cluster still runs the old layout (Deployment worldserver in the namespace forever, stopped or
# not): it would start a second login, website and world servers on the same databases and realm ids beside the running ones.
# Diffs are fine. A cluster it cannot ask is refused too.
.PHONY: no-old-layout
no-old-layout:
	@old=$$($(OLD_KUBECTL) get deployment worldserver --ignore-not-found -o name) || { echo "cannot check $(CONTEXT) for the old layout: not applying" >&2; exit 1; }; \
	  [ -z "$$old" ] || { echo "$(CONTEXT) still runs the old layout ($$old in the namespace forever): move it before applying this one" >&2; exit 1; }

# --- realms ----------------------------------------------------------------------------------------------------------
# What follows from the realm list (`forever realms`), written into $(BASES) before every render, diff and apply, so it
# is never stale: each realm group's and realm's kustomization, and the login's and the bots', which take the live
# group's first realm's settings. `make realms` writes them alone.
.PHONY: realms
realms:
	@$(FOREVER) realms write -site=$(SITE_DIR) -realms=$(REALMS_DIR) -out=$(BASES)

realm-diff: realms build/site.sed
	@$(if $(filter $(REALM_GROUP),$(foreach r,$(REALMS),$(firstword $(subst /, ,$(r))))),:,echo "realm $(REALM) is not one of $(CONTEXT)'s ($(REALMS)): the LTR (CLUSTER=local) is kind-forever's alone" >&2; exit 1)
	@! grep -qsx 'ENABLED=0' $(REALMS_DIR)/$(REALM)/realm.env || { echo "realm $(REALM) is a stub (ENABLED=0)"; exit 1; }
	@echo "== $(if $(REALM_RULESET),realm $(REALM) (world-$(REALM_RULESET)),realm group $(REALM): its shared parts) in $(REALM_GROUP)"
	@if kubectl --context $(CONTEXT) get namespace $(REALM_GROUP) >/dev/null 2>&1; then \
	  $(RENDER) $(BASES)/$(REALM) | $(NO_JOBS) | $(RKUBECTL) diff -f - || [ $$? -eq 1 ]; \
	else echo "namespace $(REALM_GROUP) does not exist yet; an apply creates all of:"; \
	  $(RENDER) $(BASES)/$(REALM) | $(NO_JOBS) | yq '"  " + .kind + " " + .metadata.name' | grep -v '^---$$'; fi

realm-apply: no-old-layout realms build/site.sed
	@$(if $(filter $(REALM_GROUP),$(foreach r,$(REALMS),$(firstword $(subst /, ,$(r))))),:,echo "realm $(REALM) is not one of $(CONTEXT)'s ($(REALMS)): the LTR (CLUSTER=local) is kind-forever's alone" >&2; exit 1)
	@! grep -qsx 'ENABLED=0' $(REALMS_DIR)/$(REALM)/realm.env || { echo "realm $(REALM) is a stub (ENABLED=0)"; exit 1; }
	@[ -n "$${CONFIRMED:-}" ] || { $(MAKE) --no-print-directory realm-diff; read -r -p "Apply $(REALM)? [y/N] " a; [ "$$a" = y ]; }
	@$(RENDER) $(BASES)/$(REALM) | $(NO_JOBS) | $(RKUBECTL) apply -f -

# Re-runs a realm group's one-shot Jobs (REALM=<group>: game-data-sync); JOB=<name> for one. A Job is immutable, so
# the old one is replaced.
realm-jobs: realms build/site.sed
	@$(if $(filter $(REALM_GROUP),$(foreach r,$(REALMS),$(firstword $(subst /, ,$(r))))),:,echo "realm $(REALM) is not one of $(CONTEXT)'s ($(REALMS)): the LTR (CLUSTER=local) is kind-forever's alone" >&2; exit 1)
	@mkdir -p build
	@$(RENDER) $(BASES)/$(REALM_GROUP) | $(ONLY_JOBS) | yq 'select("$(JOB)" == "" or .metadata.name == "$(JOB)")' > build/jobs.yaml
	@for j in $$(yq '.metadata.name' build/jobs.yaml | grep -v '^---$$'); do $(RKUBECTL) -n $(REALM_GROUP) delete job "$$j" --ignore-not-found; done
	@$(RKUBECTL) apply -f build/jobs.yaml

# The login's certificates (internal/certs, `forever certs`): your own root CA and bnetserver's certificate, in your
# site's certs/ (keep it out of git). An existing CA is kept: every launcher is built with it (FOREVER_CA_CERT).
SITE_CERT    = $(SITE_DIR)/certs/forever.cert.pem
SITE_KEY     = $(SITE_DIR)/certs/forever.key.pem
SITE_CA      = $(SITE_DIR)/certs/ca/forever_root_ca.crt
CERTS_SECRET = $(1) create secret generic forever-certs --from-file=forever.cert.pem="$(SITE_CERT)" \
               --from-file=forever.key.pem="$(SITE_KEY)" --dry-run=client -o yaml | $(1) apply -f - >/dev/null && \
               echo "forever-certs from $(SITE_DIR)/certs"
certs:
	@$(FOREVER) certs -site=$(SITE_DIR) $(if $(RENEW),-renew)

# forever-certs in the login's namespace from your site's certs/, for a new deployment or a renewed certificate
# (bnetserver reads it at start: `kubectl rollout restart deploy/bnetserver` after a renewal)
certs-secret:
	@test -f "$(SITE_CERT)" || { echo "no $(SITE_CERT): make certs first" >&2; exit 1; }
	@$(call CERTS_SECRET,$(KUBECTL))

# The game data you extracted from your client (GAME_DATA=<dir>: dbc/, maps/, vmaps/, mmaps/) into your bucket's data/,
# where every realm group's game-data-sync copies it from (README, "Game data"). Then make realm-jobs REALM=<group>.
GAME_DATA       ?=
GAME_DATA_CHECK  = for d in dbc maps vmaps; do [ -d "$(GAME_DATA)/$$d" ] || \
                     { echo "$(GAME_DATA)/$$d is missing: GAME_DATA is the folder holding dbc/, maps/, vmaps/ and mmaps/" >&2; exit 1; }; done
data-upload:
	@[ -n "$(GAME_DATA)" ] || { echo "give GAME_DATA=<the folder extracted from your client>" >&2; exit 1; }
	@$(GAME_DATA_CHECK)
	aws s3 sync "$(GAME_DATA)" "s3://$(SITE_DATA_BUCKET)/data/" --only-show-errors

# The realms' database password: created by hand in the login's namespace, SITE_LOGIN_NAMESPACE (README, "Your site"), copied from there
secrets-copy:
	@for g in $(GROUPS); do \
	  $(KUBECTL) get secret forever-secrets -o json | jq '{apiVersion, kind, type, data, metadata: {name: .metadata.name}}' | \
	    $(RKUBECTL) -n $$g apply -f - >/dev/null && echo "forever-secrets in $$g"; done

# The website's sign-up limit believes CloudFront's x-forever-viewer only beside this secret, which terraform gives CloudFront
# (edge.tf, TF_VAR_web_origin_secret): the same WEB_ORIGIN_SECRET from secrets.env (`openssl rand -hex 32`) in both.
# k8s/web requires it, so a website without it does not start rather than believe a header anyone can write.
web-origin-secret:
	@set -a; . $(SECRETS); set +a; \
	  [ -n "$${WEB_ORIGIN_SECRET:-}" ] || { echo "no WEB_ORIGIN_SECRET in $(SECRETS)" >&2; exit 1; }; \
	  printf '{"stringData":{"CLIENT_IP_SECRET":"%s"}}' "$$WEB_ORIGIN_SECRET" | \
	    $(KUBECTL) patch secret forever-web-secrets --patch-file /dev/stdin >/dev/null && \
	  echo "CLIENT_IP_SECRET in forever-web-secrets"

# The realm's into the realm list (your site's), the news into this repo
realm-pull:
	@$(RKUBECTL) -n $(REALM_GROUP) get cm overrides-$(REALM_RULESET) -o json | jq -j '.data["worldserver.conf"]' > $(REALMS_DIR)/$(REALM)/overrides/worldserver.conf
	@m=$$($(RKUBECTL) -n $(REALM_GROUP) get cm forever-env-$(REALM_RULESET) -o json | jq -r '.data.BOT_BRIDGE_MODEL'); \
	  sed -i '' "s|^BOT_BRIDGE_MODEL=.*|BOT_BRIDGE_MODEL=$$m|" $(REALMS_DIR)/$(REALM)/realm.env
	@$(KUBECTL) get cm forever-breaking-news -o json | jq -j '.data["breaking_news.txt"]' > website/breaking-news.txt
	@git -C $(REALMS_DIR) status --short -- $(REALM); git status --short website

# --- website ---------------------------------------------------------------------------------------------------------
# The login's render: on kind-forever its bnetserver names the first realm after the LTR's (it keeps realm 70's row
# in step with its own settings, which are the live group's first realm)
LTR_FIRST     := $(REALMS_DIR)/$(SITE_LTR_GROUP)/normal/realm.env
LTR_NAME      := $(shell sed -n 's/^REALM_NAME=//p' $(LTR_FIRST) 2>/dev/null)
LOGIN_RENDER  = $(RENDER) $(BASES)/login $(if $(filter kind-forever,$(CONTEXT)),| yq '(select(.kind == "ConfigMap" and .metadata.name == "forever-env") | .data.REALM_NAME) = "$(LTR_NAME)"')
# The website's render: on kind-forever it manages the LTR's first realm instead of the live group's
WEB_RENDER    = $(RENDER) k8s/web $(if $(filter kind-forever,$(CONTEXT)),| sed 's/$(SITE_LIVE_GROUP)/$(SITE_LTR_GROUP)/g')
web-diff: build/site.sed
	@echo "== website"
	@$(call diff_or_list_web)

web-apply: no-old-layout build/site.sed
	@[ -n "$${CONFIRMED:-}" ] || { $(MAKE) --no-print-directory web-diff; read -r -p "Apply the website? [y/N] " a; [ "$$a" = y ]; }
	@$(WEB_RENDER) | $(KUBECTL) apply -f -

# --- the central login ----------------------------------------------------------------------------------------------
# What every realm on the login shares, wherever it runs (k8s/login, with the live group's first realm's settings:
# $(BASES)/login). Applying it restarts no realm.
login-diff: realms build/site.sed
	@echo "== login"
	@$(call diff_or_list_login)

login-apply: no-old-layout realms build/site.sed
	@[ -n "$${CONFIRMED:-}" ] || { $(MAKE) --no-print-directory login-diff; read -r -p "Apply the login's shared parts? [y/N] " a; [ "$$a" = y ]; }
	@$(LOGIN_RENDER) | $(KUBECTL) apply -f -

# An authenticator on an administrator's account, which the admin page requires (`forever authenticator`). Asks first.
.PHONY: authenticator
authenticator:
	@[ -n "$(EMAIL)" ] || { echo "usage: make authenticator EMAIL=<account e-mail>"; exit 1; }
	@$(FOREVER) authenticator --context "$(CONTEXT)" --namespace "$(NAMESPACE)" "$(EMAIL)"

# --- the bots' chat model -------------------------------------------------------------------------------------------
# bot-chat in its own namespace, shared by every realm (k8s/bots, with the live group's first realm's model:
# $(BASES)/bots). Applying it restarts no realm.
BOTS_KUBECTL := kubectl --context $(CONTEXT) -n bots
bots-diff: realms build/site.sed
	@echo "== bots"
	@if kubectl --context $(CONTEXT) get namespace bots >/dev/null 2>&1; then \
	  $(RENDER) $(BASES)/bots | $(NO_JOBS) | $(BOTS_KUBECTL) diff -f - || [ $$? -eq 1 ]; \
	else echo "namespace bots does not exist yet; an apply creates all of:"; \
	  $(RENDER) $(BASES)/bots | $(NO_JOBS) | yq '"  " + .kind + " " + .metadata.name' | grep -v '^---$$'; fi

bots-apply: realms build/site.sed
	@[ -n "$${CONFIRMED:-}" ] || { $(MAKE) --no-print-directory bots-diff; read -r -p "Apply the bots' chat model? [y/N] " a; [ "$$a" = y ]; }
	@$(RENDER) $(BASES)/bots | $(NO_JOBS) | $(BOTS_KUBECTL) apply -f -

# One-time move of bot-chat from the forever namespace to bots (README, "The bots' namespace"). The GPU node has one
# GPU, so the old Ollama stops first; the bots fall back to their built-in lines until the new one has the model
# (a few minutes: the model is downloaded again). No world server restarts. Then the old one's Job and volume go.
bots-move: realms build/site.sed
	@$(MAKE) --no-print-directory bots-diff
	@read -r -p "Move bot-chat from forever to bots on $(CONTEXT)? [y/N] " a; [ "$$a" = y ]
	$(OLD_KUBECTL) scale deployment bot-chat --replicas=0
	$(MAKE) --no-print-directory bots-apply CONFIRMED=1
	$(BOTS_KUBECTL) rollout status deployment bot-chat --timeout=15m
	$(MAKE) --no-print-directory bots-jobs
	$(BOTS_KUBECTL) wait --for=condition=complete job/bot-chat-pull --timeout=30m
	@# a Service cannot change from ClusterIP to ExternalName in place
	$(OLD_KUBECTL) delete service bot-chat
	$(RENDER) $(BASES)/login | yq 'select(.kind == "Service" and .metadata.name == "bot-chat") | .metadata.namespace = "forever"' | $(OLD_KUBECTL) apply -f -
	$(OLD_KUBECTL) delete deployment bot-chat --ignore-not-found
	$(OLD_KUBECTL) delete job bot-chat-pull --ignore-not-found
	$(OLD_KUBECTL) delete pvc bot-chat-models --ignore-not-found

bots-jobs: realms build/site.sed
	@mkdir -p build
	@$(RENDER) $(BASES)/bots | $(ONLY_JOBS) > build/bots-jobs.yaml
	@$(BOTS_KUBECTL) delete job bot-chat-pull --ignore-not-found
	@$(BOTS_KUBECTL) apply -f build/bots-jobs.yaml

# --- versions --------------------------------------------------------------------------------------------------------
versions:
	@grep -H '^[A-Z_]*\(TAG\|IMAGE\)=' versions.env flavors/*/versions.env \
	  $(wildcard $(REALMS_DIR)/*/versions.env $(REALMS_DIR)/*/*/versions.env) | \
	  sed 's|^$(REALMS_DIR)/|realms/|; s/:/ /; s/=$$/=(not-built)/; s/=/ /' | column -t
	@[ -z "$(STUBS)" ] || echo "stub realms (ENABLED=0, never applied): $(STUBS)"
	@echo "website-manifests $$(grep -o 'ref=[0-9a-f]*' k8s/web/kustomization.yaml)"
	@jq -r '.[] | "addon \(.repo)\(if .asset then ":\(.asset)" else "" end) \(.tag // "latest")"' website/sources.json | column -t

# --- terraform -------------------------------------------------------------------------------------------------------
tf-init:
	terraform -chdir=terraform init -reconfigure -backend-config=$(SITE_DIR)/backend.hcl
# The RDS master password comes from secrets.env (RDS_ADMIN_PASSWORD); without it a plan would clear it
TF := set -a; . $(SECRETS); set +a; TF_VAR_db_master_password="$$RDS_ADMIN_PASSWORD" TF_VAR_web_origin_secret="$${WEB_ORIGIN_SECRET:-}" TF_VAR_live_group="$(SITE_LIVE_GROUP)" TF_VAR_ptr_group="$(SITE_PTR_GROUP)" TF_CLI_ARGS_plan="-var-file=$(SITE_DIR)/terraform.tfvars" TF_CLI_ARGS_apply="-var-file=$(SITE_DIR)/terraform.tfvars" terraform -chdir=terraform
# TARGET=<address> (several, space-separated): plan or apply only those, for a change that must not bring in drift the
# rest of the plan holds, such as a node group's newer image, which replaces every node and restarts every world server
TARGET  ?=
TF_TARGET = $(foreach t,$(TARGET),-target='$(t)')
tf-plan:
	@$(TF) plan $(TF_TARGET)
tf-apply:
	@$(TF) apply $(TF_TARGET)

# --- compose ---------------------------------------------------------------------------------------------------------
COMPOSE := docker compose --project-directory compose $(ENV_FILES) -f compose/docker-compose.yml

# The compose files read a realm's files (its worldserver.conf) as ../build/realms/<group>/<ruleset>/: the realm list,
# wherever it is
.PHONY: build/realms
build/realms:
	@mkdir -p build && ln -sfn $(abspath $(REALMS_DIR)) build/realms

compose-config: site-env build/realms
	@REALM=$(REALM) $(COMPOSE) config
# The realm on this machine (a local MySQL: COMPOSE_PROFILES=local-db)
compose-up: site-env build/realms
	REALM=$(REALM) $(COMPOSE) up -d
compose-down: site-env build/realms
	REALM=$(REALM) $(COMPOSE) down

# --- kind-compose ----------------------------------------------------------------------------------------------------
# The realms as compose services on a cluster (README.md, "kind-compose"), in pieces: each piece is a kind-compose project
# of its own, in a namespace of its own, which comes up, changes and goes down without touching the others.
#   KC_PROJECT=forever   the login (SITE_LOGIN_NAMESPACE), the live group and the PTR group (SITE_LIVE_GROUP,
#                        SITE_PTR_GROUP). KC_TARGET=eks: the remote cluster (kc-dry-run only: kc-up and kc-down refuse it,
#                        the move from the kustomize objects is not decided); KC_TARGET=local: all of it on this machine's
#                        kind cluster, for when there is no remote deployment.
#   KC_PROJECT=ltr       the LTR group (SITE_LTR_GROUP) and its own login (SITE_LTR_GROUP-login) on this machine's kind
#                        cluster, beside a remote deployment. Local only.
#   KC_PROJECT=bots      compose/bots.yml: the bots' model (bot-chat, llama-gpu, model-pull) in the bots namespace of this
#                        machine's kind cluster, which every realm group's bot-bridge reaches. Local only.
# PIECE=<piece>: one piece of the project instead of all of them: login, or a group's key (its name less KC_PREFIX:
# live, ptr; the LTR's ltr). Every kc-* and local-* target takes it: make local-up KC_PROJECT=ltr PIECE=login.
# kc-render writes the pieces' compose files from the realm list (`forever compose`, compose/project-*.yml; not
# committed), and each piece's kind-compose file from compose/kind-compose.yml. They read each realm's own realm.env,
# worldserver.conf and versions.env from the realm list: nothing is copied into compose. Their services and keys drop
# what the groups' names share (KC_PREFIX, SITE_LIVE_GROUP less its "live", or nothing when it does not end in "live":
# the live group's pvp is live-pvp, LIVE_PVP_...).
# KC_PROJECT, KC_TARGET and CONTEXT are set at the top of this file (a local target is always CONTEXT=kind-forever).
# kind-compose itself: brew install blairham/tap/kind-compose, KC_MIN_VERSION or later (kind-compose-version checks).
# It also runs kind-aws (below), as the plugin the root kind-compose.yml requires.
KCOMPOSE   ?= kind-compose
KC_MIN_VERSION = 0.14.1
KC_BOTS     = $(filter bots,$(KC_PROJECT))
KC_PREFIX  := $(if $(filter %live,$(SITE_LIVE_GROUP)),$(patsubst %live,%,$(SITE_LIVE_GROUP)))
# the project's realm groups, its main group (the one its login's auth database updates come from) first
KC_PROJECT_GROUPS = $(if $(KC_BOTS),,$(if $(filter ltr,$(KC_PROJECT)),$(SITE_LTR_GROUP),$(SITE_LIVE_GROUP) \
                      $(if $(wildcard $(REALMS_DIR)/$(SITE_PTR_GROUP)/.),$(SITE_PTR_GROUP))))
# the project's pieces, in the order they come up: its groups (each first realm waits for the main group's), then its
# login (which waits for the main group's first realm too)
KC_PIECES   = $(if $(KC_BOTS),bots,$(patsubst $(KC_PREFIX)%,%,$(KC_PROJECT_GROUPS)) login)
PIECE      ?=
ifneq ($(PIECE),)
ifeq ($(filter $(PIECE),$(KC_PIECES)),)
$(error PIECE=$(PIECE) is not a piece of KC_PROJECT=$(KC_PROJECT): $(KC_PIECES))
endif
endif
KC_SELECTED = $(or $(PIECE),$(KC_PIECES))
reverse     = $(if $(1),$(call reverse,$(wordlist 2,$(words $(1)),$(1))) $(firstword $(1)))
# Run a target for each selected piece (KC_PIECE: the one the recursive make is about), in order or in reverse
KC_EACH     = for p in $(2); do $(MAKE) --no-print-directory $(1) KC_PROJECT=$(KC_PROJECT) KC_TARGET=$(KC_TARGET) KC_PIECE=$$p; done
# One piece, when KC_PIECE is set (by KC_EACH): its compose file, project, namespace and realm groups
KC_PIECE   ?=
KC_LOGIN    = $(filter login,$(KC_PIECE))
KC_GROUP    = $(if $(KC_BOTS)$(KC_LOGIN),,$(KC_PREFIX)$(KC_PIECE))
KC_FILE_ID  = $(if $(KC_BOTS),bots,$(if $(KC_LOGIN),$(if $(filter ltr,$(KC_PROJECT)),ltr-login,login),$(KC_PIECE)))
KC_CONFIG   = kind-compose.$(KC_FILE_ID).yml
KC_FILE     = $(if $(KC_BOTS),bots.yml,project-$(KC_FILE_ID).yml)
# a group's piece runs shared.yml (its game data) before its own file
KC_FILES    = $(if $(KC_GROUP),shared.yml) $(KC_FILE)
KC_NAME     = $(if $(KC_BOTS),forever-bots,$(if $(KC_LOGIN),$(if $(filter ltr,$(KC_PROJECT)),$(SITE_LTR_GROUP)-login,$(SITE_LOGIN_NAMESPACE)),$(KC_GROUP)))
# its namespace: on this machine the piece's own name (bots for the bots), as on EKS; on eks, beside the kustomize
# objects, forever-compose-<piece>
KC_NS       = $(if $(filter eks,$(KC_TARGET)),forever-compose-$(KC_FILE_ID),$(if $(KC_BOTS),bots,$(KC_NAME)))
# a group's namespace on the target (its key's <KEY>_NAMESPACE, build/env/realm-tags.env, which wait-auth reaches)
kc_ns_of    = $(if $(filter eks,$(KC_TARGET)),forever-compose-$(patsubst $(KC_PREFIX)%,%,$(1)),$(1))
KC_GROUPS   = $(if $(KC_LOGIN),$(KC_PROJECT_GROUPS),$(KC_GROUP))
KC_REALMS   = $(foreach g,$(KC_GROUPS),$(patsubst $(REALMS_DIR)/%/realm.env,%,$(wildcard $(REALMS_DIR)/$(g)/*/realm.env)))
# Which rulesets of the PTR and the LTR run. Normal always; pvp and rp only for testing more than one realm, as compose
# profiles (ptr-pvp, ltr-rp, ...). The PTR runs all three on the remote cluster and normal alone on this machine; the LTR
# normal alone. To try them together locally: PTR_RULESETS="normal pvp rp" or LTR_RULESETS="normal pvp rp".
PTR_RULESETS ?= $(if $(filter local,$(KC_TARGET)),normal,normal pvp rp)
LTR_RULESETS ?= normal
ifeq ($(filter normal,$(PTR_RULESETS)),)
$(error PTR_RULESETS must include normal: the PTR's other realms wait for it)
endif
ifeq ($(filter normal,$(LTR_RULESETS)),)
$(error LTR_RULESETS must include normal: the LTR's other realms wait for it)
endif
# (checked only where the realm list has a PTR or an LTR: this repo's example has neither)
$(if $(wildcard $(REALMS_DIR)/$(SITE_PTR_GROUP)/.),$(foreach r,$(PTR_RULESETS),$(if $(wildcard $(REALMS_DIR)/$(SITE_PTR_GROUP)/$(r)/realm.env),,$(error PTR_RULESETS: no realm $(SITE_PTR_GROUP)/$(r) in $(REALMS_DIR)))))
$(if $(wildcard $(REALMS_DIR)/$(SITE_LTR_GROUP)/.),$(foreach r,$(LTR_RULESETS),$(if $(wildcard $(REALMS_DIR)/$(SITE_LTR_GROUP)/$(r)/realm.env),,$(error LTR_RULESETS: no realm $(SITE_LTR_GROUP)/$(r) in $(REALMS_DIR)))))
# the realms this piece runs: live's all, the PTR's and the LTR's chosen rulesets (the login's: those of its groups)
KC_RUNNING  = $(foreach r,$(KC_REALMS),$(if $(or $(filter $(SITE_LIVE_GROUP)/%,$(r)),\
                $(filter $(foreach s,$(PTR_RULESETS),$(SITE_PTR_GROUP)/$(s)),$(r)),$(filter $(foreach s,$(LTR_RULESETS),$(SITE_LTR_GROUP)/$(s)),$(r))),$(r)))
# make local-up of a realm-group project also brings up the bots' project (LOCAL_MODEL=0 leaves it out), whose local-gpu
# profile serves the model on this Mac's GPU (llama-gpu, compose/bots.yml)
LOCAL_MODEL ?= 1
# LOCAL_SERVER_TAG=<tag>: every world server and the login of a local project on that server image (one in docker, e.g.
# a branch's build) instead of the pinned release
LOCAL_SERVER_TAG ?=
ifneq ($(LOCAL_SERVER_TAG),)
ifneq ($(KC_TARGET),local)
$(error LOCAL_SERVER_TAG is for the local target only; remote versions come from versions.env)
endif
endif
# Interpolation (images, the model, the password): the shared versions, your site (with this machine's addresses over it
# for the local target), the passwords, each realm's image tags, and local/local.env last for the local target
KC_ENV      = --env-file build/env/versions.env --env-file build/env/flavors_forever_versions.env --env-file $(SITE) \
              $(if $(filter local,$(KC_TARGET)),--env-file local/site.env) --env-file $(SECRETS) \
              --env-file build/env/realm-tags.env $(if $(filter local,$(KC_TARGET)),--env-file local/local.env)
# the profiles: the bots' model on this Mac's GPU, and each running PTR or LTR realm but normal (<group>-<ruleset>), in
# its group's piece
KC_PROFILE_LIST = $(if $(KC_BOTS),local-gpu) $(if $(KC_GROUP),\
                  $(foreach r,$(KC_RUNNING),$(if $(filter $(SITE_LIVE_GROUP)/% %/normal,$(r)),,$(subst /,-,$(r:$(KC_PREFIX)%=%)))))
KC_PROFILES = $(foreach p,$(KC_PROFILE_LIST),-profile $(p))
KC          = $(KCOMPOSE) -c build/$(KC_CONFIG) -target $(KC_TARGET) $(KC_ENV) $(KC_PROFILES)
# the same files through docker compose, for what only it answers (config --images)
KC_DOCKER   = docker compose --project-directory compose -p $(KC_NAME) $(KC_ENV) $(foreach f,$(KC_FILES),-f compose/$(f)) \
              $(foreach p,$(KC_PROFILE_LIST),--profile $(p))

.PHONY: kc-render kc-config kc-dry-run kc-up kc-down kc-ps local-up local-piece-up local-login local-down local-delete \
        local-cluster local-images local-objects local-data local-db local-web kind-compose-version

ifeq ($(KC_PIECE),)
# Without KC_PIECE, every selected piece in turn (PIECE: one); down in reverse, so a login goes before its realms
kc-render kc-config kc-dry-run kc-up kc-ps local-images local-objects:
	@$(call KC_EACH,$@,$(KC_SELECTED))
kc-down:
	@$(call KC_EACH,$@,$(call reverse,$(KC_SELECTED)))
else
# build/<kind-compose file> and build/env/: the piece's targets, its realms' settings and the image tags, with your
# site's values filled in. A realm's image tags become <GROUP>_<RULESET>_WORLDSERVER_TAG and _BOT_BRIDGE_TAG
# (the live group's pvp: LIVE_PVP_...), since interpolation has one value per name and each realm pins its own; each
# group's namespace on the target becomes <GROUP>_NAMESPACE, which wait-auth reaches.
kc-render: kind-compose-version build/site.sed build/realms
	@$(FOREVER) compose -site=$(SITE_DIR) -realms=$(REALMS_DIR)
	@mkdir -p build/env
	@$(if $(KC_BOTS),$(SUBST) compose/kind-compose.bots.yml,$(SUBST) compose/kind-compose.yml) | $(NO_TOKENS) | \
	  yq '.compose = [] | .name = "$(KC_NAME)"' $(foreach f,$(KC_FILES),| yq '.compose += ["../compose/$(f)"]') | \
	  yq '(.targets.local.namespace) = "$(if $(KC_BOTS),bots,$(KC_NAME))"' | \
	  yq 'with(select(.targets.eks); .targets.eks.namespace = "forever-compose-$(KC_FILE_ID)" | \
	    .targets.eks.publish.annotations["service.beta.kubernetes.io/aws-load-balancer-name"] = "forever-compose-$(KC_FILE_ID)")' \
	  > build/$(KC_CONFIG)
	@for f in versions.env flavors/forever/versions.env flavors/forever/flavor.env; do \
	  $(SUBST) $$f | $(NO_TOKENS) > build/env/$$(echo $$f | tr / _); done
	@for r in $(KC_REALMS); do $(SUBST) $(REALMS_DIR)/$$r/realm.env | $(NO_TOKENS) > build/env/realms_$$(echo $$r | tr / _)_realm.env; done
	@{ for r in $(KC_REALMS); do k=$$(echo "$${r#$(KC_PREFIX)}" | tr 'a-z/-' 'A-Z__'); v=$(REALMS_DIR)/$$r/versions.env; \
	    w=$$(sed -n 's/^WORLDSERVER_TAG=//p' $$v); b=$$(sed -n 's/^BOT_BRIDGE_TAG=//p' $$v); \
	    [ -n "$$w" ] && [ -n "$$b" ] || { echo "$$v: no WORLDSERVER_TAG or BOT_BRIDGE_TAG" >&2; exit 1; }; \
	    echo "$${k}_WORLDSERVER_TAG=$(or $(LOCAL_SERVER_TAG),$$w)"; echo "$${k}_BOT_BRIDGE_TAG=$$b"; done; \
	  $(foreach g,$(SITE_LIVE_GROUP) $(SITE_PTR_GROUP) $(SITE_LTR_GROUP),\
	    echo "$$(echo '$(patsubst $(KC_PREFIX)%,%,$(g))' | tr 'a-z-' 'A-Z_')_NAMESPACE=$(call kc_ns_of,$(g))";) \
	  echo "KC_REALM_IDS=$$(for r in $(KC_RUNNING); do sed -n 's/^REALM_ID=//p' $(REALMS_DIR)/$$r/realm.env; done | paste -sd, -)"; \
	  $(if $(LOCAL_SERVER_TAG),echo "BNETSERVER_TAG=$(LOCAL_SERVER_TAG)";) } > build/env/realm-tags.env
	@echo "$(KC_NAME) on $(KC_TARGET) ($(KC_NS)): $(or $(strip $(KC_RUNNING)),$(KC_FILE))" >&2

# the piece fully resolved, as docker compose reads it (changes nothing)
kc-config: kc-render
	@$(KC_DOCKER) config
kc-dry-run: kc-render
	$(KC) --dry-run up -d
kc-up: kc-render
	@[ "$(KC_TARGET)" = local ] || { echo "kc-up runs only KC_TARGET=local (the eks cut-over is not decided)"; exit 1; }
	$(KC) up -d
kc-down: kc-render
	@[ "$(KC_TARGET)" = local ] || { echo "kc-down runs only KC_TARGET=local"; exit 1; }
	$(KC) down
kc-ps: kc-render
	$(KC) ps
endif

# --- local: the forever EKS cluster's shape on this machine (local/kind-aws.yml, built by kind-aws) ------------------
#   make local-up                  everything, for when there is no remote deployment: live, the PTR and the login
#   make local-up KC_PROJECT=ltr   the LTR, beside a remote deployment: its realms and its own login
#   make local-up KC_PROJECT=bots  the bots' model alone (a realm project's local-up brings it up too)
#   PIECE=<piece>                  one piece of the project: login, or a group's key (live, ptr; the LTR's ltr)
#                                  Each piece: its images, objects, game data (a group) or databases (a login), its
#                                  project through kind-compose, and for a login the website on 127.0.0.1:8088 for its
#                                  accounts. Then, for a whole realm project, the bots' model.
#                                  The PTR and the LTR run normal alone; PTR_RULESETS="normal pvp rp" (or
#                                  LTR_RULESETS=...) adds their other realms, for testing more than one realm.
#                                  LOCAL_SERVER_TAG=<tag>, LOCAL_WEB_TAG=<tag>: another server or website image;
#                                  LOCAL_MODEL=0: without the bots' model. The two realm projects publish the same ports
#                                  on 127.0.0.1 and share the RDS stand-in's databases: run one at a time.
#   make local-down                the project's pieces (PIECE: one); the cluster, its databases and data stay
#   make local-delete              the whole cluster (and its kind-forever context)
# kind-aws itself: a kind-compose plugin (kind-compose/provider/kind-aws), at the version kind-compose.lock pins for the
# root kind-compose.yml's requires (fetched and its signature checked on first use). To run a kind-aws checkout's
# build instead: kind-compose dev link kind-compose/provider/kind-aws <its build> (kind-compose dev unlink to go back).
KIND_AWS       ?= $(KCOMPOSE) plugin exec kind-aws --
KE              = $(KIND_AWS) -c build/kind-aws.yml
LOCAL_KUBECTL   = kubectl --context kind-forever -n $(KC_NS)
# the remote cluster, read-only from here: the login's certificates are copied from it
REMOTE_CONTEXT ?= forever
# The website on this machine: its image (from k8s/web, WEB_TAG), its port on 127.0.0.1, the name it shows, and
# local/local.env as a JSON object (its values go over the first realm's forever-env)
# LOCAL_WEB_TAG=<tag>: another website image (one in docker, e.g. a branch's build) instead of the pinned release
LOCAL_WEB_TAG  ?=
LOCAL_WEB_RENDER = $(RENDER) k8s/web $(if $(LOCAL_WEB_TAG),| sed -E 's\#(/forever-web):[^ "]+\#\1:$(LOCAL_WEB_TAG)\#')
LOCAL_WEB_IMAGE = $(LOCAL_WEB_RENDER) | yq 'select(.kind == "Deployment") | .spec.template.spec.containers[0].image'
LOCAL_WEB_PORT ?= 8088
LOCAL_WEB_NAME ?= $(if $(filter ltr,$(KC_PROJECT)),Forever LTR,Forever (local))
# A second port for the login API (the launcher's login). The game Service publishes it on 8081, which another tool on
# this machine may already hold (kind-aws cannot tell: blairham/kind-aws#11). From #20.
LOCAL_LOGIN_PORT ?= 18081
LOCAL_ENV_JSON  = grep -E '^[A-Z_]+=' local/local.env | jq -R 'capture("^(?<k>[A-Z_]+)=(?<v>.*)$$") | {(.k): .v}' | jq -s add
# the login's main group and its first realm: the login's and the website's settings
LOCAL_MAIN      = $(firstword $(KC_PROJECT_GROUPS))
LOCAL_MAIN_NS   = $(LOCAL_MAIN)
LOCAL_FIRST     = $(firstword $(patsubst $(REALMS_DIR)/%/realm.env,%,$(wildcard $(REALMS_DIR)/$(LOCAL_MAIN)/*/realm.env)))
# its world server as the compose file names it (the LTR's normal: world-ltr-normal) and its overrides config
LOCAL_FIRST_KEY = $(patsubst $(KC_PREFIX)%,%,$(firstword $(subst /, ,$(LOCAL_FIRST))))-$(notdir $(LOCAL_FIRST))
LOCAL_WORLD     = world-$(LOCAL_FIRST_KEY)
# k8s/web names live's realm (world-normal in the live group); on this machine the website, in the login's namespace,
# manages the main group's first realm in that group's namespace: sign-up over SOAP (7878, exposed by
# compose/templates.yml), the realm status, the launcher's Server tab
LOCAL_WEB_ENV   = SOAP_URL=http://$(LOCAL_WORLD).$(LOCAL_MAIN_NS):7878/ WORLD_HOST=$(LOCAL_WORLD).$(LOCAL_MAIN_NS) \
                  REALM_NAMESPACE=$(LOCAL_MAIN_NS) WORLD_WORKLOAD=$(LOCAL_WORLD) REALM_ENV_CONFIGMAP=forever-env \
                  REALM_OVERRIDES_CONFIGMAP=config-$(LOCAL_MAIN)-overrides-$(LOCAL_FIRST_KEY)
LOCAL_WEB_YQ    = $(foreach e,$(LOCAL_WEB_ENV),| yq '(select(.kind == "Deployment") | .spec.template.spec.containers[0].env[] | select(.name == "$(firstword $(subst =, ,$(e)))") | .value) = "$(patsubst $(firstword $(subst =, ,$(e)))=%,%,$(e))"')

# Rebuilt every time: LOCAL_WEB_PORT is a make variable, which no file's date records
.PHONY: build/kind-aws.yml
# The ecr: section only when SITE_REGISTRY is an ECR registry: kind-aws's ECR stand-in takes ECR hosts only, and the
# nodes pull any other registry's (public) images from it directly, as EKS's do.
SITE_ECR = $(findstring .dkr.ecr.,$(SITE_REGISTRY))
build/kind-aws.yml: local/kind-aws.yml build/site.sed
	@$(SUBST) local/kind-aws.yml | sed 's/LOCAL_WEB_PORT/$(LOCAL_WEB_PORT)/' | $(NO_TOKENS) \
	  $(if $(SITE_ECR),,| yq 'del(.ecr)') > $@

# The cluster once, then each selected piece (local-piece-up), then for a whole realm project the bots' model
local-up: local-cluster
	@$(call KC_EACH,local-piece-up,$(KC_SELECTED))
	$(if $(or $(KC_BOTS),$(PIECE)),,$(if $(filter 1,$(LOCAL_MODEL)),$(MAKE) --no-print-directory local-up KC_PROJECT=bots))

# One piece: its images and objects, a group's game data or a login's databases, its project, and a login's website
# and second login port
local-piece-up: local-images local-objects $(if $(KC_GROUP),local-data) $(if $(KC_LOGIN),local-db)
	$(MAKE) --no-print-directory kc-up KC_TARGET=local KC_PROJECT=$(KC_PROJECT) KC_PIECE=$(KC_PIECE)
	$(if $(KC_LOGIN),$(MAKE) --no-print-directory local-web local-login KC_PROJECT=$(KC_PROJECT) KC_PIECE=$(KC_PIECE))

local-down:
	$(MAKE) --no-print-directory kc-down KC_TARGET=local KC_PROJECT=$(KC_PROJECT) $(if $(PIECE),PIECE=$(PIECE))

local-delete: build/kind-aws.yml
	$(KE) delete

# The website of the login, as on EKS (k8s/web: ForeverLauncher's manifests at WEB_TAG), its ALB Ingress included:
# kind-aws's ALB stand-in serves it on 127.0.0.1:$(LOCAL_WEB_PORT) (local/kind-aws.yml). Its forever-env is the main
# group's first realm's ($(BASES)/<realm> renders it from flavor.env and realm.env) with local/local.env's values over
# it, named forever-env as the website reads it (the LTR's realms carry a -<ruleset> suffix), in the login's namespace
# and the realm's; its SOAP password comes from secrets.env. Its Role, which EKS grants in the login's namespace, is
# also granted in the realm's, where on this machine the realm it manages runs.
local-web: realms build/site.sed
	@cm=$$($(RENDER) $(BASES)/$(LOCAL_FIRST) | \
	  yq -o=json 'select(.kind == "ConfigMap" and (.metadata.name == "forever-env" or .metadata.name == "forever-env-*"))'); \
	  [ -n "$$cm" ] || { echo "no forever-env ConfigMap in $(BASES)/$(LOCAL_FIRST)" >&2; exit 1; }; \
	  for ns in $(KC_NS) $(LOCAL_MAIN_NS); do echo "$$cm" | jq --argjson local "$$($(LOCAL_ENV_JSON))" \
	    '.data += $$local | .metadata.name = "forever-env" | del(.metadata.namespace)' | \
	    kubectl --context kind-forever -n $$ns apply -f - >/dev/null; done
	@set -a; . $(SECRETS); set +a; \
	  $(LOCAL_KUBECTL) create secret generic forever-web-secrets --from-literal=SOAP_PASSWORD="$$SOAP_PASSWORD" \
	    --from-literal=CLIENT_IP_SECRET="$${WEB_ORIGIN_SECRET:-local}" \
	    --dry-run=client -o yaml | $(LOCAL_KUBECTL) apply -f - >/dev/null
	@$(LOCAL_WEB_RENDER) | yq 'del(.metadata.namespace)' $(LOCAL_WEB_YQ) | \
	  yq '(select(.kind == "Deployment") | .spec.template.spec.containers[0].env[] | select(.name == "SERVER_NAME") | .value) = "$(LOCAL_WEB_NAME)"' | \
	  $(LOCAL_KUBECTL) apply -f - >/dev/null
	@$(LOCAL_WEB_RENDER) | yq 'select(.kind == "Role" or .kind == "RoleBinding") | .metadata.namespace = "$(LOCAL_MAIN_NS)" | \
	  with(select(.kind == "RoleBinding"); .subjects[].namespace = "$(KC_NS)")' | kubectl --context kind-forever apply -f - >/dev/null
	@$(LOCAL_KUBECTL) rollout status deploy/web --timeout=300s
	@echo "website on http://localhost:$(LOCAL_WEB_PORT)"

# The login API also on 127.0.0.1:$(LOCAL_LOGIN_PORT), for a machine where another tool holds 8081: a second load
# balancer Service to the same pods, as kind-aws publishes each Service's port on this machine.
local-login:
	@printf '%s\n' 'apiVersion: v1' 'kind: Service' 'metadata: { name: login-local }' 'spec:' \
	  '  type: LoadBalancer' '  loadBalancerClass: service.k8s.aws/nlb' \
	  '  selector: { kind-compose/project: $(KC_NAME), kind-compose/service: login }' \
	  '  ports: [{ name: rest, port: $(LOCAL_LOGIN_PORT), targetPort: 8081 }]' | $(LOCAL_KUBECTL) apply -f - >/dev/null
	@echo "login API on https://127.0.0.1:$(LOCAL_LOGIN_PORT) (and 8081)"

# The cluster and its stand-ins (RDS, S3, Pod Identity, the NLB class, the gpu node group, metrics-server). RDS's
# master password is secrets.env's, as on AWS.
local-cluster: kind-compose-version build/kind-aws.yml
	@set -a; . $(SECRETS); set +a; $(KE) create

# kind-compose KC_MIN_VERSION or later (plugin exec, the lock's format), and kind-aws at the lock's version: fetched and
# verified when this machine lacks it, and an error, not a new pin, when the lock does not answer the requirement.
kind-compose-version:
	@v=$$($(KCOMPOSE) version 2>/dev/null | awk '{print $$NF}'); \
	  [ -n "$$v" ] || { echo "no $(KCOMPOSE): brew install blairham/tap/kind-compose" >&2; exit 1; }; \
	  [ "$$(printf '%s\n%s\n' $(KC_MIN_VERSION) "$${v#v}" | sort -V | head -1)" = $(KC_MIN_VERSION) ] || \
	  { echo "$(KCOMPOSE) $$v is older than $(KC_MIN_VERSION): brew upgrade kind-compose" >&2; exit 1; }
	@$(KCOMPOSE) init -locked >/dev/null

ifneq ($(KC_PIECE),)
# The images the piece runs, where the nodes find them. With an ECR SITE_REGISTRY, in kind-aws's ECR stand-in under
# their ECR names, from which every node pulls them as it would from ECR: one in the registry is copied registry to
# registry (with AWS_PROFILE), not pulled into docker and `kind-aws push`ed: that push runs `docker save --platform`,
# which docker's containerd image store refuses for an image whose layers a pull found already on disk (#60), and it
# costs a multi-GB pull. The stand-in listens on 127.0.0.1 at the ecr: section's port (kind-aws's default 5001); an
# image already there is not copied again. With any other (public) registry, GHCR's, the nodes pull from it directly:
# an image there needs nothing. Either way, one only in docker (a branch's build, LOCAL_SERVER_TAG / LOCAL_WEB_TAG) is
# `kind-aws push`ed (ECR) or `kind-aws load`ed into every node from there, and one in neither stops here. A login
# also needs the website's image; the bots' piece has none of the registry's.
local-images: kind-compose-version kc-render build/kind-aws.yml
	@imgs=$$( { $(KC_DOCKER) config --images; $(if $(KC_LOGIN),$(LOCAL_WEB_IMAGE);) } | grep '^$(SITE_REGISTRY)/' | sort -u || true); \
	[ -n "$$imgs" ] || [ -n "$(KC_BOTS)" ] || { echo "no $(SITE_REGISTRY) images in the compose files" >&2; exit 1; }; \
	port=$$(yq '.ecr.port // 5001' build/kind-aws.yml); \
	$(if $(SITE_ECR),aws ecr get-login-password | docker login --username AWS --password-stdin $(SITE_REGISTRY) >/dev/null || exit 1;) \
	local=; \
	for i in $$imgs; do \
	  dst=127.0.0.1:$$port/$${i#$(SITE_REGISTRY)/}; \
	  if [ -n "$(SITE_ECR)" ] && docker buildx imagetools inspect $$dst >/dev/null 2>&1; then echo "$$dst: already there"; \
	  elif docker buildx imagetools inspect $$i >/dev/null 2>&1; then \
	    if [ -n "$(SITE_ECR)" ]; then echo "$$i -> $$dst"; docker buildx imagetools create --prefer-index=false --tag $$dst $$i >/dev/null || exit 1; \
	    else echo "$$i: the nodes pull it"; fi; \
	  elif docker image inspect $$i >/dev/null 2>&1; then local="$$local $$i"; \
	  else echo "$$i is neither in $(SITE_REGISTRY) nor in docker" >&2; exit 1; fi; \
	done; \
	[ -z "$$local" ] || $(KE) $(if $(SITE_ECR),push,load) $$local

# The objects the piece's compose files take as given: its namespace; a group's game-data-sync service account (Pod
# Identity, local/kind-aws.yml); a login's certificates (forever-certs) and the Secret k8s/jobs/rds-init.yaml reads;
# and forever-secrets, all from secrets.env. The certificates are your site's (certs/, `make certs`) when it has them;
# else the remote cluster's forever-certs (read-only there), when this machine has its context (REMOTE_CONTEXT); else
# new ones are made in your site first, so a machine with no remote deployment needs nothing but the site folder.
local-objects: build/site.sed
	@kubectl --context kind-forever create namespace $(KC_NS) --dry-run=client -o yaml | kubectl --context kind-forever apply -f - >/dev/null
	$(if $(KC_GROUP),@$(LOCAL_KUBECTL) create serviceaccount game-data-sync --dry-run=client -o yaml | $(LOCAL_KUBECTL) apply -f - >/dev/null)
	@[ -z "$(KC_LOGIN)" ] || $(LOCAL_KUBECTL) get secret forever-certs >/dev/null 2>&1 || { \
	  if [ ! -f "$(SITE_CERT)" ] && kubectl config get-contexts $(REMOTE_CONTEXT) >/dev/null 2>&1; then \
	    kubectl --context $(REMOTE_CONTEXT) -n $(NAMESPACE) get secret forever-certs -o json | \
	    jq '{apiVersion, kind, type, data, metadata: {name: .metadata.name}}' | $(LOCAL_KUBECTL) apply -f -; \
	  else \
	    [ -f "$(SITE_CERT)" ] || $(FOREVER) certs -site=$(SITE_DIR) || exit 1; \
	    $(call CERTS_SECRET,$(LOCAL_KUBECTL)); \
	  fi; }
	@set -a; . $(SECRETS); set +a; \
	  $(LOCAL_KUBECTL) create secret generic forever-secrets --from-literal=DB_PASSWORD="$$DB_PASSWORD" \
	    --dry-run=client -o yaml | $(LOCAL_KUBECTL) apply -f - >/dev/null; \
	  $(if $(KC_LOGIN),$(LOCAL_KUBECTL) create secret generic rds-admin --from-literal=password="$$RDS_ADMIN_PASSWORD" \
	    --dry-run=client -o yaml | $(LOCAL_KUBECTL) apply -f - >/dev/null;) true
	@echo "objects ready in $(KC_NS)"
endif

# The game data, put in the local bucket of the real one's name, which each group's game-data-sync copies from with
# its Pod Identity credentials, as on EKS. From GAME_DATA=<dir> (the folder you extracted from your client: dbc/,
# maps/, vmaps/, mmaps/; README, "Game data") when given, which needs no AWS; else downloaded once from the real bucket
# (read-only) into build/game-data.
local-data: build/kind-aws.yml
ifneq ($(GAME_DATA),)
	@$(GAME_DATA_CHECK)
	$(KE) s3 sync "$(GAME_DATA)" "s3://$(SITE_DATA_BUCKET)/data"
else
	@mkdir -p build/game-data
	@[ -n "$$(ls -A build/game-data 2>/dev/null)" ] || [ -n "$(AWS_PROFILE)" ] || { echo "no game data: give GAME_DATA=<the folder extracted from your client> (README, \"Game data\")" >&2; exit 1; }
	$(if $(AWS_PROFILE),aws s3 sync "s3://$(SITE_DATA_BUCKET)/data/" build/game-data/ --only-show-errors)
	$(KE) s3 sync build/game-data "s3://$(SITE_DATA_BUCKET)/data"
endif

# The databases and the trinity user on the RDS stand-in: the same Job as on RDS (k8s/jobs/rds-init.yaml), in the
# login's namespace
local-db: build/site.sed
	@$(LOCAL_KUBECTL) delete job rds-init --ignore-not-found >/dev/null
	@$(SUBST) k8s/jobs/rds-init.yaml | $(NO_TOKENS) | yq 'del(.metadata.namespace)' | $(LOCAL_KUBECTL) apply -f - >/dev/null
	@$(LOCAL_KUBECTL) wait --for=condition=complete job/rds-init --timeout=180s

# --- Forever Control (app/) ------------------------------------------------------------------------------------------
# The desktop app deploys from the checkout it was built in. Its look is the launcher's own files, from the launcher
# release the website offers (LAUNCHER_TAG), or from a checkout: LAUNCHER_DIR=../ForeverLauncher
LAUNCHER_DIR  ?=
# The checkout the app deploys from until another is chosen in it
DEPLOY_DIR    ?= $(CURDIR)
APP_LAUNCHER  := $(shell sed -n 's/^LAUNCHER_TAG=//p' versions.env)
TAURI         := npx --yes @tauri-apps/cli@2.13.1

.PHONY: app app-build app-dev app-shared app-ca app-test
app: app-build app-ca
	open "app/src-tauri/target/release/bundle/macos/Forever Control.app"
app-build: app-shared
	cd app && FOREVER_DEPLOY_DIR="$(DEPLOY_DIR)" $(TAURI) build --bundles app
app-dev: app-shared app-ca
	cd app && FOREVER_DEPLOY_DIR="$(DEPLOY_DIR)" $(TAURI) dev
app-test: app-shared
	go test ./...
	cd app/src-tauri && cargo test

# docs/cli.md, from the commands' own help (a test fails while it is out of date)
.PHONY: docs
docs:
	UPDATE_CLI_REFERENCE=1 go test ./command -run TestCLIReferenceIsCurrent -count=1

app-shared:
	@rm -rf build/launcher app/ui/shared app/src-tauri/icons && mkdir -p build/launcher app/ui/shared
	@if [ -n "$(LAUNCHER_DIR)" ]; then mkdir -p build/launcher/app/src-tauri && cp -R "$(LAUNCHER_DIR)/app/ui" build/launcher/app/ && cp -R "$(LAUNCHER_DIR)/app/src-tauri/icons" build/launcher/app/src-tauri/; \
	else curl -fsSL "https://codeload.github.com/ForeverCoreProject/ForeverLauncher/tar.gz/refs/tags/$(APP_LAUNCHER)" | tar -xz --strip-components=1 -C build/launcher; fi
	@cp -R build/launcher/app/ui/style.css build/launcher/app/ui/login.css build/launcher/app/ui/art app/ui/shared/
	@cp -R build/launcher/app/src-tauri/icons app/src-tauri/icons

# The certificate (public) the login server's TLS is checked against: your site's own CA (make certs) when it has one,
# else the launcher's build variable (FOREVER_CA_CERT in LAUNCHER_CA_REPO, which you need read access to)
LAUNCHER_CA_REPO ?= ForeverCoreProject/ForeverLauncher
app-ca:
	@test -f "$(SITE_DIR)/forever_root_ca.crt" || { \
	  if [ -f "$(SITE_CA)" ]; then cp "$(SITE_CA)" "$(SITE_DIR)/forever_root_ca.crt"; \
	  else c=$$(gh variable get FOREVER_CA_CERT -R $(LAUNCHER_CA_REPO)) && printf '%s\n' "$$c" > "$(SITE_DIR)/forever_root_ca.crt"; fi && \
	  echo "wrote $(SITE_DIR)/forever_root_ca.crt"; }
