@AGENTS.md

## Claude Code specifics

- Adding or changing a packet: use the `add-packet` skill
  (`.claude/skills/add-packet/SKILL.md`).
- Machine-specific Claude Code settings go in `.claude/settings.local.json`,
  which is gitignored.
- To see the server working, run `make smoke`. Don't leave `make run`
  running in the foreground, because it blocks until killed.
