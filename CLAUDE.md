@AGENTS.md

## Claude Code specifics

- Adding or changing a packet: use the `add-packet` skill
  (`.claude/skills/add-packet/SKILL.md`).
- Machine-specific Claude Code settings go in `.claude/settings.local.json`,
  which is gitignored.

## Plugins

These are enabled for this project in `.claude/settings.json`. Use them
deliberately:

- **superpowers**: use its `test-driven-development` skill for features
  and bug fixes. Write the failing test first (spec vectors, round trips, a
  probe flow), then the code. Use `systematic-debugging` for anything that
  isn't obvious, and `verification-before-completion` before claiming
  done, which here means `make check` plus `make smoke` where it applies.
- **gopls-lsp**: Go code intelligence. Prefer it over grep for
  definitions, references and renames. It needs `gopls` on `PATH`.
- **claude-security**: security scans and threat modelling. The threat
  model for this project is a **hostile Minecraft client** sending crafted
  packets: unbounded lengths, deep nesting, out-of-range coordinates,
  panics in connection goroutines, memory and CPU exhaustion, and races.
  Web classes (XSS, SQLi, SSRF) mostly don't apply.
- **security-guidance**: runs automatically on edits and before a session
  ends. Treat its warnings as prompts to check the code, not as proof of a
  bug.
- **pr-review-toolkit**: run its review agents before merging a branch,
  especially the test-coverage and error-handling ones.
- **claude-md-management**: when a session teaches something non-obvious
  about the codebase, record it in `AGENTS.md` (not here, so other agents
  see it too).
- To see the server working, run `make smoke`. Don't leave `make run`
  running in the foreground, because it blocks until killed.
