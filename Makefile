# Forever deploy: every flavor, realm, website and launcher version, from this repo.
# Nothing here builds images (ForeverCore and ForeverCoreLauncher do); everything here deploys them.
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
#   make kc-dry-run      the realm through kind-compose onto EKS, server-side dry run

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

# kind-compose onto EKS (compose/kind-compose.yml). There is no kc-up: the cut-over from the kustomize objects is not
# decided (README.md, "kind-compose").
KCOMPOSE ?= go run github.com/blairham/kind-compose/cmd/kind-compose@v0.2.0
kc-dry-run: site-env
	@$(SUBST) compose/kind-compose.yml | $(NO_TOKENS) | \
	  sed 's#compose: \[docker-compose.yml, docker-compose.eks.yml\]#compose: [../compose/docker-compose.yml, ../compose/docker-compose.eks.yml]#' \
	  > build/kind-compose.yml
	@$(SUBST) k8s/server/eks/params.env > build/env/params.env
	REALM=$(REALM) $(KCOMPOSE) -c build/kind-compose.yml $(ENV_FILES) --env-file build/env/params.env --dry-run up -d
