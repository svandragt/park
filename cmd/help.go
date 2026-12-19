package cmd

import "fmt"

const helpText = `park — save and recall work context

Usage:
  park <command> [flags]

Commands:
  add              Park a new item (auto-captures host, remote, branch; --parent links it to a milestone; --remote files it under another remote; --due sets the date it moves to the top of the session hook)
  edit <id>        Update fields on an existing item (--parent sets or clears the parent; --remote moves it to another remote; --due sets or clears the due date; --claim sets or clears the claim)
  list, ls         List items (filter by --status/--remote/--branch/--tag/--type/--parent/--current)
  search <kw>      Full-text search across name/description/body/why/how/tags (same filters as list, incl. --parent)
  show <id>        Show full detail for one item (use - for most recent, --current for the first active item on this remote and branch)
  done <id>        Mark item resolved (use - for most recent)
  archive <id>     Archive item
  reopen <id>      Move item back to active
  claim <id> <link>  Mark an item as being worked on, by a PR, issue or thread link; refuses an item another claim holds (edit --claim replaces it), and closing the item clears it
  unclaim <id>     Clear the claim on an item
  delete <id>      Hard-delete an item
  prune            Hard-delete resolved/archived items older than --days (default 30)
  stats            Show how parked items were surfaced, viewed and resolved (--days N, default 30)
  migrate <dir>    Copy the DB to a new directory
  rename-remote    Bulk-update remote across all items (old → new)
  retype           Bulk-change item type (old → new)
  sync-seed        One-time bootstrap: write every existing row into this device's log
  rebuild          Discard local rows and rebuild from the shared log (--yes required)
  hook             Print the hook config (--install adds the SessionStart hook, plus a PostToolUse hook for Claude Code)
  serve            Start a web UI to browse parked items (--addr, default 127.0.0.1:7654)
  help             Show this help (also --help, -h)
  version          Print the version (also --version, -v)

Environment:
  PARK_DB          Override the DB path (default: $XDG_DATA_HOME/park/park.db)
  PARK_SYNC_DIR    Directory for the per-device sync log (enables sync-seed/rebuild)
  PARK_SCRATCH_DB  Throwaway DB path; ignores PARK_SYNC_DIR (for tests)

Run 'park <command> -h' for command-specific flags.
`

// HelpText returns the top-level help string.
func HelpText() string {
	return helpText
}

// RunHelp prints the top-level help to stdout.
func RunHelp(_ []string) error {
	fmt.Print(HelpText())
	return nil
}
