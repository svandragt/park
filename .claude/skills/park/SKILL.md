---
name: park
version: 1.7.0
description: "Park context for later. Use when the user says: 'park this', 'park that', 'save this for later', 'remember this', 'I'll come back to this', 'park the current work'. Also handles: 'what did I park?', 'show parked items', 'list parked', 'unpark', 'done with #N', 'resolve #N', 'work on #N', 'resume #N', 'pick up #N'. Also handles switching to work on a ticket (ABC-123, 1234): lists every parked item for it. Also handles: 'park github issues', 'park existing github issues', 'park open issues'."
author: svandragt
---

# Park Skill

Saves work-in-progress context to a local SQLite DB (`$XDG_DATA_HOME/park/park.db`, defaulting to `~/.local/share/park/park.db`) via the `park` CLI. Override the DB path with the `PARK_DB` env var. For a throwaway database, set `PARK_SCRATCH_DB`, not `PARK_DB`, because `PARK_DB` still syncs while `PARK_SYNC_DIR` is set. For cross-device sync, set `PARK_SYNC_DIR`, and never put the DB in a synced folder.

## Rules

1. When the user says "park this/that/something" or wants to save context for later, extract metadata from the current conversation and run `park add`.
2. Never ask for confirmation before parking — extract and run immediately, then report the ID.
3. When the user asks to see what's parked, auto-detect the current git remote (`git remote get-url origin 2>/dev/null`) and pass it via `--remote` to scope results to the current project. If no remote exists, run `park list` without a filter.
4. When the work an item describes is done, run `park done <id>`. When an item is obsolete, a duplicate or won't be done, run `park archive <id>` instead, because `park stats` counts the two separately.
5. When the user wants to work on, resume, or unpark an item, run `park show <id>` and present the full context (body, why, how) so they can pick up immediately.
6. When the user wants to reopen a resolved/archived item, run `park reopen <id>`.
7. Parked items surface at session start only if the `SessionStart` hook is installed. If the user is surprised that an item did not surface, or asks how to be reminded automatically, run `park hook --install` and tell them it takes effect next session. On Claude Code the same command also installs a `PostToolUse` hook that surfaces items naming a file when you read or edit it, once per session. Surface those items if they are relevant, and do not act on them unprompted. Park records locally when an item is surfaced (session hook, file hook, `park search`, `park list --tag`), viewed (`park show`), resolved (`park done`) and archived (`park archive`). When the user asks whether parked items get used, run `park stats`.
8. When the session switches to work on a ticket, list every parked item for it before starting: run `park list --status active --tag <KEY>`, then `park search "<KEY>"` for items that name the key only in their text. Read each hit with `park show <id>` and present them all. The session-start hook preview shows only the newest few items, so older items for the ticket are missing from it.
9. Never mention park IDs in anything that leaves this machine — PR descriptions, commit messages, GitHub issues, comments. The park DB is local to the user only, so `#3` means nothing to anyone else. Say "is parked" or "tracked locally" instead. Park IDs are fine in chat replies to the user.
10. When you work on a PR in a repo, check that repo's parked items for knowledge about how the codebase works. If the PR already changes the area an item describes, move the item into the repo's AGENTS.md in the same PR and resolve it. Don't open a PR only to move parked items. In a shared repo, propose the AGENTS.md change in one line first.
11. When you start work on a parked item and do not finish it in the same step, run `park claim <id> <PR or thread URL>`, so other sessions do not pick it up too. Resume a claimed item only when its claim is this session's own PR, thread or branch; otherwise do not pick it up, and tell the user who holds it. `park claim` refuses an item another claim holds, and `park edit <id> --claim <link>` replaces the claim on purpose. `park done` and `park archive` clear the claim. If you drop the work, run `park show <id>` first and run `park unclaim <id>` only when the stored claim is still your own link, because another session may have replaced it.

## Proactive parking

When you notice something off-task worth keeping — a latent bug, a stale comment, a "while I was in there" idea — park it instead of derailing the current task or dumping it at the end of a reply. Then carry on.

Two exceptions where you speak up immediately instead of parking:

- **High impact** — data loss, security, money, or it makes the current work wrong.
- **Urgent** — harder or impossible to act on later: a live incident, a closing window, a release about to ship the fault.

Before you park a finding, answer two questions with evidence, such as logs, the real data or config, or how the code is actually called:

- Have we hit this?
- Are we likely to hit it?

Write both answers in the parked item's `--body`. When both answers are no, such as a bug that only made-up input triggers, mention the finding in one line of the reply instead of parking it. The two exceptions above are reported straight away, so these questions do not apply to them.

A finding raised mid-task costs attention whether or not it's acted on; a list at the end is worse — too late to act on, too vague to file. Parked, it keeps its context.

## Parking: extract these fields from conversation context

