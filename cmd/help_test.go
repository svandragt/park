package cmd

import (
	"strings"
	"testing"
)

func TestHelpText_ListsAllSubcommands(t *testing.T) {
	out := HelpText()
	for _, name := range []string{
		"add", "edit", "list", "search", "show",
		"done", "archive", "reopen", "  claim <id>", "  unclaim <id>", "delete",
		"prune", "stats", "migrate", "rename-remote", "retype", "hook", "help",
	} {
		if !strings.Contains(out, name) {
			t.Errorf("HelpText() missing subcommand %q", name)
		}
	}
}

func TestHelpText_MentionsPARK_DB(t *testing.T) {
	if !strings.Contains(HelpText(), "PARK_DB") {
		t.Error("HelpText() should mention PARK_DB env var")
	}
}

func TestHelpText_MentionsPARK_SCRATCH_DB(t *testing.T) {
	if !strings.Contains(HelpText(), "PARK_SCRATCH_DB") {
		t.Error("HelpText() should mention PARK_SCRATCH_DB env var")
	}
}
