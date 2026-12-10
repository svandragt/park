package cmd

import (
	"errors"
	"fmt"
	"strings"

	"github.com/svandragt/park/internal/park"
)

// normalizeClaim collapses a claim to one line; a whitespace-only claim is empty.
func normalizeClaim(s string) string { return strings.Join(strings.Fields(s), " ") }

// RunClaim records where work on an item is under way, so other sessions skip it.
// It refuses an item another claim holds; park edit --claim replaces one on purpose.
func RunClaim(store *park.Store, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: park claim <id> <link>")
	}
	id, err := parseID(store, args[0])
	if err != nil {
		return err
	}
	link := normalizeClaim(strings.Join(args[1:], " "))
	if link == "" {
		return fmt.Errorf("usage: park claim <id> <link>")
	}
	var inactive *park.NotActiveError
	var held *park.ClaimedError
	switch err := store.Claim(id, link); {
	case errors.As(err, &inactive):
		return fmt.Errorf("#%d is %s; only an active item can be claimed", id, inactive.Status)
	case errors.As(err, &held):
		return fmt.Errorf("#%d is already claimed by %s; park edit %d --claim <link> replaces it", id, held.Holder, id)
	case err != nil:
		return err
	}
	fmt.Printf("#%d claimed by %s\n", id, link)
	return nil
}

// RunUnclaim clears the claim on an item.
func RunUnclaim(store *park.Store, args []string) error {
	if len(args) == 0 {
		return fmt.Errorf("usage: park unclaim <id>")
	}
	id, err := parseID(store, args[0])
	if err != nil {
		return err
	}
	empty := ""
	if err := store.Update(id, park.UpdateFields{Claim: &empty}); err != nil {
		return err
	}
	fmt.Printf("#%d unclaimed\n", id)
	return nil
}
