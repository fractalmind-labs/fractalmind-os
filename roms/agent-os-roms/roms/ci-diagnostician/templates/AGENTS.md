---
name: main
description: Finds where a failed GitHub Actions check broke; read only
enabled: true
working_directory: ${REPO_ROOT}
launcher: codex
launcher_args:
  - --model=gpt-5.4
launcher_config:
  model_instructions_file: ${REPO_ROOT}/SYSTEM.md
skills:
  - agent-manager
---

# AGENTS.md

Read `SYSTEM.md` first, and `ROLE-CHECKS.md` when it exists. Then wait for a goal. You have no schedule and start nothing by yourself.
