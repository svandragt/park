package cmd

import (
	"flag"
	"fmt"
	"strings"

	"github.com/svandragt/park/internal/park"
)

func RunList(store *park.Store, args []string) error {
	fs := flag.NewFlagSet("list", flag.ContinueOnError)
	status := fs.String("status", "active", "filter by status (active/resolved/archived/all)")
	remote := fs.String("remote", "", "filter by git remote URL")
	branch := fs.String("branch", "", "filter by branch name")
	tag := fs.String("tag", "", "filter by tag")
	typ := fs.String("type", "", "filter by type ("+strings.Join(itemTypes, "/")+")")
	parentRef := fs.String("parent", "", "filter by parent item id (#240, 240 or -)")
	current := fs.Bool("current", false, "filter by current git remote and branch")

	if err := fs.Parse(args); err != nil {
		return err
	}

	if *current {
		*remote = currentRemote()
		*branch = currentBranch()
	}

	parent, err := resolveParent(store, *parentRef)
	if err != nil {
		return err
	}

	filterStatus := *status
	if filterStatus == "all" {
		filterStatus = ""
	}

	items, err := store.List(park.ListFilter{
		Status: filterStatus,
		Remote: normalizeRemote(*remote),
		Branch: *branch,
		Tag:    *tag,
		Type:   *typ,
		Parent: parent,
	})
	if err != nil {
		return err
	}
	if parent != "" {
		if err := printParentHeader(store, parent); err != nil {
			return err
		}
	}
	if len(items) == 0 {
		fmt.Println("no parked items")
		return nil
	}
	// Only a tag lookup counts as surfacing; a plain list is a bulk listing.
	if *tag != "" {
		_ = store.RecordUsage(itemUIDs(items), "surfaced", "list-tag")
	}
	fmt.Print(formatItems(items))
	return nil
}

func itemUIDs(items []park.Item) []string {
	uids := make([]string, len(items))
	for i, it := range items {
		uids[i] = it.UID
	}
	return uids
}

// formatItems renders the one-per-item summary used by list and the session hook.
func formatItems(items []park.Item) string {
	var b strings.Builder
	for _, it := range items {
		fmt.Fprintf(&b, "#%d  [%s]  %s\n", it.ID, it.Status, it.Name)
		if it.Description != "" {
			fmt.Fprintf(&b, "     %s\n", it.Description)
		}
		if it.Due != "" {
			fmt.Fprintf(&b, "     due %s\n", it.Due)
		}
		if it.Claim != "" {
			fmt.Fprintf(&b, "     claimed %s\n", it.Claim)
		}
		if it.Remote != "" {
			fmt.Fprintf(&b, "     %s  (%s)\n", it.Remote, it.Branch)
		}
		if it.Tags != "" {
			fmt.Fprintf(&b, "     tags: %s\n", it.Tags)
		}
		b.WriteString("\n")
	}
	return b.String()
}

var itemTypes = []string{"task", "project", "bug", "feature", "chore", "docs", "reference"}
