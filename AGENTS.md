# AGENTS.md

This file provides guidance to coding agents when working with code in this repository.

## Commands

```bash
go build ./...          # build
go run . <subcommand>   # run without installing
go test ./...           # all tests
go vet ./...            # static analysis
go install .            # install binary to $GOPATH/bin
```

Set `PARK_DB` to override the default database location (`~/.local/share/park/park.db`).
Set `PARK_SYNC_DIR` to enable multi-machine sync; leave it unset for a single machine.

## Architecture

`park` is a CLI tool for saving and recalling work context, backed by a local SQLite database.

- **`main.go`** — resolves DB path (env `PARK_DB` → XDG → `~/.local/share/park/park.db`), opens DB, wires the sync sink and folds pending log events when `PARK_SYNC_DIR` is set, dispatches subcommands
- **`internal/db`** — opens the SQLite connection (WAL mode, foreign keys on) and runs the schema migrations inline, each guarded by a row in `migrations`
- **`internal/park`** — `Store` wraps `*sql.DB`; all item SQL lives here. `fold.go` holds the sync read path; `usage.go` holds the local usage table (writes and the `stats` queries)
- **`internal/synclog`** — the append-only event log: ULID generation, the `Event` type, and reading and writing `<device>.jsonl`
- **`cmd/`** — one file per subcommand; each `Run*` function parses its own flags
- **`cmd/vcs.go`** — `currentRemote` / `currentBranch` helpers over `gitOutput` (`cmd/git.go`)
- **`cmd/serve.go`** — HTTP handlers and the embedded web UI for `park serve`

### Subcommands

