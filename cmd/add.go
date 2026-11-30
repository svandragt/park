package cmd

import (
	"flag"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/svandragt/park/internal/park"
)

func RunAdd(store *park.Store, args []string) error {
	fs := flag.NewFlagSet("add", flag.ContinueOnError)
	name := fs.String("name", "", "title of the parked item (required)")
	desc := fs.String("desc", "", "one-line hook / description")
	body := fs.String("body", "", "full context")
	why := fs.String("why", "", "why this matters")
	how := fs.String("how", "", "how to apply / pick up from here")
	tags := fs.String("tags", "", "comma-separated tags")
	typ := fs.String("type", "task", "item type")
	parentRef := fs.String("parent", "", "parent item id (#240, 240 or - for most recent)")
	remoteFlag := fs.String("remote", "", "file under this git remote instead of the current repo's")
	due := fs.String("due", "", "date the item moves to the top of the session hook (YYYY-MM-DD)")

	if err := fs.Parse(args); err != nil {
		return err
	}
	if *name == "" {
		return fmt.Errorf("--name is required")
	}
	if err := validateDue(*due); err != nil {
		return err
	}

	parent, err := resolveParent(store, *parentRef)
	if err != nil {
		return err
	}

	device, _ := os.Hostname()
	rawRemote, branch := *remoteFlag, ""
	if rawRemote == "" {
		rawRemote, branch = currentRemote(), currentBranch()
	}
	rawRemote = strings.TrimSuffix(rawRemote, ".git")
	remote := resolveRemote(rawRemote)
	if remote != rawRemote && rawRemote != "" {
		if n, err := store.UpdateRemote(rawRemote, remote); err == nil && n > 0 {
			fmt.Printf("remote renamed: %s → %s (%d item(s) updated)\n", rawRemote, remote, n)
		}
	}

	id, err := store.Add(park.Item{
		Name:        *name,
		Description: *desc,
		Type:        *typ,
		Body:        *body,
		Why:         *why,
		HowToApply:  *how,
		Tags:        *tags,
		Remote:      remote,
		Branch:      branch,
		Device:      device,
		Parent:      parent,
		Due:         *due,
	})
	if err != nil {
		return err
	}
	fmt.Printf("parked #%d: %s\n", id, *name)
	return nil
}

// validateDue accepts an empty date (none, or clear on edit) or YYYY-MM-DD.
func validateDue(v string) error {
	if v == "" {
		return nil
	}
	if _, err := time.Parse("2006-01-02", v); err != nil {
		return fmt.Errorf("invalid --due %q (want YYYY-MM-DD)", v)
	}
	return nil
}
