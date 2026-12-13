---
name: grill-me
description: >
  Adversarial interview that stress-tests a plan or design before any code,
  manifest or runbook is written. Models the plan as a decision tree and asks
  it in rounds (only questions whose prerequisites are settled), each with a
  recommended answer, until no branch is silently assumed; then summarises
  the decisions and waits for a green light. Use when the user says "grill
  me", "interview my plan", "stress test this", or before a task with open
  design decisions (schema or API changes, migrations, network/VLAN or
  backup changes, anything touching prod or public exposure). Not for
  reviewing existing code, and not for small one-off changes.
---

# Grill Me

Stress-tests a plan through structured adversarial questioning before any
work starts. Map the plan as a **design tree**: every decision branches into
the decisions that hang off it. Interview the user in rounds until every
branch is resolved and nothing is silently assumed.

Adapted from the MIT-licensed `grill-me` skill (Rafael Zendron, Matt Pocock's
`grilling` from mattpocock/skills, Hermes Agent).

## Frontier rounds

The **frontier** is every decision whose prerequisites are already settled:
the questions you can ask now without guessing at answers you haven't heard.

Ask the whole frontier in one message, numbered, each with your recommended
answer, then stop and wait. A question that depends on another question still
open in this round belongs to a later round.

```
Q1 - <title>: <question, with the options if there are any>
Recommendation: <answer + one-line why>

Q2 - <title>: <question>
Recommendation: <...>
```

Each answer reshapes the tree: settled decisions push the frontier outward.
Recompute it and ask the next round.

**Facts are your job; decisions are the user's.** When a question needs a
fact (code, config, manifests, docs, the board), look it up yourself with
Read/Grep/Bash, or an Explore agent for a wide sweep. Never ask the user for
something you can look up. Don't block on a lookup: only the questions
downstream of it wait.

Check the plan against what the repository already says:

- the docs in `docs/` and each app's README;
- the existing pattern: `platform/charts/`, `platform/clusters/homelab/`,
  the apps. If the repo already does this somewhere, say so;
- the rules in `AGENTS.md`: who applies what, changes only through git, no
  plaintext secrets, public on purpose only;
- the backlog: related or blocking tasks.

## What to cover

**Goal and scope:** the actual objective, what is explicitly in and out,
constraints (time, hardware, cost), who uses it (players, trackers, the
user as operator).

**Technical decisions:** for each choice, "why this and not X?", "what
happens when Y fails?", "worst case?", "how do we roll back?", "who applies
it, the agent through git or the user by hand?".

**Edge cases and operations:** a node, the tunnel or MQTT goes down; 100x
the expected load; secrets and public exposure; backups and restore; how
dev and prod differ; how it's verified live.

## Synthesis (when the frontier is empty)

1. List every decision as bullets.
2. List what is still open and what is explicitly out of scope.
3. Ask: "Aligned? Should I start, or adjust anything?"

Don't act on the plan until the user confirms. If it becomes a task, the
decisions go into the issue (or a design doc), not just the chat.

## Pitfalls

1. **Asking out of dependency order.** A question that depends on an open
   answer is a guess with a question mark; keep it for a later round.
2. **Asking for facts you could find** in the repo or the board.
3. **Accepting "I don't know" as final.** Offer options, the trade-offs and a
   recommendation.
4. **Doing the work during the interview.** Alignment only, until the green
   light.
5. **Being too agreeable.** The job is to find problems. If everything looks
   fine, look harder.
6. **Ignoring the user's language.** Interview in whatever language they use.
