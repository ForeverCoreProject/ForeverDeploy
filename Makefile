# Forever deploy: every flavor, realm, website and launcher version, from this repo.
# Nothing here builds images (ForeverCore and ForeverLauncher do); everything here deploys them.
#
#   make diff            what an apply would change: the login, bots, every realm group and realm, the website
#   make apply           diff, confirm, apply all of it (CONTEXT=kind-forever: the same on this machine's kind cluster)
#   make realm-diff      one realm (REALM=wow-forever-live/normal by default) or one realm group's shared parts (REALM=wow-forever-live)
#   make realm-apply     one realm; a world server restart kicks its players: check who is online first
#   make realm-jobs      a realm group's one-shot Jobs (REALM=wow-forever-live: game-data-sync)
#   make realm-pull      copy settings edited in the cluster (admin API, Bots tab, news) back into the repo
#   SERVER_TAG=<tag>     with CONTEXT=kind-forever: try a server build (every world server and bnetserver at <tag>)
#   make secrets-copy    the realms' Secret (forever-secrets) from the namespace wow-forever-login into each realm namespace
#   make web-diff        the website only
#   make web-apply
#   make login-diff      the central login's shared parts (k8s/login: the way in for realms outside the cluster)
#   make login-apply
#   make bots-diff       the bots' chat model, shared by every realm (k8s/bots, namespace bots)
#   make bots-apply
#   make bots-jobs       re-run bot-chat-pull (downloads the model)
#   make bots-move       one time: bot-chat from the forever namespace to bots
#   make versions        every pinned version in one table
#   make tf-plan         terraform (AWS_PROFILE is set for you)
#   make compose-config  the realm as compose services, fully resolved
#   make kc-dry-run      the realm through kind-compose onto EKS, server-side dry run (KC_TARGET=local: this machine)
#   make gitops          write what Argo CD and Kargo read into your site repo (SITE_DIR), then check it against make render
#   make gitops-check    only the check
#   make kargo-login     the kargo CLI for this cluster (tools/bin/kargo, config in .kargo/), logged in as the Kargo admin
#   make kargo-stop      close its port-forward to kargo-api
#   make app             Forever Control (app/): realms, deploys and accounts in a window, for server administrators
#   make local-up        the realm on an EKS-shaped kind cluster on this machine (local/kind-eks.yml)

SHELL        := /bin/bash
.SHELLFLAGS  := -eu -o pipefail -c
CONTEXT      ?= forever
# the login's namespace: bnetserver, the website, the login database tunnel (k8s/login, k8s/web)
NAMESPACE    ?= wow-forever-login
REALM        ?= $(if $(filter kind-forever,$(CONTEXT)),wow-forever-ltr/normal,wow-forever-live/normal)
FLAVOR       := $(shell sed -n 's/^FLAVOR=//p' realms/$(REALM)/realm.env 2>/dev/null)
# Your site: the account-specific values (site.env), the passwords (secrets.env) and terraform's backend and
# variables (backend.hcl, terraform.tfvars), all outside git. Templates: *.example in this repo (README, "Your site").
SITE_DIR     ?= $(HOME)/.config/forever/eks
SITE         := $(SITE_DIR)/site.env
SECRETS      ?= $(SITE_DIR)/secrets.env
-include $(SITE)
# Every SITE_* token in the repo is replaced with its site.env value on the way out; a token left over is an error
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
RENDER       = render_() { $(KUSTOMIZE) "$$1" | $(SUBST) | $(NO_TOKENS) $(if $(SERVER_TAG),| sed -E 's\#(/forever-trinitycore):[^ "]+\#\1:$(SERVER_TAG)\#'); }; render_
KUBECTL      := kubectl --context $(CONTEXT) -n $(NAMESPACE)
# the old namespace, where the live bot-chat and world server are until the realms move
OLD_KUBECTL  := kubectl --context $(CONTEXT) -n forever
# Jobs are one-shots (immutable, and re-running game-data-sync re-copies the game data): never in a normal apply
NO_JOBS      := yq 'select(.kind != "Job")'
ONLY_JOBS    := yq 'select(.kind == "Job")'
# compose and kind-compose read the env files with their tokens already replaced (build/env/)
ENV_SOURCES  := versions.env flavors/$(FLAVOR)/versions.env flavors/$(FLAVOR)/flavor.env \
                realms/$(REALM)/versions.env realms/$(REALM)/realm.env
ENV_FILES    = $(foreach f,$(ENV_SOURCES),--env-file build/env/$(subst /,_,$(f))) --env-file $(SITE) --env-file $(SECRETS)
# A realm is realms/<group>/<ruleset>/ (realm.env, overrides/, versions.env): world server world-<ruleset> in the
# namespace <group>. Realms with ENABLED=0 in their realm.env are stubs: described, never rendered or applied.
# CLUSTER=local in a realm.env: a realm of this machine's kind cluster alone (the LTR). With CONTEXT=kind-forever only
# those realms are rendered and applied; on any other cluster never.
REALMS_ALL   := $(foreach f,$(wildcard realms/*/*/realm.env),$(if $(shell grep -qx 'ENABLED=0' $(f) && echo off),,$(patsubst realms/%/realm.env,%,$(f))))
REALMS_LOCAL := $(foreach r,$(REALMS_ALL),$(if $(shell grep -qx 'CLUSTER=local' realms/$(r)/realm.env && echo on),$(r)))
REALMS       := $(if $(filter kind-forever,$(CONTEXT)),$(REALMS_LOCAL),$(filter-out $(REALMS_LOCAL),$(REALMS_ALL)))
GROUPS       := $(sort $(foreach r,$(REALMS),$(firstword $(subst /, ,$(r)))))
STUBS        := $(patsubst realms/%/realm.env,%,$(foreach f,$(wildcard realms/*/realm.env realms/*/*/realm.env),$(if $(shell grep -qx 'ENABLED=0' $(f) && echo on),$(f))))
# the realms' objects carry their own namespaces
RKUBECTL     := kubectl --context $(CONTEXT)
REALM_GROUP   = $(firstword $(subst /, ,$(REALM)))
REALM_RULESET = $(word 2,$(subst /, ,$(REALM)))

