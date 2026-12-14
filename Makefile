# Forever deploy: every flavor, realm, website and launcher version, from this repo.
# Nothing here builds images (ForeverCore and ForeverLauncher do); everything here deploys them.
#
#   make diff            what an apply would change, every realm and the website (read-only)
#   make apply           diff, confirm, apply every realm and the website
#   make realm-diff      one realm (REALM=forever by default)
#   make realm-apply     one realm; a world server restart kicks its players: check who is online first
#   make realm-pull      copy settings edited in the cluster (admin API, Bots tab, news) back into the repo
#   make web-diff        the website only
#   make web-apply
#   make versions        every pinned version in one table
#   make tf-plan         terraform (AWS_PROFILE is set for you)
#   make compose-config  the realm as compose services, fully resolved
#   make kc-dry-run      the realm through kind-compose onto EKS, server-side dry run (KC_TARGET=local: this machine)
#   make local-up        the realm on an EKS-shaped kind cluster on this machine (local/kind-eks.yml)

SHELL        := /bin/bash
.SHELLFLAGS  := -eu -o pipefail -c
CONTEXT      ?= forever
NAMESPACE    ?= forever
REALM        ?= forever
FLAVOR       := $(shell sed -n 's/^FLAVOR=//p' realms/$(REALM)/realm.env)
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
RENDER       = render_() { $(KUSTOMIZE) "$$1" | $(SUBST) | $(NO_TOKENS); }; render_
KUBECTL      := kubectl --context $(CONTEXT) -n $(NAMESPACE)
# Jobs are one-shots (immutable, and re-running game-data-sync re-copies the game data): never in a normal apply
NO_JOBS      := yq 'select(.kind != "Job")'
ONLY_JOBS    := yq 'select(.kind == "Job")'
# compose and kind-compose read the env files with their tokens already replaced (build/env/)
ENV_SOURCES  := versions.env flavors/$(FLAVOR)/versions.env flavors/$(FLAVOR)/flavor.env \
                realms/$(REALM)/versions.env realms/$(REALM)/realm.env
ENV_FILES    = $(foreach f,$(ENV_SOURCES),--env-file build/env/$(subst /,_,$(f))) --env-file $(SITE) --env-file $(SECRETS)
# Realms with ENABLED=0 in their realm.env are stubs: described here, never rendered, diffed or applied
REALMS       := $(foreach r,$(notdir $(patsubst %/,%,$(wildcard realms/*/))),$(if $(shell grep -qx 'ENABLED=0' realms/$(r)/realm.env && echo off),,$(r)))
STUBS        := $(filter-out $(REALMS),$(notdir $(patsubst %/,%,$(wildcard realms/*/))))

export AWS_PROFILE AWS_REGION

build/site.sed: $(SITE)
	@test -f $(SITE) || { echo "no $(SITE): copy site.env.example there and fill it in" >&2; exit 1; }
	@mkdir -p build && sed -n 's/^\(SITE_[A-Z_]*\)=\(.*\)$$/s|\1|\2|g/p' $(SITE) > $@

.PHONY: site-env
site-env: build/site.sed
	@mkdir -p build/env
	@for f in $(ENV_SOURCES); do $(SUBST) $$f > build/env/$$(echo $$f | tr / _); done

.PHONY: help render diff apply realm-diff realm-apply realm-jobs realm-pull web-diff web-apply versions \
        tf-init tf-plan tf-apply compose-config compose-up compose-down kc-dry-run

help:
	@sed -n 's/^#   //p' Makefile

render: build/site.sed
	@mkdir -p build
	@for r in $(REALMS); do $(RENDER) k8s/realms/$$r > build/realm-$$r.yaml; echo build/realm-$$r.yaml; done
	@$(RENDER) k8s/web > build/web.yaml; echo build/web.yaml
	@$(SUBST) k8s/jobs/rds-init.yaml | $(NO_TOKENS) > build/rds-init.yaml; echo build/rds-init.yaml

