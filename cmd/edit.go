package cmd

import (
	"errors"
	"flag"
	"fmt"

	"github.com/svandragt/park/internal/park"
)

func RunEdit(store *park.Store, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: park edit <id> [flags]")
	}
	id, err := parseID(store, args[0])
	if err != nil {
		return err
	}

	fs := flag.NewFlagSet("edit", flag.ContinueOnError)
	name := fs.String("name", "", "new title")
	desc := fs.String("desc", "", "new description")
	body := fs.String("body", "", "new body")
	why := fs.String("why", "", "new why")
	how := fs.String("how", "", "new how-to-apply")
	appendBody := fs.String("append-body", "", "text to add after the current body")
	appendHow := fs.String("append-how", "", "text to add after the current how-to-apply")
	tags := fs.String("tags", "", "new tags")
	typ := fs.String("type", "", "new type")
	status := fs.String("status", "", "new status (active/resolved/archived)")
	parentRef := fs.String("parent", "", "new parent item id (#240, 240 or - for most recent; empty clears)")
	remote := fs.String("remote", "", "new git remote URL; also clears the branch; empty clears both")
	due := fs.String("due", "", "new due date (YYYY-MM-DD; empty clears)")
	claim := fs.String("claim", "", "link or text naming where the work is under way (empty clears)")

	if err := fs.Parse(args[1:]); err != nil {
		return err
	}

	f := park.UpdateFields{}
	statusSet, parentSet := false, false
	var appendBodySet, appendHowSet bool
	fs.Visit(func(fl *flag.Flag) {
		switch fl.Name {
		case "name":
			f.Name = name
		case "desc":
			f.Description = desc
		case "body":
			f.Body = body
		case "why":
			f.Why = why
		case "how":
			f.HowToApply = how
		case "tags":
			f.Tags = tags
		case "type":
			f.Type = typ
		case "append-body":
			appendBodySet = true
		case "append-how":
			appendHowSet = true
		case "status":
			statusSet = true
		case "parent":
			parentSet = true
		case "remote":
			v, empty := normalizeRemote(*remote), ""
			f.Remote, f.Branch = &v, &empty
		case "due":
			f.Due = due
		case "claim":
			v := normalizeClaim(*claim)
			f.Claim = &v
		}
	})

	if appendBodySet || appendHowSet {
		if (appendBodySet && f.Body != nil) || (appendHowSet && f.HowToApply != nil) {
			return fmt.Errorf("use either a field flag or its --append- flag, not both")
		}
		cur, err := store.Get(id)
		if err != nil {
			return err
		}
		if appendBodySet {
			v := appendText(cur.Body, *appendBody)
			f.Body = &v
		}
		if appendHowSet {
			v := appendText(cur.HowToApply, *appendHow)
			f.HowToApply = &v
		}
	}

	if parentSet {
		uid, err := resolveParent(store, *parentRef)
		if err != nil {
			return err
		}
		self, err := store.Get(id)
		if err != nil {
			return err
		}
		if uid == self.UID {
			return fmt.Errorf("#%d cannot be its own parent", id)
		}
		f.Parent = &uid
	}

	if f.Due != nil {
		if err := validateDue(*f.Due); err != nil {
			return err
		}
	}

	if statusSet {
		switch *status {
		case "active", "resolved", "archived":
		default:
			return fmt.Errorf("invalid status %q (want active/resolved/archived)", *status)
		}
	}

	claiming := f.Claim != nil && *f.Claim != ""
	var prev *park.Item
	if statusSet || claiming {
		var err error
		if prev, err = store.Get(id); err != nil {
			return err
		}
	}
	if claiming {
		effective := prev.Status
		if statusSet {
			effective = *status
		}
		if effective != "active" {
			return fmt.Errorf("#%d is %s; only an active item can be claimed", id, effective)
		}
	}
	// Status first: a claim in the same edit lands only on an active row.
	if statusSet {
		if err := store.SetStatus(id, *status); err != nil {
			return err
		}
		recordClose(store, prev, *status)
	}
	var inactive *park.NotActiveError
	if err := store.Update(id, f); errors.As(err, &inactive) {
		return fmt.Errorf("#%d is %s; only an active item can be claimed", id, inactive.Status)
	} else if err != nil {
		return err
	}
	fmt.Printf("#%d updated\n", id)
	if statusSet && *status == "resolved" {
		return warnOpenChildren(store, id)
	}
	return nil
}

func appendText(cur, add string) string {
	if cur == "" {
		return add
	}
	return cur + "\n\n" + add
}
