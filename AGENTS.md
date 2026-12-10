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

Set `PARK_DB` to override the default database location (`~/.local/share/park/park.db`). Set `PARK_SCRATCH_DB` for a throwaway database: it wins over `PARK_DB` and ignores `PARK_SYNC_DIR`.
Set `PARK_SYNC_DIR` to enable multi-machine sync; leave it unset for a single machine.

## Architecture

`park` is a CLI tool for saving and recalling work context, backed by a local SQLite database.

- **`main.go`** — resolves DB path (env `PARK_SCRATCH_DB` (also drops the sync dir) → `PARK_DB` → XDG → `~/.local/share/park/park.db`), opens DB, wires the sync sink and folds pending log events when `PARK_SYNC_DIR` is set and `PARK_SCRATCH_DB` is not, dispatches subcommands
- **`internal/db`** — opens the SQLite connection (WAL mode, foreign keys on) and runs the schema migrations inline, each guarded by a row in `migrations` (add-column steps go through `addColumn`, which tolerates a concurrent first start adding the column)
- **`internal/park`** — `Store` wraps `*sql.DB`; all item SQL lives here. `fold.go` holds the sync read path; `usage.go` holds the local usage table (writes and the `stats` queries)
- **`internal/synclog`** — the append-only event log: ULID generation, the `Event` type, and reading and writing `<device>.jsonl`
- **`cmd/`** — one file per subcommand; each `Run*` function parses its own flags
- **`cmd/vcs.go`** — `currentRemote` / `currentBranch` helpers over `gitOutput` (`cmd/git.go`)
- **`cmd/serve.go`** — HTTP handlers and the embedded web UI for `park serve`

### Subcommands

| Command | Action |
|---|---|
| `add` | Insert a new item (default `--type task`); auto-captures hostname, git remote, and current git branch; `--parent <id>` links it to a parent item; `--remote <url>` files it under that remote with no branch; `--due YYYY-MM-DD` sets the date the item moves to the top of the session hook (anything else is an error and nothing is stored) |
| `edit <id>` | Update fields on an existing item (`--name`, `--desc`, `--body`, `--why`, `--how`, `--tags`, `--type`, `--status`, `--parent`, `--remote`, `--due`, `--claim`; `--parent ""`, `--due ""` and `--claim ""` clear; `--claim <link>` replaces another holder's claim on purpose and collapses whitespace like `claim`, but is refused (nothing written) when the item's status after the edit is not `active`; `--remote` also clears the branch, and `--remote ""` clears both); `--append-body` and `--append-how` add to a field instead of replacing it; `--status resolved`/`archived` also records a `resolved` or `archived` / `cli` usage row when the status changes |
| `list` / `ls` | List items filtered by `--status`, `--remote`, `--branch`, `--tag`, `--type`, `--parent` (default status: `active`); shows tags inline, a `due <date>` line for an item that has one and a `claimed <link>` line for a claimed one; `--parent` adds a `#<id> <name>  <done>/<total> done` header. With `--tag` it records `surfaced` / `list-tag` usage rows for the items it prints; a list without `--tag` records nothing |
| `search <keyword>` | Full-text search across name, description, body, why, how-to-apply, tags (FTS5, porter stemming); supports `--status`, `--remote`, `--branch`, `--tag`, `--type`, `--parent`, `--current` filters (default status: `active`); prints a `claimed <link>` line for a claimed item, like `list`; records `surfaced` / `search` usage rows for the items it prints |
| `show <id>` / `show --current` | Full detail view of one item (`--current`: the first active item for the current remote and branch, in `list` order), including its parent, a `Due: <date>` line when the item has one, a `claimed <link>` line when it is claimed and a `Children:` block with a done count. Records a `viewed` / `cli` usage row, which leaves `updated_at` alone and emits no sync event |
| `done <id>` | Set status → `resolved`, clear the claim and record a `resolved` / `cli` usage row (only when the status changes); warns (without blocking) if the item has open children |
| `archive <id>` | Set status → `archived`, clear the claim and record an `archived` / `cli` usage row (only when the status changes) |
| `reopen <id>` | Set status → `active` (reverse done/archive) |
| `claim <id> <link>` | Record where work on an item is under way (a PR or issue URL, a thread name, any non-empty text; no link or an unknown id is an error and nothing is stored). `normalizeClaim` (also used by `edit --claim`) collapses whitespace so a claim is one line. `Store.Claim` does it in one `UPDATE … WHERE status = 'active' AND claim = ''`, so two sessions cannot both win; `Store.Update` stores a non-empty claim only on an active row (and emits it only when stored), so `edit` runs `SetStatus` before `Update`. It refuses (non-zero, nothing stored) an item whose status is not `active` and an item that holds a different claim, naming the holder and pointing to `park edit <id> --claim <link>`, which replaces a claim on purpose; the same link prints a success line and writes nothing, so it emits no event. The session hook and `hook file` end the item's line with `claimed <label>`, where `claimLabel` shortens `https://github.com/<o>/<r>/pull/<n>` to `PR#<n>` and `/issues/<n>` to `issue#<n>` and cuts other text to 60 runes, ending in `…` when it is longer (`show`, `list` and `search` print the full claim), and `hookRank` ranks a claimed item on the session's branch or tagged with its ticket key as it would an unclaimed one (0 or 1), other claimed items after the unclaimed rest (3) and before items due after today (4). `done`, `archive` and `edit --status resolved`/`archived` clear the claim (`SetStatus` adds `claim: ""` to its `status` event, so other devices converge). Park never checks whether a claim is stale |
| `unclaim <id>` | Clear the claim |
| `delete <id>` | Hard-delete an item from the database; clears `parent` on its children |
| `prune` | Hard-delete resolved/archived items older than `--days` (default 30) |
| `stats` | Report on the local `usage` table for the last `--days` (default 30), as plain text: counts per event and source; the share of distinct items surfaced in the window that were later viewed, later resolved and later archived (an event at or after the item's first surfaced `ts`); and a "How items came back" table of surfaced, viewed, resolved and archived per source (`session-hook`, `file-hook`, `search`, `list-tag`, `direct`). Each viewed, resolved or archived event is credited to the source of the same item's most recent `surfaced` event in the 2 hours before it, or to `direct`. An empty table prints zeros |
| `migrate <dest-dir>` | Copy DB to a new directory and print the `PARK_DB` export line |
| `rename-remote <old> <new>` | Bulk-update `remote` across all items |
| `retype <old> <new>` | Bulk-change `type` across all items, one edit event per item so other devices converge |
| `sync-seed` | One-time bootstrap: write every existing item to this device's log. Runs on exactly ONE machine; refuses without `--i-understand-this-runs-once` or if the log already has entries |
| `rebuild` | Drop the local items and offsets, then rebuild from the sync logs alone. Requires `--yes` |
| `serve` | Start a local web UI (`--addr`, default `127.0.0.1:7654`) over a startup snapshot of the database |
| `hook` | Print the `SessionStart` hook config; `--install` merges it into the agent settings files (`--agent claude` or `--agent codex`, or `--settings <path>`, targets one file). `hook run` is the hook body: reads the payload on stdin, prints this repo's active items as session context, ranked by `hookRank`: items on the branch of the payload's `cwd` first, then items with a tag equal to `ticketKey(branch)` (claimed or not, so a session finds its own claimed item), then the rest newest first, then other claimed items, and items with a due date after today last. Before the ranked list it prints a `Due:` block of active items due today or earlier whose remote is the session's remote or empty (`Store.Due`; never an item on another remote, and with no session remote only items with no remote), the 5 most overdue (`ORDER BY due`). Only the items printed in the block leave the ranked list, so overflow items (session remote or no remote) rank there by the usual rules and count toward the recap’s due total. If one query fails, the hook prints the items returned by the other; the block also prints in a session whose directory has no remote (no-remote items only), and `hookRank` takes today as a `YYYY-MM-DD` argument, local time, so tests are deterministic (one line per item: id, name, tags, then ` due <date>` when set, then ` claimed <label>` when claimed, so more of them fit Claude Code's 2 KB hook preview, and records `surfaced` / `session-hook` usage rows only for the items whose line ends inside the first 2048 bytes of `additionalContext`; `--compact`, on by default, drops tags the name repeats and shortens the preamble) plus a user-visible `systemMessage` summary, silent on every failure. `hook file` is the `PostToolUse` hook body (Claude Code only, matcher `Read|Edit|Write|MultiEdit`; `--install` adds it to the Claude Code settings only): reads `cwd`, `session_id` and `tool_input.file_path` from stdin, makes the path relative to the git top level and prints up to 5 active items on the current remote whose text contains it, each line ending with ` claimed <label>` when the item is claimed (`Store.Mentions`, a `LIKE` match). With no match it falls back to the basename, and drops that match when more than 5 items share it. It records the IDs it has shown in `$TMPDIR/park-hook-<session_id>` so each shows once per session, and a `surfaced` / `file-hook` usage row for each item it prints; silent on every failure and when nothing matches |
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
  machine can reference an item added on another. The fold sorts on `normalizeTS`, because raw RFC 3339 text puts `…05.3Z` before `…05Z`.