export AWS_PROFILE AWS_REGION

# Rebuilt on every run: with CONTEXT=kind-forever, local/site.env's addresses (127.0.0.1) come first and win
build/site.sed: $(SITE) FORCE
	@test -f $(SITE) || { echo "no $(SITE): copy site.env.example there and fill it in" >&2; exit 1; }
	@mkdir -p build && { $(if $(filter kind-forever,$(CONTEXT)),sed -n 's/^\(SITE_[A-Z_]*\)=\(.*\)$$/s|\1|\2|g/p' local/site.env;) \
	  sed -n 's/^\(SITE_[A-Z_]*\)=\(.*\)$$/s|\1|\2|g/p' $(SITE); } > $@.tmp && \
	  { cmp -s $@.tmp $@ && rm $@.tmp || mv $@.tmp $@; }

.PHONY: FORCE
FORCE:

# Argo CD and Kargo (README, "Deploying with Argo CD and Kargo"): SITE_DIR must be your private site repo. GITOPS_REF: the
# commit of this repo it deploys (pushed; default origin/main).
GITOPS_REF ?= origin/main
.PHONY: gitops gitops-check
gitops:
	@git fetch -q origin
	@python3 tools/gitops.py write --site $(SITE_DIR) --ref $(GITOPS_REF)
	@python3 tools/gitops.py check --site $(SITE_DIR)
	@git -C $(SITE_DIR) status --short gitops .gitmodules

gitops-check:
	@python3 tools/gitops.py check --site $(SITE_DIR)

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
	@for f in $(ENV_SOURCES); do $(SUBST) $$f > build/env/$$(echo $$f | tr / _); done

.PHONY: help render diff apply realm-diff realm-apply realm-jobs realm-pull secrets-copy web-diff web-apply versions \
        tf-init tf-plan tf-apply compose-config compose-up compose-down kc-dry-run login-diff login-apply bots-diff bots-apply bots-jobs bots-move

help:
	@sed -n 's/^#   //p' Makefile

render: build/site.sed
	@mkdir -p build
	@for r in $(GROUPS) $(REALMS); do f=build/realm-$$(echo $$r | tr / -).yaml; $(RENDER) k8s/realms/$$r > $$f; echo $$f; done
	@$(WEB_RENDER) > build/web.yaml; echo build/web.yaml
	@$(LOGIN_RENDER) > build/login.yaml; echo build/login.yaml
	@$(RENDER) k8s/bots > build/bots.yaml; echo build/bots.yaml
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
realm-diff: build/site.sed
	@$(if $(filter $(REALM_GROUP),$(foreach r,$(REALMS),$(firstword $(subst /, ,$(r))))),:,echo "realm $(REALM) is not one of $(CONTEXT)'s ($(REALMS)): the LTR (CLUSTER=local) is kind-forever's alone" >&2; exit 1)
	@! grep -qsx 'ENABLED=0' realms/$(REALM)/realm.env || { echo "realm $(REALM) is a stub (ENABLED=0)"; exit 1; }
	@echo "== $(if $(REALM_RULESET),realm $(REALM) (world-$(REALM_RULESET)),realm group $(REALM): its shared parts) in $(REALM_GROUP)"
	@if kubectl --context $(CONTEXT) get namespace $(REALM_GROUP) >/dev/null 2>&1; then \
	  $(RENDER) k8s/realms/$(REALM) | $(NO_JOBS) | $(RKUBECTL) diff -f - || [ $$? -eq 1 ]; \
	else echo "namespace $(REALM_GROUP) does not exist yet; an apply creates all of:"; \
	  $(RENDER) k8s/realms/$(REALM) | $(NO_JOBS) | yq '"  " + .kind + " " + .metadata.name' | grep -v '^---$$'; fi

realm-apply: no-old-layout build/site.sed
	@$(if $(filter $(REALM_GROUP),$(foreach r,$(REALMS),$(firstword $(subst /, ,$(r))))),:,echo "realm $(REALM) is not one of $(CONTEXT)'s ($(REALMS)): the LTR (CLUSTER=local) is kind-forever's alone" >&2; exit 1)
	@! grep -qsx 'ENABLED=0' realms/$(REALM)/realm.env || { echo "realm $(REALM) is a stub (ENABLED=0)"; exit 1; }
	@[ -n "$${CONFIRMED:-}" ] || { $(MAKE) --no-print-directory realm-diff; read -r -p "Apply $(REALM)? [y/N] " a; [ "$$a" = y ]; }
	@$(RENDER) k8s/realms/$(REALM) | $(NO_JOBS) | $(RKUBECTL) apply -f -