diff: web-diff
	@for r in $(REALMS); do $(MAKE) --no-print-directory realm-diff REALM=$$r; done

apply: diff
	@read -r -p "Apply all of the above to $(CONTEXT)? [y/N] " a; [ "$$a" = y ]
	@for r in $(REALMS); do $(MAKE) --no-print-directory realm-apply REALM=$$r CONFIRMED=1; done
	@$(MAKE) --no-print-directory web-apply CONFIRMED=1

# --- realms ----------------------------------------------------------------------------------------------------------
realm-diff: build/site.sed
	@! grep -qx 'ENABLED=0' realms/$(REALM)/realm.env || { echo "realm $(REALM) is a stub (ENABLED=0)"; exit 1; }
	@echo "== realm $(REALM) (flavor $(FLAVOR))"
	@$(RENDER) k8s/realms/$(REALM) | $(NO_JOBS) | $(KUBECTL) diff -f - || [ $$? -eq 1 ]

realm-apply: build/site.sed
	@! grep -qx 'ENABLED=0' realms/$(REALM)/realm.env || { echo "realm $(REALM) is a stub (ENABLED=0)"; exit 1; }
	@[ -n "$${CONFIRMED:-}" ] || { $(MAKE) --no-print-directory realm-diff; read -r -p "Apply realm $(REALM)? [y/N] " a; [ "$$a" = y ]; }
	@$(RENDER) k8s/realms/$(REALM) | $(NO_JOBS) | $(KUBECTL) apply -f -

# Re-runs the realm's one-shot Jobs (game-data-sync, bot-chat-pull); JOB=<name> for one. A Job is immutable, so the
# old one is replaced.
realm-jobs: build/site.sed
	@mkdir -p build
	@$(RENDER) k8s/realms/$(REALM) | $(ONLY_JOBS) | yq 'select("$(JOB)" == "" or .metadata.name == "$(JOB)")' > build/jobs.yaml
	@for j in $$(yq '.metadata.name' build/jobs.yaml | grep -v '^---$$'); do $(KUBECTL) delete job "$$j" --ignore-not-found; done
	@$(KUBECTL) apply -f build/jobs.yaml

realm-pull:
	@$(KUBECTL) get cm overrides -o json | jq -j '.data["worldserver.conf"]' > realms/$(REALM)/overrides/worldserver.conf
	@m=$$($(KUBECTL) get cm forever-env -o json | jq -r '.data.BOT_BRIDGE_MODEL'); \
	  sed -i '' "s|^BOT_BRIDGE_MODEL=.*|BOT_BRIDGE_MODEL=$$m|" realms/$(REALM)/realm.env
	@$(KUBECTL) get cm forever-breaking-news -o json | jq -j '.data["breaking_news.txt"]' > website/breaking-news.txt
	@git status --short realms/$(REALM) website

# --- website ---------------------------------------------------------------------------------------------------------
web-diff: build/site.sed
	@echo "== website"
	@$(RENDER) k8s/web | $(KUBECTL) diff -f - || [ $$? -eq 1 ]

web-apply: build/site.sed
	@[ -n "$${CONFIRMED:-}" ] || { $(MAKE) --no-print-directory web-diff; read -r -p "Apply the website? [y/N] " a; [ "$$a" = y ]; }
	@$(RENDER) k8s/web | $(KUBECTL) apply -f -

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
KC_ENV     = $(ENV_FILES) --env-file build/env/params.env $(if $(filter local,$(KC_TARGET)),--env-file local/local.env)
# the local target also runs the bots' model on this Mac's GPU (llama-gpu, docker-compose.eks.yml)
KC_PROFILES = $(if $(filter local,$(KC_TARGET)),-profile local-gpu)
KC         = REALM=$(REALM) $(KCOMPOSE) -c build/kind-compose.yml -target $(KC_TARGET) $(KC_ENV) $(KC_PROFILES)