- **Event timestamps keep their fraction of a second.** `normalizeTS` folds `ts` to `YYYY-MM-DD HH:MM:SS.fffffffff` with trailing zeros trimmed, so text order equals time order and two writes in one second both apply. Truncating it to whole seconds makes the second write tie with the first, and other devices drop it. Local writes still store the seconds-only `CURRENT_TIMESTAMP`, which sorts before any fractional value of the same second. A device that folded events on an older binary needs `park rebuild --yes` to recover the edits it dropped.
- **A log may be delivered mid-append.** Readers stop at the last newline and leave the
  offset there.
- **`uid` is the identity; the integer id is a local display handle.** Never match items
  across machines by id, and never quote an id anywhere off-machine.
- **Every item field travels in events.** `due` and `claim` ride in the `add` event, in `edit` events and in `sync-seed`, and `claim` also rides in the `status` event that closes an item, and the fold applies it through the insert and `editableColumns`; after applying any `edit` or `status` event the fold clears the claim of a `resolved` or `archived` item, so a claim that sorts after the close never sticks and events from binaries before claims need no claim field. A new field needs all of those, or other devices never see it.
- **A device that folded `due` or `claim` events on a binary older than the change that added the field ignored it** and will not re-read them after upgrading: its offsets have moved on, and edits re-apply only when newer. Run `park rebuild --yes` on such a device after upgrading.
- **`usage` is local.** `Store.RecordUsage` writes `usage(ts, item_uid, event, source)` with no sync event, so it is not in the log, and `ResetLocal` (so `rebuild`) leaves it alone. Rows key on the item's `uid`, never the integer id. Writers ignore every failure, because a hook must stay silent. Events are `surfaced` (sources `session-hook`, `file-hook`, `search`, `list-tag`), `viewed` (`cli`), `resolved` (`cli`) and `archived` (`cli`). `done`, `archive` and `edit --status resolved`/`archived` write the last two, only when the status changes.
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