# Re-runs a realm group's one-shot Jobs (REALM=wow-forever-live: game-data-sync); JOB=<name> for one. A Job is immutable, so
# the old one is replaced.
realm-jobs: build/site.sed
	@$(if $(filter $(REALM_GROUP),$(foreach r,$(REALMS),$(firstword $(subst /, ,$(r))))),:,echo "realm $(REALM) is not one of $(CONTEXT)'s ($(REALMS)): the LTR (CLUSTER=local) is kind-forever's alone" >&2; exit 1)
	@mkdir -p build
	@$(RENDER) k8s/realms/$(REALM_GROUP) | $(ONLY_JOBS) | yq 'select("$(JOB)" == "" or .metadata.name == "$(JOB)")' > build/jobs.yaml
	@for j in $$(yq '.metadata.name' build/jobs.yaml | grep -v '^---$$'); do $(RKUBECTL) -n $(REALM_GROUP) delete job "$$j" --ignore-not-found; done
	@$(RKUBECTL) apply -f build/jobs.yaml

# The realms' database password: created by hand in the namespace wow-forever-login (README, "Your site"), copied from there
secrets-copy:
	@for g in $(GROUPS); do \
	  $(KUBECTL) get secret forever-secrets -o json | jq '{apiVersion, kind, type, data, metadata: {name: .metadata.name}}' | \
	    $(RKUBECTL) -n $$g apply -f - >/dev/null && echo "forever-secrets in $$g"; done

realm-pull:
	@$(RKUBECTL) -n $(REALM_GROUP) get cm overrides-$(REALM_RULESET) -o json | jq -j '.data["worldserver.conf"]' > realms/$(REALM)/overrides/worldserver.conf
	@m=$$($(RKUBECTL) -n $(REALM_GROUP) get cm forever-env-$(REALM_RULESET) -o json | jq -r '.data.BOT_BRIDGE_MODEL'); \
	  sed -i '' "s|^BOT_BRIDGE_MODEL=.*|BOT_BRIDGE_MODEL=$$m|" realms/$(REALM)/realm.env
	@$(KUBECTL) get cm forever-breaking-news -o json | jq -j '.data["breaking_news.txt"]' > website/breaking-news.txt
	@git status --short realms/$(REALM) website

# --- website ---------------------------------------------------------------------------------------------------------
# The login's render: on kind-forever its bnetserver names the first realm after the LTR's (it keeps realm 70's row
# in step with its own settings, which are the live group's first realm)
LTR_FIRST     := realms/wow-forever-ltr/normal/realm.env
LTR_NAME      := $(shell sed -n 's/^REALM_NAME=//p' $(LTR_FIRST))
LOGIN_RENDER  = $(RENDER) k8s/login $(if $(filter kind-forever,$(CONTEXT)),| yq '(select(.kind == "ConfigMap" and .metadata.name == "forever-env") | .data.REALM_NAME) = "$(LTR_NAME)"')
# The website's render: on kind-forever it manages the LTR's first realm instead of the live group's
WEB_RENDER    = $(RENDER) k8s/web $(if $(filter kind-forever,$(CONTEXT)),| sed 's/wow-forever-live/wow-forever-ltr/g')
web-diff: build/site.sed
	@echo "== website"
	@$(call diff_or_list_web)

web-apply: no-old-layout build/site.sed
	@[ -n "$${CONFIRMED:-}" ] || { $(MAKE) --no-print-directory web-diff; read -r -p "Apply the website? [y/N] " a; [ "$$a" = y ]; }
	@$(WEB_RENDER) | $(KUBECTL) apply -f -

# --- the central login ----------------------------------------------------------------------------------------------
# What every realm on the login shares, wherever it runs (k8s/login). Applying it restarts no realm.
login-diff: build/site.sed
	@echo "== login"
	@$(call diff_or_list_login)

login-apply: no-old-layout build/site.sed
	@[ -n "$${CONFIRMED:-}" ] || { $(MAKE) --no-print-directory login-diff; read -r -p "Apply the login's shared parts? [y/N] " a; [ "$$a" = y ]; }
	@$(LOGIN_RENDER) | $(KUBECTL) apply -f -

# An authenticator on an administrator's account, which the admin page requires (tools/authenticator.py). Asks first.
.PHONY: authenticator
authenticator:
	@[ -n "$(EMAIL)" ] || { echo "usage: make authenticator EMAIL=<account e-mail>"; exit 1; }
	@python3 tools/authenticator.py --context "$(CONTEXT)" "$(EMAIL)"

# --- the bots' chat model -------------------------------------------------------------------------------------------
# bot-chat in its own namespace, shared by every realm (k8s/bots). Applying it restarts no realm.
BOTS_KUBECTL := kubectl --context $(CONTEXT) -n bots
bots-diff: build/site.sed
	@echo "== bots"
	@if kubectl --context $(CONTEXT) get namespace bots >/dev/null 2>&1; then \
	  $(RENDER) k8s/bots | $(NO_JOBS) | $(BOTS_KUBECTL) diff -f - || [ $$? -eq 1 ]; \
	else echo "namespace bots does not exist yet; an apply creates all of:"; \
	  $(RENDER) k8s/bots | $(NO_JOBS) | yq '"  " + .kind + " " + .metadata.name' | grep -v '^---$$'; fi

