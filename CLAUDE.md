# CLAUDE.md

Read [AGENTS.md](AGENTS.md): the layout, the checks and the rules are the
same for every assistant.

Specific to Claude Code:

- `.claude/settings.json` runs `.claude/hooks/guard-bash.py` before every
  Bash call. It blocks commands that break the rules in AGENTS.md. Don't
  work around it; if it's wrong, fix the pattern and its test in
  `.claude/hooks/guard-bash_test.py`.
- The process skills in `.claude/skills/` load on their own when a task
  matches them.