| Flag | What to extract |
|---|---|
| `--name` | Short title — what was being worked on |
| `--desc` | One-line hook that makes this item recognizable later |
| `--body` | The current context: what file/function/problem, current state |
| `--why` | Why this matters / what the end goal is |
| `--how` | Concrete next step to resume from here |
| `--tags` | The exact ticket key(s) when the item belongs to a ticket (`ABC-818,ABC-817`), plus optional keywords (language, area, feature name). A ticket can have several items. |
| `--type` | Always set it. `bug`: something is broken. `chore`: maintenance with no behaviour change (dependency bump, cleanup, CI, config). `feature`: new behaviour. `docs`: documentation or wiki. `reference`: knowledge to keep, with no action. `task`: a one-off action that fits none of these, such as a check after a deploy or a wait on a review. `project` marks a milestone. Without the flag the CLI stores `task`, which hides what the item is. |
| `--parent` | Optional: id of a parent item, such as a milestone (`240`, `#240` or `-` for the most recent) |
| `--remote` | Optional: file under this git remote URL instead of the current repo's (no branch is stored) |
| `--due` | Optional: `YYYY-MM-DD`, the date the item moves to the top of the session hook; before it, the item ranks last. The session hook lists an item due today or earlier first, in a `Due:` block (the 5 most overdue; the rest join the ranked list) of items for this repo and items filed with no remote, and ranks a future one last. To be reminded in every session, file the item with no remote (`park edit <id> --remote ""`; `add --remote ""` still files under the current repo). Use it when the user names a date ("remind me on 12 December"), and put the date only here, never in the name |

Git remote, branch, device, and timestamp are auto-detected by the CLI.

## Commands

```bash
# Park current context
park add --name "..." --desc "..." --body "..." --why "..." --how "..." --type bug

# List active items (default)
park list

# List all statuses
park list --status all

# List the children of a milestone (header shows the done count)
park list --parent <id>

# Filter by repo
park list --remote https://github.com/org/repo

# Show full detail
park show <id>

# Show the first active item for the current git remote and branch
park show --current

# Set or clear the parent of an item
park edit <id> --parent <parent-id>
park edit <id> --parent ""

# Set or clear the due date
park edit <id> --due 2026-12-12
park edit <id> --due ""

# Claim an item you are working on (any link or text), or release it
park claim <id> https://github.com/org/repo/pull/727
park unclaim <id>

# Move an item to another git remote (clears the branch; "" clears both)
park edit <id> --remote <url>

# Mark done (warns if the item has open children)
park done <id>

# Archive an obsolete, duplicate or won't-do item
park archive <id>

# Reopen a resolved/archived item
park reopen <id>

# Hard-delete a single item
park delete <id>

# Bulk-delete resolved/archived items older than N days (default 30)
park prune --days 30

# Report how parked items were surfaced, viewed, resolved and archived (default: last 30 days)
park stats --days 30

# Change the type of every item of one type
park retype <old> <new>

# Move DB to a new directory (for sync folder setup)
park migrate <dest-dir>

# Install the hooks so parked items surface at session start and when a file they name is touched
park hook --install
```

## Example

User: "park this, I need to go deal with something"

Claude extracts context from the conversation and runs:
```bash
park add \
  --name "Refactoring auth middleware" \
  --desc "Replacing session token storage for compliance" \
  --body "In pkg/auth/middleware.go:47 — replacing cookie store with encrypted JWT. Half-done: handler updated, tests not yet." \
  --why "Legal flagged current session token storage" \
  --how "Finish updating TestAuthMiddleware, then run go test ./pkg/auth/..." \
  --type chore
```

Then reports: `parked #3: Refactoring auth middleware`

## Parking GitHub Issues

**Trigger phrases:** "park github issues", "park existing github issues", "park open issues", "park issues from github"

**Workflow:**

1. Detect the repo remote:
   ```bash
   git remote get-url origin 2>/dev/null
   ```

2. Fetch open issues (respect any label/milestone/limit the user specified):
   ```bash
   gh issue list --state open --json number,title,body,labels,url,milestone --limit 50
   ```

3. For each issue, check for duplicates before parking:
   ```bash
   park search "<issue title>"
   ```
   Skip the issue if a match is found (report it as already parked).

4. For each non-duplicate issue, **reason** about the field mapping — do not dump raw content:

   | Flag | How to populate |
   |---|---|
   | `--name` | Issue title verbatim |
   | `--desc` | One-line summary synthesized from the body (fall back to title if body is empty) |
   | `--body` | Issue body trimmed and reformatted — remove boilerplate, keep the substance |
   | `--why` | Inferred motivation: what problem does this fix, or what value does it add? |
   | `--how` | Concrete first step to start working on this issue |
   | `--tags` | Label names normalized (lowercase, hyphens→underscores) plus any inferred keywords |
   | `--type` | Inferred from labels: `bug`, `feature`, `chore`, `docs`; otherwise choose one as described under the `--type` row above. `project` marks a milestone |

   ```bash
   park add --name "..." --desc "..." --body "..." --why "..." --how "..." --tags "..." --type "..."
   ```

5. Report a summary: `parked N issues: #id Title, ...` and list any skipped duplicates.

**Conversational filters** (handle without needing explicit flags):
- "park issues labelled bug" → add `--label bug` to the `gh issue list` call
- "park issues in milestone v2" → add `--milestone v2`
- "park the top 5 issues" → set `--limit 5`

**Skip criteria:**
- Issues with no body and a one-word title (too sparse to synthesize meaningful fields)
- Issues already present in park (duplicate check above)
