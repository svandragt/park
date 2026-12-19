package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/svandragt/park/cmd"
	"github.com/svandragt/park/internal/db"
	"github.com/svandragt/park/internal/park"
	"github.com/svandragt/park/internal/synclog"
)

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "park:", err)
		os.Exit(1)
	}
}

func run() error {
	if len(os.Args) < 2 {
		return cmd.RunHelp(nil)
	}
	switch os.Args[1] {
	case "help", "--help", "-h":
		return cmd.RunHelp(os.Args[2:])
	case "version", "--version", "-v":
		return cmd.RunVersion(os.Args[2:])
	}

	dbPath, syncDir, err := resolvePaths()
	if err != nil {
		return err
	}

	// hook runs before the DB is opened: 'hook run' must stay silent on every
	// failure path, including an unopenable DB.
	if os.Args[1] == "hook" {
		return cmd.RunHook(dbPath, os.Args[2:])
	}

	database, err := db.Open(dbPath)
	if err != nil {
		return err
	}
	defer database.Close()

	store := park.New(database)

	// With PARK_SYNC_DIR set, every write also lands in this device's own
	// append-only log; no other machine writes that file, so a file syncer
	// has nothing to conflict over.
	if syncDir != "" {
		device, err := os.Hostname()
		if err != nil {
			return err
		}
		store.SetSink(synclog.FileSink{Dir: syncDir, Device: device})
	}

	sub := os.Args[1]
	args := os.Args[2:]

	// sync-seed and rebuild manage the fold themselves (a startup fold would
	// corrupt seed's source and inflate rebuild's counts); every other command
	// folds in whatever's new before it runs. A fold error is non-fatal: the user's
	// command should still proceed against what's already local.
	if syncDir != "" && foldsAtStartup(sub) {
		if _, err := store.Fold(syncDir); err != nil {
			fmt.Fprintln(os.Stderr, "park: fold warning:", err)
		}
	}

	switch sub {
	case "add":
		return cmd.RunAdd(store, args)
	case "edit":
		return cmd.RunEdit(store, args)
	case "search":
		return cmd.RunSearch(store, args)
	case "list", "ls":
		return cmd.RunList(store, args)
	case "show":
		return cmd.RunShow(store, args)
	case "done":
		return cmd.RunDone(store, args)
	case "archive":
		return cmd.RunArchive(store, args)
	case "reopen":
		return cmd.RunReopen(store, args)
	case "claim":
		return cmd.RunClaim(store, args)
	case "unclaim":
		return cmd.RunUnclaim(store, args)
	case "delete":
		return cmd.RunDelete(store, args)
	case "prune":
		return cmd.RunPrune(store, args)
	case "stats":
		return cmd.RunStats(store, args)
	case "migrate":
		return cmd.RunMigrate(dbPath, args)
	case "rename-remote":
		return cmd.RunRenameRemote(store, args)
	case "retype":
		return cmd.RunRetype(store, args)
	case "sync-seed":
		return cmd.RunSyncSeed(store, syncDir, args)
	case "rebuild":
		return cmd.RunRebuild(store, syncDir, args)
	case "serve":
		return cmd.RunServe(store, args)
	default:
		return fmt.Errorf("unknown command: %s (run 'park help')", sub)
	}
}

// foldsAtStartup reports whether sub should fold the sync logs before it runs.
func foldsAtStartup(sub string) bool {
	return sub != "sync-seed" && sub != "rebuild"
}

// resolvePaths returns the DB path and sync dir. PARK_SCRATCH_DB selects a
// throwaway DB and disables sync entirely, so it wins over PARK_DB.
func resolvePaths() (dbPath, syncDir string, err error) {
	if p := os.Getenv("PARK_SCRATCH_DB"); p != "" {
		return p, "", nil
	}
	dbPath = os.Getenv("PARK_DB")
	if dbPath == "" {
		dataHome := os.Getenv("XDG_DATA_HOME")
		if dataHome == "" {
			home, err := os.UserHomeDir()
			if err != nil {
				return "", "", err
			}
			dataHome = filepath.Join(home, ".local", "share")
		}
		dir := filepath.Join(dataHome, "park")
		if err := os.MkdirAll(dir, 0700); err != nil {
			return "", "", err
		}
		dbPath = filepath.Join(dir, "park.db")
	}
	return dbPath, os.Getenv("PARK_SYNC_DIR"), nil
}