| Command | Action |
|---|---|
| `add` | Insert a new item (default `--type task`); auto-captures hostname, git remote, and current git branch; `--parent <id>` links it to a parent item; `--remote <url>` files it under that remote with no branch |
| `edit <id>` | Update fields on an existing item (`--name`, `--desc`, `--body`, `--why`, `--how`, `--tags`, `--type`, `--status`, `--parent`, `--remote`; `--parent ""` clears; `--remote` also clears the branch, and `--remote ""` clears both); `--append-body` and `--append-how` add to a field instead of replacing it; `--status resolved`/`archived` also records a `resolved` or `archived` / `cli` usage row when the status changes |
| `list` / `ls` | List items filtered by `--status`, `--remote`, `--branch`, `--tag`, `--type`, `--parent` (default status: `active`); shows tags inline; `--parent` adds a `#<id> <name>  <done>/<total> done` header. With `--tag` it records `surfaced` / `list-tag` usage rows for the items it prints; a list without `--tag` records nothing |
| `search <keyword>` | Full-text search across name, description, body, why, how-to-apply, tags (FTS5, porter stemming); supports `--status`, `--remote`, `--branch`, `--tag`, `--type`, `--parent`, `--current` filters (default status: `active`); records `surfaced` / `search` usage rows for the items it prints |
| `show <id>` / `show --current` | Full detail view of one item (`--current`: the first active item for the current remote and branch, in `list` order), including its parent and a `Children:` block with a done count. Records a `viewed` / `cli` usage row, which leaves `updated_at` alone and emits no sync event |
| `done <id>` | Set status → `resolved` and record a `resolved` / `cli` usage row (only when the status changes); warns (without blocking) if the item has open children |
| `archive <id>` | Set status → `archived` and record an `archived` / `cli` usage row (only when the status changes) |
| `reopen <id>` | Set status → `active` (reverse done/archive) |
| `delete <id>` | Hard-delete an item from the database; clears `parent` on its children |
| `prune` | Hard-delete resolved/archived items older than `--days` (default 30) |
| `stats` | Report on the local `usage` table for the last `--days` (default 30), as plain text: counts per event and source; the share of distinct items surfaced in the window that were later viewed, later resolved and later archived (an event at or after the item's first surfaced `ts`); and a "How items came back" table of surfaced, viewed, resolved and archived per source (`session-hook`, `file-hook`, `prompt-hook`, `search`, `list-tag`, `direct`). Each viewed, resolved or archived event is credited to the source of the same item's most recent `surfaced` event in the 2 hours before it, or to `direct`. An empty table prints zeros |
| `migrate <dest-dir>` | Copy DB to a new directory and print the `PARK_DB` export line |
| `rename-remote <old> <new>` | Bulk-update `remote` across all items |
| `retype <old> <new>` | Bulk-change `type` across all items, one edit event per item so other devices converge |
| `sync-seed` | One-time bootstrap: write every existing item to this device's log. Runs on exactly ONE machine; refuses without `--i-understand-this-runs-once` or if the log already has entries |
| `rebuild` | Drop the local items and offsets, then rebuild from the sync logs alone. Requires `--yes` |
| `serve` | Start a local web UI (`--addr`, default `127.0.0.1:7654`) over a startup snapshot of the database |
| `hook` | Print the `SessionStart` hook config; `--install` merges it into the agent settings files (`--agent claude` or `--agent codex`, or `--settings <path>`, targets one file). `hook run` is the hook body: reads the payload on stdin, prints this repo's active items as session context, ranked by `hookRank`: items on the branch of the payload's `cwd` first, then items with a tag equal to `ticketKey(branch)`, then the rest newest first (one line per item: id, name, tags, so more of them fit Claude Code's 2 KB hook preview, and records `surfaced` / `session-hook` usage rows only for the items whose line ends inside the first 2048 bytes of `additionalContext`; `--compact`, on by default, drops tags the name repeats and shortens the preamble) plus a user-visible `systemMessage` summary, silent on every failure. `hook file` is the `PostToolUse` hook body (Claude Code only, matcher `Read|Edit|Write|MultiEdit`; `--install` adds it to the Claude Code settings only): reads `cwd`, `session_id` and `tool_input.file_path` from stdin, makes the path relative to the git top level and prints up to 5 active items on the current remote whose text contains it (`Store.Mentions`, a `LIKE` match). With no match it falls back to the basename, and drops that match when more than 5 items share it. It records the IDs it has shown in `$TMPDIR/park-hook-<session_id>` so each shows once per session, and a `surfaced` / `file-hook` usage row for each item it prints; silent on every failure and when nothing matches. `hook prompt` is the `UserPromptSubmit` hook body (Claude Code only; `--install` adds it with the file hook): reads `cwd`, `session_id` and `prompt` from stdin and, for a prompt of 50 words or fewer, extracts ticket keys (`ABC-123`) and numbers of 3 or more digits (not those starting with `0`, nor a key's own number). A `park#<id>` reference (case-insensitive) names an item by ID: `hook prompt` shows it if `Store.Get` finds it active, on any remote, before the name matches, each time the prompt names it (the session record does not filter it, and it writes no usage row), and the reference is not searched as a number. It writes explicit items to the session record, so the file hook and later name matches do not repeat them. Explicit items are not capped; name matches are capped at 3. The 50-word limit applies to `park#<id>` references too. Words shaped like a key or number, such as `UTF-8` or `404`, also count as terms. With no terms and no IDs it returns before opening the database. Otherwise it prints up to 3 active items on the current remote whose name or tags hold a term (`Store.NameMatches`, an FTS5 match on the `name` and `tags` columns, best bm25 first), once per session through the same `$TMPDIR/park-hook-<session_id>` record, and a `surfaced` / `prompt-hook` usage row for each; a `NameMatches` error skips the name matches but still prints the `park#<id>` items; silent on every failure and when nothing matches |
| `help` / `--help` / `-h` | Print top-level usage; handled before DB open |
| `version` / `--version` / `-v` | Print the version; handled before DB open |

### Item statuses

`active` → `resolved` (done) or `archived`

### Sync model

A shared SQLite file cannot survive a file syncer, so park never shares one. Each
machine appends its writes to its own `<device>.jsonl` under `PARK_SYNC_DIR` and reads
every log it finds, folding the events into a local database that is safe to delete and
rebuild. No file has two writers, so the syncer has nothing to reconcile.

Things to preserve when changing this code:

- **The fold must not emit.** `Store.Fold` applies events with direct SQL. Routing them
  through `Add`/`Update`/`SetStatus`/`Delete` would re-append everything it just read to
  this device's own log, growing it without bound. `TestFold_EmitsNothing` guards this.
- **Events apply in timestamp order across all logs**, not file by file: an edit from one
  machine can reference an item added on another.
- **A log may be delivered mid-append.** Readers stop at the last newline and leave the
  offset there.
- **`uid` is the identity; the integer id is a local display handle.** Never match items
  across machines by id, and never quote an id anywhere off-machine.
- **`usage` is local.** `Store.RecordUsage` writes `usage(ts, item_uid, event, source)` with no sync event, so it is not in the log, and `ResetLocal` (so `rebuild`) leaves it alone. Rows key on the item's `uid`, never the integer id. Writers ignore every failure, because a hook must stay silent. Events are `surfaced` (sources `session-hook`, `file-hook`, `prompt-hook`, `search`, `list-tag`), `viewed` (`cli`), `resolved` (`cli`) and `archived` (`cli`). `done`, `archive` and `edit --status resolved`/`archived` write the last two, only when the status changes.
- **An item's `device` is where it was parked**, which is not the same as the machine that
  wrote the log line. Keep them distinct when adding event fields.

### Known ceilings

- An `edit`, `status` or `delete` whose `add` has not arrived is dropped, not queued.
- Logs are never compacted. The data is small enough that this has not mattered.

### No flags library beyond stdlib

Uses only `flag.FlagSet` from the standard library — no cobra/urfave.

## graphify

This project has a graphify-rs knowledge graph at graphify-out/.

Rules:
- Before answering architecture or codebase questions, read graphify-out/GRAPH_REPORT.md for god nodes and community structure
- If graphify-out/wiki/index.md exists, navigate it instead of reading raw files
- After modifying code files in this session, run `graphify-rs build --path . --output graphify-out --no-llm --update` to keep the graph current (fast, AST-only, ~2-5s)

## Docs site

`docs/index.html` is the getting-started guide, served by GitHub Pages from `/docs` on `main`. It copies commands and sample output from `README.md`. When a change alters a command, flag or output that the guide shows, update both.
