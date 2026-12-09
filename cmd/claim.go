package cmd

import (
	"fmt"
	"strings"

	"github.com/svandragt/park/internal/park"
)

// RunClaim records where work on an item is under way, so other sessions skip it.
func RunClaim(store *park.Store, args []string) error {
	if len(args) < 2 {
		return fmt.Errorf("usage: park claim <id> <link>")
	}
	id, err := parseID(store, args[0])
	if err != nil {
		return err
	}
	link := strings.TrimSpace(strings.Join(args[1:], " "))
	if link == "" {
		return fmt.Errorf("usage: park claim <id> <link>")
	}
	if err := store.Update(id, park.UpdateFields{Claim: &link}); err != nil {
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