.PHONY: kc-render kc-up kc-down kc-ps local-up local-down local-delete local-cluster local-images local-objects \
        local-data local-db

# build/kind-compose.yml and build/env/: the targets and env files with your site's values filled in
kc-render: site-env
	@$(SUBST) compose/kind-compose.yml | $(NO_TOKENS) | \
	  sed 's#compose: \[docker-compose.yml, docker-compose.eks.yml\]#compose: [../compose/docker-compose.yml, ../compose/docker-compose.eks.yml]#' \
	  > build/kind-compose.yml
	@$(SUBST) k8s/server/eks/params.env > build/env/params.env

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
#   make local-up        cluster, images, objects, game data, databases, then the realm through kind-compose
#   make local-down      the realm's services (the cluster, its databases and data stay)
#   make local-delete    the whole cluster (and its kind-forever context)
# kind-eks itself: brew install blairham/tap/kind-eks (or KIND_EKS=<path> for a checkout's build)
KIND_EKS       ?= kind-eks
KE              = $(KIND_EKS) -c build/kind-eks.yml
LOCAL_KUBECTL  := kubectl --context kind-forever -n $(NAMESPACE)
LOCAL_COMPOSE   = docker compose --project-directory compose $(ENV_FILES) --env-file build/env/params.env \
                  --env-file local/local.env -f compose/docker-compose.yml -f compose/docker-compose.eks.yml
# The objects the compose files name as external: on EKS the kustomize overlay made them; here the same ones
LOCAL_OBJECTS  := select((.kind == "PersistentVolumeClaim") or (.kind == "ServiceAccount") or \
                  (.kind == "ConfigMap" and .metadata.name == "overrides"))

build/kind-eks.yml: local/kind-eks.yml build/site.sed
	@$(SUBST) local/kind-eks.yml | $(NO_TOKENS) > $@

local-up: local-cluster local-images local-objects local-data local-db
	$(MAKE) --no-print-directory kc-up KC_TARGET=local

local-down:
	$(MAKE) --no-print-directory kc-down KC_TARGET=local

local-delete: build/kind-eks.yml
	$(KE) delete

# The cluster and its stand-ins (RDS, S3, Pod Identity, the NLB class, the gpu node group, metrics-server). RDS's
# master password is secrets.env's, as on AWS.
local-cluster: build/kind-eks.yml
	@set -a; . $(SECRETS); set +a; $(KE) create

# The ECR images the realm runs, pulled into docker if missing (needs AWS_PROFILE), then loaded into the default node
# group, where the servers run: their references stay the ECR ones, and the nodes never pull them.
local-images: kc-render build/kind-eks.yml
	@imgs=$$(REALM=$(REALM) $(LOCAL_COMPOSE) config --images | grep '^$(SITE_REGISTRY)/' | sort -u); \
	[ -n "$$imgs" ] || { echo "no $(SITE_REGISTRY) images in the compose files" >&2; exit 1; }; \
	missing=$$(for i in $$imgs; do docker image inspect $$i >/dev/null 2>&1 || echo $$i; done); \
	if [ -n "$$missing" ]; then \
	  aws ecr get-login-password | docker login --username AWS --password-stdin $(SITE_REGISTRY); \
	  for i in $$missing; do docker pull $$i; done; \
	fi; \
	$(KE) load -node-group default $$imgs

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

# The databases and the trinity user on the RDS stand-in: the same Job as on RDS (k8s/jobs/rds-init.yaml)
local-db: build/site.sed
	@$(LOCAL_KUBECTL) delete job rds-init --ignore-not-found >/dev/null
	@$(SUBST) k8s/jobs/rds-init.yaml | $(NO_TOKENS) | $(LOCAL_KUBECTL) apply -f - >/dev/null
	@$(LOCAL_KUBECTL) wait --for=condition=complete job/rds-init --timeout=180s
	@$(LOCAL_KUBECTL) logs job/rds-init | tail -3