bots-apply: build/site.sed
	@[ -n "$${CONFIRMED:-}" ] || { $(MAKE) --no-print-directory bots-diff; read -r -p "Apply the bots' chat model? [y/N] " a; [ "$$a" = y ]; }
	@$(RENDER) k8s/bots | $(NO_JOBS) | $(BOTS_KUBECTL) apply -f -

# One-time move of bot-chat from the forever namespace to bots (README, "The bots' namespace"). The GPU node has one
# GPU, so the old Ollama stops first; the bots fall back to their built-in lines until the new one has the model
# (a few minutes: the model is downloaded again). No world server restarts. Then the old one's Job and volume go.
bots-move: build/site.sed
	@$(MAKE) --no-print-directory bots-diff
	@read -r -p "Move bot-chat from forever to bots on $(CONTEXT)? [y/N] " a; [ "$$a" = y ]
	$(OLD_KUBECTL) scale deployment bot-chat --replicas=0
	$(MAKE) --no-print-directory bots-apply CONFIRMED=1
	$(BOTS_KUBECTL) rollout status deployment bot-chat --timeout=15m
	$(MAKE) --no-print-directory bots-jobs
	$(BOTS_KUBECTL) wait --for=condition=complete job/bot-chat-pull --timeout=30m
	@# a Service cannot change from ClusterIP to ExternalName in place
	$(OLD_KUBECTL) delete service bot-chat
	$(RENDER) k8s/login | yq 'select(.kind == "Service" and .metadata.name == "bot-chat") | .metadata.namespace = "forever"' | $(OLD_KUBECTL) apply -f -
	$(OLD_KUBECTL) delete deployment bot-chat --ignore-not-found
	$(OLD_KUBECTL) delete job bot-chat-pull --ignore-not-found
	$(OLD_KUBECTL) delete pvc bot-chat-models --ignore-not-found

bots-jobs: build/site.sed
	@mkdir -p build
	@$(RENDER) k8s/bots | $(ONLY_JOBS) > build/bots-jobs.yaml
	@$(BOTS_KUBECTL) delete job bot-chat-pull --ignore-not-found
	@$(BOTS_KUBECTL) apply -f build/bots-jobs.yaml

# --- versions --------------------------------------------------------------------------------------------------------
versions:
	@grep -H '^[A-Z_]*\(TAG\|IMAGE\)=' versions.env flavors/*/versions.env realms/*/versions.env | \
	  sed 's/:/ /; s/=$$/=(not-built)/; s/=/ /' | column -t
	@[ -z "$(STUBS)" ] || echo "stub realms (ENABLED=0, never applied): $(STUBS)"
	@echo "website-manifests $$(grep -o 'ref=[0-9a-f]*' k8s/web/kustomization.yaml)"
	@jq -r '.[] | "addon \(.repo)\(if .asset then ":\(.asset)" else "" end) \(.tag // "latest")"' website/sources.json | column -t

# --- terraform -------------------------------------------------------------------------------------------------------
tf-init:
	terraform -chdir=terraform init -reconfigure -backend-config=$(SITE_DIR)/backend.hcl
# The RDS master password comes from secrets.env (RDS_ADMIN_PASSWORD); without it a plan would clear it
TF := set -a; . $(SECRETS); set +a; TF_VAR_db_master_password="$$RDS_ADMIN_PASSWORD" TF_CLI_ARGS_plan="-var-file=$(SITE_DIR)/terraform.tfvars" TF_CLI_ARGS_apply="-var-file=$(SITE_DIR)/terraform.tfvars" terraform -chdir=terraform
tf-plan:
	@$(TF) plan
tf-apply:
	@$(TF) apply

# --- compose ---------------------------------------------------------------------------------------------------------
COMPOSE := docker compose --project-directory compose $(ENV_FILES) -f compose/docker-compose.yml

compose-config: site-env
	@REALM=$(REALM) $(COMPOSE) config
# The realm on this machine (a local MySQL: COMPOSE_PROFILES=local-db)
compose-up: site-env
	REALM=$(REALM) $(COMPOSE) up -d
compose-down: site-env
	REALM=$(REALM) $(COMPOSE) down

# --- kind-compose ----------------------------------------------------------------------------------------------------
# The realm as compose services on a cluster (compose/kind-compose.yml): KC_TARGET=eks is the live cluster, local the
# same cluster's shape on this machine. kc-up and kc-down refuse eks: that cut-over from the kustomize objects is not
# decided (README.md, "kind-compose"); local runs it end to end (make local-up).
KCOMPOSE  ?= go run github.com/blairham/kind-compose/cmd/kind-compose@v0.2.0
KC_TARGET ?= eks
KC_ENV     = $(ENV_FILES) --env-file build/env/params.env $(if $(filter local,$(KC_TARGET)),$(LOCAL_ENV_FILES))
# the local target also runs the bots' model on this Mac's GPU (llama-gpu, docker-compose.eks.yml; LOCAL_MODEL=0 leaves
# it out), and its login is this machine's own or the live one (docker-compose.login-own.yml, -live.yml)
LOCAL_LOGIN ?= own
LOCAL_MODEL ?= 1
ifeq ($(filter own live,$(LOCAL_LOGIN)),)
$(error LOCAL_LOGIN must be own or live, not "$(LOCAL_LOGIN)")
endif
# LOCAL_SERVER_TAG=<tag>: run the local realms on that server image (one in docker, e.g. a branch's build) instead of the
# pinned release
LOCAL_SERVER_TAG ?=
LOCAL_ENV_FILES = --env-file local/local.env --env-file local/login-$(LOCAL_LOGIN).env --env-file build/env/local-tag.env
KC_PROFILES = $(if $(filter local,$(KC_TARGET)),$(if $(filter 1,$(LOCAL_MODEL)),-profile local-gpu))
KC_COMPOSE  = ../compose/docker-compose.yml, ../compose/docker-compose.eks.yml$(if $(filter local,$(KC_TARGET)),$(comma) ../compose/docker-compose.login-$(LOCAL_LOGIN).yml)
comma      := ,
KC         = REALM=$(REALM) $(KCOMPOSE) -c build/kind-compose.yml -target $(KC_TARGET) $(KC_ENV) $(KC_PROFILES)

