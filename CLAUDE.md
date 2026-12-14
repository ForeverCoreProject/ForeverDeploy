# CLAUDE.md

@AGENTS.md

<!-- AGENTS.md is the cross-tool source of truth; this file only adds what is specific to Claude Code. -->

## Claude Code-specific notes

- `.claude/settings.json` allows the read-only commands this repo lives on (`make diff`, `make versions`,
  `make render`, `kubectl diff`/`get`, `terraform plan`). Every apply still asks.