.PHONY: kc-render kc-up kc-down kc-ps local-up local-login local-down local-delete local-cluster local-images local-objects \
        local-data local-db local-web local-login-db local-login-db-stop local-realm-id local-model kind-eks-version

# build/kind-compose.yml and build/env/: the targets and env files with your site's values filled in
kc-render: site-env
	@$(SUBST) compose/kind-compose.yml | $(NO_TOKENS) | \
	  sed 's#compose: \[docker-compose.yml, docker-compose.eks.yml\]#compose: [$(KC_COMPOSE)]#' \
	  > build/kind-compose.yml
	@$(SUBST) k8s/server/eks/params.env > build/env/params.env
	@{ [ -z "$(LOCAL_SERVER_TAG)" ] || printf 'WORLDSERVER_TAG=%s\nBNETSERVER_TAG=%s\n' "$(LOCAL_SERVER_TAG)" "$(LOCAL_SERVER_TAG)"; } > build/env/local-tag.env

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

# --- local: the forever EKS cluster's shape on this machine (local/kind-eks.yml, built by kind-eks) ------------------
#   make local-up        cluster, images, objects, game data, databases, the realms through kind-compose, the bots' model
#                        LOCAL_LOGIN=own (default): one login and two realms, all on this machine, plus the website on
#                        127.0.0.1:8088 for its accounts. LOCAL_LOGIN=live: the test realm alone, on the live login
#                        LOCAL_SERVER_TAG=<tag>, LOCAL_WEB_TAG=<tag>: another server or website image;
#                        LOCAL_MODEL=0: without the bots' model
#   make local-down      the realm's services and the login tunnel (the cluster, its databases and data stay)
#   make local-delete    the whole cluster (and its kind-forever context)
# kind-eks itself: brew install blairham/tap/kind-eks (or KIND_EKS=<path> for a checkout's build), 0.2.0 or later for
# its ECR and ALB stand-ins (kind-eks-version checks)
KIND_EKS       ?= kind-eks
KE              = $(KIND_EKS) -c build/kind-eks.yml
LOCAL_KUBECTL  := kubectl --context kind-forever -n $(NAMESPACE)
LOCAL_COMPOSE   = docker compose --project-directory compose $(ENV_FILES) --env-file build/env/params.env \
                  $(LOCAL_ENV_FILES) -f compose/docker-compose.yml -f compose/docker-compose.eks.yml \
                  -f compose/docker-compose.login-$(LOCAL_LOGIN).yml
# The objects the compose files name as external: on EKS the kustomize overlay made them; here the same ones
LOCAL_OBJECTS  := select((.kind == "PersistentVolumeClaim") or (.kind == "ServiceAccount") or \
                  (.kind == "ConfigMap" and .metadata.name == "overrides"))
# The website on this machine: its image (from k8s/web, WEB_TAG), its port on 127.0.0.1, the name it shows, and
# local/local.env as a JSON object (its values go over the realm's forever-env; not the test realm's own REALM_*)
# LOCAL_WEB_TAG=<tag>: another website image (one in docker, e.g. a branch's build) instead of the pinned release
LOCAL_WEB_TAG  ?=
LOCAL_WEB_RENDER = $(RENDER) k8s/web $(if $(LOCAL_WEB_TAG),| sed -E 's\#(/forever-web):[^ "]+\#\1:$(LOCAL_WEB_TAG)\#')
LOCAL_WEB_IMAGE = $(LOCAL_WEB_RENDER) | yq 'select(.kind == "Deployment") | .spec.template.spec.containers[0].image'
LOCAL_WEB_PORT ?= 8088
LOCAL_WEB_NAME ?= Forever (local)
# LOCAL_LOGIN=own: a second port for the bnetserver's login API (the launcher's login). The game Service publishes it on
# 8081, which another tool on this machine may already hold (kind-eks cannot tell: blairham/kind-eks#11). From #20.
LOCAL_LOGIN_PORT ?= 18081
LOCAL_ENV_JSON  = grep -E '^[A-Z_]+=' local/local.env | grep -v '^REALM_' | jq -R 'capture("^(?<k>[A-Z_]+)=(?<v>.*)$$") | {(.k): .v}' | jq -s add
# The live login's database from this machine: a kubectl port-forward (your own cluster credentials) to the live
# login-db-tunnel (k8s/login) on 127.0.0.1:$(LOCAL_LOGIN_DB_PORT), kept up by a loop while the realm runs, and the login-db
# Service in the kind cluster pointing at that port. Pods reach this Mac's loopback at LOCAL_HOST_IP (colima's
# host.lima.internal).
LOCAL_LOGIN_DB_PORT ?= 13306
LOCAL_HOST_IP       ?= $(shell colima ssh -- getent hosts host.lima.internal 2>/dev/null | awk '{print $$1}')
LOGIN_DB_PID        := build/login-db-tunnel.pid

# Rebuilt every time: LOCAL_WEB_PORT is a make variable, which no file's date records
.PHONY: build/kind-eks.yml
build/kind-eks.yml: local/kind-eks.yml build/site.sed
	@$(SUBST) local/kind-eks.yml | sed 's/LOCAL_WEB_PORT/$(LOCAL_WEB_PORT)/' | $(NO_TOKENS) > $@

local-up: local-realm-id local-cluster local-images local-objects local-data local-db $(if $(filter live,$(LOCAL_LOGIN)),local-login-db)
	@# switching from LOCAL_LOGIN=own: its login and second realm are not in this mode's services, and kc-up leaves them
	@# running, where they share the game port with this realm
	$(if $(filter live,$(LOCAL_LOGIN)),-@$(LOCAL_KUBECTL) delete statefulset bnetserver realm-keep-online worldserver-test --ignore-not-found)
	$(MAKE) --no-print-directory kc-up KC_TARGET=local
	$(if $(filter own,$(LOCAL_LOGIN)),$(MAKE) --no-print-directory local-web local-login)
	$(if $(filter 1,$(LOCAL_MODEL)),$(MAKE) --no-print-directory local-model)

local-down:
	$(MAKE) --no-print-directory kc-down KC_TARGET=local
	$(MAKE) --no-print-directory local-login-db-stop

local-delete: build/kind-eks.yml local-login-db-stop
	$(KE) delete

# The local realm registers in the live realm list: its id must be no other realm's, or its worldserver would take
# that realm's row over (and hand players this machine's address for it)
local-realm-id:
	@id=$$(sed -n 's/^REALM_ID=//p' local/local.env); [ -n "$$id" ] || { echo "no REALM_ID in local/local.env" >&2; exit 1; }; \
	  for r in realms/*/realm.env; do \
	    [ "$$(sed -n 's/^REALM_ID=//p' $$r)" != "$$id" ] || { echo "local/local.env REALM_ID=$$id is $$r's: pick another" >&2; exit 1; }; \
	  done

# The way in to the live login's database (see LOCAL_LOGIN_DB_PORT). Read-only on the live cluster: it only opens a
# port-forward to login-db-tunnel, which make login-apply deploys.
local-login-db: build/site.sed
	@[ -n "$(LOCAL_HOST_IP)" ] || { echo "cannot find this Mac's address from colima (host.lima.internal): set LOCAL_HOST_IP" >&2; exit 1; }
	@$(KUBECTL) get deploy/login-db-tunnel >/dev/null 2>&1 || \
	  { echo "no login-db-tunnel in the live cluster: make login-apply first (it restarts no realm)" >&2; exit 1; }
	@mkdir -p build
	@if [ -f $(LOGIN_DB_PID) ] && kill -0 $$(cat $(LOGIN_DB_PID)) 2>/dev/null; then echo "login tunnel already running"; else \
	  nohup sh -c 'while :; do $(KUBECTL) port-forward --address 127.0.0.1 deploy/login-db-tunnel $(LOCAL_LOGIN_DB_PORT):3306; sleep 2; done' \
	    > build/login-db-tunnel.log 2>&1 & echo $$! > $(LOGIN_DB_PID); fi
	@for i in $$(seq 30); do nc -z 127.0.0.1 $(LOCAL_LOGIN_DB_PORT) 2>/dev/null && break; sleep 1; done; \
	  nc -z 127.0.0.1 $(LOCAL_LOGIN_DB_PORT) || { echo "the login tunnel did not open: build/login-db-tunnel.log" >&2; exit 1; }
	@printf '%s\n' 'apiVersion: v1' 'kind: Service' 'metadata: { name: login-db }' 'spec:' \
	  '  ports: [{ name: mysql, port: 3306, targetPort: $(LOCAL_LOGIN_DB_PORT) }]' '---' \
	  'apiVersion: discovery.k8s.io/v1' 'kind: EndpointSlice' \
	  'metadata: { name: login-db, labels: { kubernetes.io/service-name: login-db } }' 'addressType: IPv4' \
	  'ports: [{ name: mysql, port: $(LOCAL_LOGIN_DB_PORT) }]' 'endpoints: [{ addresses: ["$(LOCAL_HOST_IP)"] }]' \
	  | $(LOCAL_KUBECTL) apply -f - >/dev/null
	@echo "live login database on 127.0.0.1:$(LOCAL_LOGIN_DB_PORT), login-db in the cluster"

local-login-db-stop:
	@if [ -f $(LOGIN_DB_PID) ]; then p=$$(cat $(LOGIN_DB_PID)); pkill -P $$p 2>/dev/null || true; kill $$p 2>/dev/null || true; \
	  rm -f $(LOGIN_DB_PID); echo "login tunnel stopped"; fi

# The website of the machine's own login (the live one serves the live login), as on EKS (k8s/web: ForeverLauncher's
# manifests at WEB_TAG), its ALB Ingress included: kind-eks's ALB stand-in serves it on 127.0.0.1:$(LOCAL_WEB_PORT)
# (local/kind-eks.yml). web-local, the Service that published it before kind-eks had one, is removed.
# Its forever-env is the realm's own (k8s/realms/<realm> renders it from flavor.env and realm.env) with
# local/local.env's values over it, the same values kind-compose gives the servers; its SOAP password comes from secrets.env. Its admin API manages kind-compose's StatefulSets only from a
# website release that includes ForeverLauncher #37; before that the Server tab shows the components as unknown.
local-web: build/site.sed
	@$(RENDER) k8s/realms/$(REALM) | yq -o=json 'select(.kind == "ConfigMap" and .metadata.name == "forever-env")' | \
	  jq --argjson local "$$($(LOCAL_ENV_JSON))" '.data += $$local' | $(LOCAL_KUBECTL) apply -f - >/dev/null
	@set -a; . $(SECRETS); set +a; \
	  $(LOCAL_KUBECTL) create secret generic forever-web-secrets --from-literal=SOAP_PASSWORD="$$SOAP_PASSWORD" \
	    --dry-run=client -o yaml | $(LOCAL_KUBECTL) apply -f - >/dev/null
	@$(LOCAL_KUBECTL) delete service web-local --ignore-not-found >/dev/null
	@$(LOCAL_WEB_RENDER) | \
	  yq '(select(.kind == "Deployment") | .spec.template.spec.containers[0].env[] | select(.name == "SERVER_NAME") | .value) = "$(LOCAL_WEB_NAME)"' | \
	  $(LOCAL_KUBECTL) apply -f - >/dev/null
	@$(LOCAL_KUBECTL) rollout status deploy/web --timeout=300s
	@echo "website on http://localhost:$(LOCAL_WEB_PORT)"

# The bots' model: pulled into bot-chat's store (a new cluster has none, and llama-gpu cannot start without it), then
# llama-gpu restarted to load it. BOT_BRIDGE_MODEL from local/local.env when it sets one, else the realm's.
# The bnetserver's login API also on 127.0.0.1:$(LOCAL_LOGIN_PORT), for a machine where another tool holds 8081: a
# second load balancer Service to the same pods, as kind-eks publishes each Service's port on this machine. A launcher
# test build points its login API port at it when 8081 is taken.
local-login:
	@printf '%s\n' 'apiVersion: v1' 'kind: Service' 'metadata: { name: login-local }' 'spec:' \
	  '  type: LoadBalancer' '  loadBalancerClass: service.k8s.aws/nlb' \
	  '  selector: { kind-compose/project: forever, kind-compose/service: bnetserver }' \
	  '  ports: [{ name: rest, port: $(LOCAL_LOGIN_PORT), targetPort: 8081 }]' | $(LOCAL_KUBECTL) apply -f - >/dev/null
	@echo "login API on https://127.0.0.1:$(LOCAL_LOGIN_PORT) (and 8081)"

local-model:
	@model=$$(sed -n 's/^BOT_BRIDGE_MODEL=//p' local/local.env realms/$(REALM)/realm.env | head -1); \
	  [ -n "$$model" ] || { echo "no BOT_BRIDGE_MODEL in local/local.env or realms/$(REALM)/realm.env" >&2; exit 1; }; \
	  $(LOCAL_KUBECTL) wait --for=condition=ready pod -l kind-compose/service=bot-chat --timeout=300s >/dev/null && \
	  $(LOCAL_KUBECTL) exec sts/bot-chat -- ollama pull "$$model" >/dev/null && \
	  $(LOCAL_KUBECTL) delete pod -l kind-compose/service=llama-gpu --wait=false >/dev/null && \
	  echo "$$model is in bot-chat's store; llama-gpu restarted to load it"

# The cluster and its stand-ins (RDS, S3, Pod Identity, the NLB class, the gpu node group, metrics-server). RDS's
# master password is secrets.env's, as on AWS.
local-cluster: kind-eks-version build/kind-eks.yml
	@set -a; . $(SECRETS); set +a; $(KE) create

# kind-eks before 0.2.0 has no alb: section (and before 0.1.0 no ecr:); it would stop at "unknown field" instead of
# saying so. trust came with the ALB stand-in, so it tells them apart.
kind-eks-version:
	@$(KIND_EKS) trust -h >/dev/null 2>&1 || \
	  { echo "$(KIND_EKS) has no ALB stand-in; local/kind-eks.yml needs 0.2.0 or later: brew upgrade kind-eks" >&2; exit 1; }

# The ECR images the realm runs, pulled into docker if missing (needs AWS_PROFILE), then pushed into
# kind-eks's ECR stand-in under the same names, from which every node pulls them as it would from ECR.
local-images: kind-eks-version kc-render build/kind-eks.yml
	@imgs=$$( { REALM=$(REALM) $(LOCAL_COMPOSE) config --images; $(if $(filter own,$(LOCAL_LOGIN)),$(LOCAL_WEB_IMAGE);) } | grep '^$(SITE_REGISTRY)/' | sort -u); \
	[ -n "$$imgs" ] || { echo "no $(SITE_REGISTRY) images in the compose files" >&2; exit 1; }; \
	missing=$$(for i in $$imgs; do docker image inspect $$i >/dev/null 2>&1 || echo $$i; done); \
	if [ -n "$$missing" ]; then \
	  aws ecr get-login-password | docker login --username AWS --password-stdin $(SITE_REGISTRY); \
	  for i in $$missing; do docker pull $$i; done; \
	fi; \
	$(KE) push $$imgs

# The external objects (claims, service account, the overrides ConfigMap), the certificates copied from the live
# cluster's forever-certs Secret (read-only there), and the Secrets k8s/jobs/rds-init.yaml reads, from secrets.env.
local-objects: build/site.sed
	@$(LOCAL_KUBECTL) create namespace $(NAMESPACE) --dry-run=client -o yaml | $(LOCAL_KUBECTL) apply -f - >/dev/null
	@$(RENDER) k8s/realms/$(REALM) | yq '$(LOCAL_OBJECTS)' | $(LOCAL_KUBECTL) apply -f -
	@$(LOCAL_KUBECTL) get secret forever-certs >/dev/null 2>&1 || \
	  $(KUBECTL) get secret forever-certs -o json | \
	  jq '{apiVersion, kind, type, data, metadata: {name: .metadata.name}}' | $(LOCAL_KUBECTL) apply -f -
	@set -a; . $(SECRETS); set +a; \
	  $(LOCAL_KUBECTL) create secret generic forever-secrets --from-literal=DB_PASSWORD="$$DB_PASSWORD" \
	    --dry-run=client -o yaml | $(LOCAL_KUBECTL) apply -f - >/dev/null; \
	  $(LOCAL_KUBECTL) create secret generic rds-admin --from-literal=password="$$RDS_ADMIN_PASSWORD" \
	    --dry-run=client -o yaml | $(LOCAL_KUBECTL) apply -f - >/dev/null
	@echo "objects ready in $(NAMESPACE)"

# The game data: downloaded once from the real bucket (read-only) into build/game-data, then put in the local bucket
# of the same name, which game-data-sync copies from with its Pod Identity credentials, as on EKS.
local-data: build/kind-eks.yml
	@mkdir -p build/game-data
	aws s3 sync "s3://$(SITE_DATA_BUCKET)/data/" build/game-data/ --only-show-errors
	$(KE) s3 sync build/game-data "s3://$(SITE_DATA_BUCKET)/data"

# The databases and the trinity user on the RDS stand-ins: the same Job as on RDS (k8s/jobs/rds-init.yaml), and once more
# for the test realm's own server with LOCAL_LOGIN=own
local-db: build/site.sed
	@$(LOCAL_KUBECTL) delete job rds-init rds-init-test rds-init-live --ignore-not-found >/dev/null
	@$(SUBST) k8s/jobs/rds-init.yaml | $(NO_TOKENS) | $(LOCAL_KUBECTL) apply -f - >/dev/null
	@$(LOCAL_KUBECTL) wait --for=condition=complete job/rds-init --timeout=180s
	@[ "$(LOCAL_LOGIN)" = own ] || { \
	  sed -E -e 's/name: rds-init,/name: rds-init-live,/' -e 's/(EXISTS|ON) (characters|playerbot)([ .])/\1 \2_live\3/' k8s/jobs/rds-init.yaml | \
	    $(SUBST) | $(NO_TOKENS) | $(LOCAL_KUBECTL) apply -f - >/dev/null; \
	  $(LOCAL_KUBECTL) wait --for=condition=complete job/rds-init-live --timeout=180s; }
	@[ "$(LOCAL_LOGIN)" = live ] || { \
	  h=$$(sed -n 's/^TEST_DB_HOST=//p' local/login-own.env) yq '.metadata.name = "rds-init-test" | (.spec.template.spec.containers[0].env[] | select(.name == "DB_HOST") | .value) = strenv(h)' \
	    k8s/jobs/rds-init.yaml | $(LOCAL_KUBECTL) apply -f - >/dev/null; \
	  $(LOCAL_KUBECTL) wait --for=condition=complete job/rds-init-test --timeout=180s; }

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
	python3 -B -m unittest discover tools
	cd app/src-tauri && cargo test

app-shared:
	@rm -rf build/launcher app/ui/shared app/src-tauri/icons && mkdir -p build/launcher app/ui/shared
	@if [ -n "$(LAUNCHER_DIR)" ]; then mkdir -p build/launcher/app/src-tauri && cp -R "$(LAUNCHER_DIR)/app/ui" build/launcher/app/ && cp -R "$(LAUNCHER_DIR)/app/src-tauri/icons" build/launcher/app/src-tauri/; \
	else curl -fsSL "https://codeload.github.com/blairham/ForeverLauncher/tar.gz/refs/tags/$(APP_LAUNCHER)" | tar -xz --strip-components=1 -C build/launcher; fi
	@cp -R build/launcher/app/ui/style.css build/launcher/app/ui/login.css build/launcher/app/ui/art app/ui/shared/
	@cp -R build/launcher/app/src-tauri/icons app/src-tauri/icons

# The certificate (public) the login server's TLS is checked against, from the launcher's build variables
app-ca:
	@test -f "$(SITE_DIR)/forever_root_ca.crt" || { c=$$(gh variable get FOREVER_CA_CERT -R blairham/ForeverLauncher) && \
	  printf '%s\n' "$$c" > "$(SITE_DIR)/forever_root_ca.crt" && echo "wrote $(SITE_DIR)/forever_root_ca.crt"; }
