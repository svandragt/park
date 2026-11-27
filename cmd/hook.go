package cmd

import (
	"bytes"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"

	"github.com/svandragt/park/internal/db"
	"github.com/svandragt/park/internal/park"
)

// hookCommand is what gets written into the agent config as the SessionStart hook.
const hookCommand = "park hook run"

// hookPreamble frames the item list for the agent. The "do not act on it
// unprompted" clause is load-bearing: without it a parked item reads as a
// to-do list and the agent starts working on it.
const hookPreamble = "Parked work for this project (park CLI). Surface anything relevant to the task at hand; do not act on it unprompted. This list shows names and tags only, so before you start a task, run park search <keywords> and, for a ticket, park list --tag <KEY>. Use park show <id> for detail."

// hookPreambleCompact says the same in fewer bytes, for the compact index.
const hookPreambleCompact = "Parked items here (id name [tags]). Surface anything relevant; do not act on it unprompted. Before a task: park search <words>; for a ticket, park list --tag <KEY>; park show <id> for detail."

// hookContextLimit is how many bytes of additionalContext Claude Code shows
// the agent; park stats counts only the items inside it as surfaced.
const hookContextLimit = 2048

// hookFileCommand and hookFileMatcher are the PostToolUse hook that surfaces
// items about a file when the agent touches it. Claude Code only: Codex has no
// matching event.
const (
	hookFileCommand = "park hook file"
	hookFileMatcher = "Read|Edit|Write|MultiEdit"
	hookFileMax     = 5
)

// hookFilePreamble keeps the same "do not act unprompted" clause as hookPreamble.
const hookFilePreamble = "Parked items about this file; surface them if relevant, do not act unprompted. park show <id> for detail."

// hookPromptCommand is the UserPromptSubmit hook that surfaces items for a
// ticket the user names in a prompt. Claude Code only, like the file hook.
const (
	hookPromptCommand  = "park hook prompt"
	hookPromptMax      = 3  // name matches printed per prompt; park#<id> items are not capped
	hookPromptMaxWords = 50 // longer prompts are pasted output or summaries, not questions
)

// hookPromptPreamble keeps the same "do not act unprompted" clause as hookPreamble.
const hookPromptPreamble = "Parked items for a ticket named in the prompt; surface them if relevant, do not act unprompted. park show <id> for detail."

var (
	promptKeyRe = regexp.MustCompile(`\b[A-Z][A-Z0-9]+-\d+\b`)
	promptNumRe = regexp.MustCompile(`\b\d{3,}\b`)
	parkRefRe   = regexp.MustCompile(`(?i)\bpark#(\d+)\b`)
)

// hookTargets maps agent name to its config file, relative to the home directory.
// Claude Code and Codex share the same hook schema and wire format.
var hookTargets = map[string]string{
	"claude": ".claude/settings.json",
	"codex":  ".codex/hooks.json",
}

func RunHook(dbPath string, args []string) error {
	if len(args) > 0 && args[0] == "run" {
		return hookRunCLI(dbPath, args[1:])
	}
	if len(args) > 0 && args[0] == "file" {
		return hookFileCLI(dbPath)
	}
	if len(args) > 0 && args[0] == "prompt" {
		return hookPromptCLI(dbPath)
	}

	fs := flag.NewFlagSet("hook", flag.ContinueOnError)
	install := fs.Bool("install", false, "merge the hook into the agent config files")
	agent := fs.String("agent", "", "agent to install for (claude/codex); default: every one found")
	settings := fs.String("settings", "", "config file to install into (overrides --agent)")
	if err := fs.Parse(args); err != nil {
		return err
	}
	if !*install {
		printHookConfig()
		return nil
	}
	return installHookFor(*agent, *settings)
}

func printHookConfig() {
	fmt.Printf(`Add this to your agent config to surface parked items at session start:

  %s  (Claude Code)
  %s  (Codex)

{
  "hooks": {
    "SessionStart": [
      { "hooks": [ { "type": "command", "command": %q } ] }
    ]
  }
}

Claude Code only: to also surface items when the agent reads or edits a file
they name, or when you name a ticket in a prompt, add:

{
  "hooks": {
    "PostToolUse": [
      { "matcher": %q, "hooks": [ { "type": "command", "command": %q } ] }
    ],
    "UserPromptSubmit": [
      { "hooks": [ { "type": "command", "command": %q } ] }
    ]
  }
}

Merge into the existing arrays — do not replace them.
Run 'park hook --install' to do this automatically.
`, filepath.Join("~", hookTargets["claude"]), filepath.Join("~", hookTargets["codex"]), hookCommand, hookFileMatcher, hookFileCommand, hookPromptCommand)
}

func installHookFor(agent, settingsPath string) error {
	// --settings alone cannot tell which agent owns the file, so it gets the
	// Claude Code hooks only together with --agent claude.
	if settingsPath != "" {
		return reportInstall(settingsPath, settingsPath, agent == "claude")
	}
	home, err := os.UserHomeDir()
	if err != nil {
		return err
	}
	if agent != "" {
		rel, ok := hookTargets[agent]
		if !ok {
			return fmt.Errorf("unknown agent %q (want claude or codex)", agent)
		}
		return reportInstall(agent, filepath.Join(home, rel), agent == "claude")
	}

	installed := 0
	for _, name := range []string{"claude", "codex"} {
		path := filepath.Join(home, hookTargets[name])
		if _, err := os.Stat(filepath.Dir(path)); err != nil {
			continue // agent not installed on this machine
		}
		if err := reportInstall(name, path, name == "claude"); err != nil {
			return err
		}
		installed++
	}
	if installed == 0 {
		return fmt.Errorf("no agent config directory found; use --agent claude|codex or --settings <path>")
	}
	return nil
}

func reportInstall(name, path string, claude bool) error {
	added, err := installHook(path, claude)
	if err != nil {
		return fmt.Errorf("%s: %w", name, err)
	}
	if !added {
		fmt.Printf("%s: already installed (%s)\n", name, path)
		return nil
	}
	fmt.Printf("%s: hook installed in %s\n", name, path)
	fmt.Println("  Takes effect next session (/hooks forces a reload).")
	return nil
}

// installHook merges the SessionStart hook, and with claude the PostToolUse
// file hook and the UserPromptSubmit prompt hook, into the config file at
// path, preserving every other key and any hooks already registered. Each hook
// is checked on its own, so a config that has only the SessionStart hook still
// gains the others. It reports whether an entry was added.
func installHook(path string, claude bool) (bool, error) {
	cfg := map[string]any{}
	data, err := os.ReadFile(path)
	switch {
	case err == nil:
		if err := json.Unmarshal(data, &cfg); err != nil {
			return false, fmt.Errorf("parse %s: %w", path, err)
		}
	case !os.IsNotExist(err):
		return false, err
	}

	hooks, _ := cfg["hooks"].(map[string]any)
	if hooks == nil {
		hooks = map[string]any{}
	}

	added := addHookEntry(hooks, string(data), "SessionStart", "", hookCommand)
	if claude {
		added = addHookEntry(hooks, string(data), "PostToolUse", hookFileMatcher, hookFileCommand) || added
		added = addHookEntry(hooks, string(data), "UserPromptSubmit", "", hookPromptCommand) || added
	}
	if !added {
		return false, nil
	}
	cfg["hooks"] = hooks

	out, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return false, err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return false, err
	}
	tmp := path + ".park-tmp"
	if err := os.WriteFile(tmp, append(out, '\n'), 0600); err != nil {
		return false, err
	}
	if err := os.Rename(tmp, path); err != nil {
		os.Remove(tmp)
		return false, err
	}
	return true, nil
}

// addHookEntry appends command to hooks[event] unless the config text already
// names it. It reports whether it added the entry.
func addHookEntry(hooks map[string]any, existing, event, matcher, command string) bool {
	if strings.Contains(existing, command) {
		return false
	}
	entry := map[string]any{
		"hooks": []any{map[string]any{"type": "command", "command": command}},
	}
	if matcher != "" {
		entry["matcher"] = matcher
	}
	entries, _ := hooks[event].([]any)
	hooks[event] = append(entries, entry)
	return true
}

// hookRunCLI is the SessionStart hook body. Every failure path is silent: a
// session that opens with a hook error is worse than one with no hook.
func hookRunCLI(dbPath string, args []string) error {
	compact, err := hookRunCompact(args)
	if err != nil {
		return nil
	}
	conn, err := db.Open(dbPath)
	if err != nil {
		return nil
	}
	defer conn.Close()
	return hookRun(park.New(conn), os.Stdin, os.Stdout, compact)
}

// hookRunCompact parses the flags of park hook run.
func hookRunCompact(args []string) (bool, error) {
	fs := flag.NewFlagSet("hook run", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	compact := fs.Bool("compact", true, "drop tags the name repeats and shorten the preamble")
	err := fs.Parse(args)
	return *compact, err
}

// compactTags drops tags that the name or an earlier tag already contains,
// ignoring case. Search still reads the stored tags.
func compactTags(name, tags string) string {
	lowerName := strings.ToLower(name)
	seen := map[string]bool{}
	var keep []string
	for _, t := range strings.Split(tags, ",") {
		t = strings.TrimSpace(t)
		k := strings.ToLower(t)
		if k == "" || seen[k] || strings.Contains(lowerName, k) {
			continue
		}
		seen[k] = true
		keep = append(keep, t)
	}
	return strings.Join(keep, ",")
}

func hookRun(store *park.Store, in io.Reader, out io.Writer, compact bool) error {
	var payload struct {
		Cwd string `json:"cwd"`
	}
	// The hook does not necessarily run in the session's directory, so the
	// payload's cwd is the only reliable source. A wrong directory silently
	// yields another repo's items, which looks identical to "nothing parked".
	if err := json.NewDecoder(in).Decode(&payload); err != nil || payload.Cwd == "" {
		return nil
	}

	remote := normalizeRemote(gitOutput("-C", payload.Cwd, "remote", "get-url", "origin"))
	if remote == "" {
		return nil
	}

	items, err := store.List(park.ListFilter{Status: "active", Remote: remote})
	if err != nil || len(items) == 0 {
		return nil
	}
	branch := gitOutput("-C", payload.Cwd, "branch", "--show-current")
	key := ticketKey(branch)
	// Stable, so each rank keeps List's newest-first order.
	sort.SliceStable(items, func(i, j int) bool {
		return hookRank(items[i], branch, key) < hookRank(items[j], branch, key)
	})

	// systemMessage is the only field the user sees; additionalContext reaches
	// the agent silently.
	recap := fmt.Sprintf("park: %d parked item(s) here", len(items))
	// Claude Code shows the agent only the first 2 KB of hook output, so
	// one line per item keeps more items inside it.
	preamble, line, sep := hookPreamble, "#%d  %s", "  "
	if compact {
		preamble, line, sep = hookPreambleCompact, "%d %s", " "
	}
	var index strings.Builder
	var seen []string
	for _, it := range items {
		recap += fmt.Sprintf("\n  #%d  %s", it.ID, it.Name)
		fmt.Fprintf(&index, line, it.ID, it.Name)
		tags := it.Tags
		if compact {
			tags = compactTags(it.Name, tags)
		}
		if tags != "" {
			fmt.Fprintf(&index, "%s[%s]", sep, tags)
		}
		if len(preamble)+len("\n\n")+index.Len() <= hookContextLimit {
			seen = append(seen, it.UID)
		}
		index.WriteString("\n")
	}

	if err := json.NewEncoder(out).Encode(map[string]any{
		"systemMessage": recap,
		"hookSpecificOutput": map[string]any{
			"hookEventName":     "SessionStart",
			"additionalContext": preamble + "\n\n" + index.String(),
		},
	}); err != nil {
		return err
	}
	_ = store.RecordUsage(seen, "surfaced", "session-hook")
	return nil
}

// hookFileCLI is the PostToolUse hook body. Like hookRunCLI, every failure is silent.
func hookFileCLI(dbPath string) error {
	conn, err := db.Open(dbPath)
	if err != nil {
		return nil
	}
	defer conn.Close()
	return hookFile(park.New(conn), os.Stdin, os.Stdout)
}

// hookFile prints the active items on this repo's remote that name the file
// the agent just touched, each at most once per session.
func hookFile(store *park.Store, in io.Reader, out io.Writer) error {
	var payload struct {
		Cwd       string `json:"cwd"`
		SessionID string `json:"session_id"`
		ToolInput struct {
			FilePath string `json:"file_path"`
		} `json:"tool_input"`
	}
	if err := json.NewDecoder(in).Decode(&payload); err != nil || payload.Cwd == "" || payload.ToolInput.FilePath == "" {
		return nil
	}

	remote := normalizeRemote(gitOutput("-C", payload.Cwd, "remote", "get-url", "origin"))
	top := gitOutput("-C", payload.Cwd, "rev-parse", "--show-toplevel")
	if remote == "" || top == "" {
		return nil
	}
	rel, err := filepath.Rel(top, payload.ToolInput.FilePath)
	if err != nil || !filepath.IsLocal(rel) {
		return nil // relative path, or a file outside the repo
	}
	rel = filepath.ToSlash(rel)

	items, err := store.Mentions(remote, rel)
	if err != nil {
		return nil
	}
	if base := filepath.Base(rel); len(items) == 0 && base != rel {
		// A basename shared by many items (index.php) says nothing about this file.
		if items, err = store.Mentions(remote, base); err != nil || len(items) > hookFileMax {
			return nil
		}
	}

	record := hookShownPath(payload.SessionID)
	items = unshown(items, record)
	if len(items) > hookFileMax {
		items = items[:hookFileMax]
	}
	if len(items) == 0 {
		return nil
	}

	var lines strings.Builder
	for _, it := range items {
		fmt.Fprintf(&lines, "#%d  %s\n", it.ID, it.Name)
	}
	if err := json.NewEncoder(out).Encode(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":     "PostToolUse",
			"additionalContext": hookFilePreamble + "\n\n" + lines.String(),
		},
	}); err != nil {
		return nil
	}
	markShown(record, items)
	_ = store.RecordUsage(itemUIDs(items), "surfaced", "file-hook")
	return nil
}

// hookPromptCLI is the UserPromptSubmit hook body. Most prompts name no ticket,
// so it checks for terms before it opens the database. Every failure is silent.
func hookPromptCLI(dbPath string) error {
	data, err := io.ReadAll(os.Stdin)
	if err != nil {
		return nil
	}
	if _, terms, ids := decodePrompt(bytes.NewReader(data)); len(terms) == 0 && len(ids) == 0 {
		return nil
	}
	conn, err := db.Open(dbPath)
	if err != nil {
		return nil
	}
	defer conn.Close()
	return hookPrompt(park.New(conn), bytes.NewReader(data), os.Stdout)
}

type promptPayload struct {
	Cwd       string `json:"cwd"`
	SessionID string `json:"session_id"`
	Prompt    string `json:"prompt"`
}

// decodePrompt reads the hook payload and extracts the prompt's terms and park
// item IDs. It returns neither for a bad payload, so the caller has nothing to do.
func decodePrompt(in io.Reader) (promptPayload, []string, []int64) {
	var p promptPayload
	if err := json.NewDecoder(in).Decode(&p); err != nil || p.Cwd == "" || p.Prompt == "" {
		return p, nil, nil
	}
	return p, promptTerms(p.Prompt), promptParkIDs(p.Prompt)
}

// promptParkIDs returns the IDs named as park#<id> in a short prompt, in order.
func promptParkIDs(prompt string) []int64 {
	if len(strings.Fields(prompt)) > hookPromptMaxWords {
		return nil
	}
	var ids []int64
	seen := map[int64]bool{}
	for _, m := range parkRefRe.FindAllStringSubmatch(prompt, -1) {
		id, err := strconv.ParseInt(m[1], 10, 64)
		if err == nil && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}

// promptTerms returns the ticket keys (ABC-91) and numbers of 3 or more digits
// (1234, pr#567) in a short prompt. It skips a number with a leading zero, which
// is a file name fragment such as 1-001, and a number that a key already holds.
func promptTerms(prompt string) []string {
	if len(strings.Fields(prompt)) > hookPromptMaxWords {
		return nil
	}
	prompt = parkRefRe.ReplaceAllString(prompt, " ")
	var terms []string
	seen := map[string]bool{}
	add := func(t string) {
		if !seen[t] {
			seen[t] = true
			terms = append(terms, t)
		}
	}
	for _, key := range promptKeyRe.FindAllString(prompt, -1) {
		add(key)
		seen[key[strings.LastIndex(key, "-")+1:]] = true
	}
	for _, n := range promptNumRe.FindAllString(prompt, -1) {
		if !strings.HasPrefix(n, "0") {
			add(n)
		}
	}
	return terms
}

// hookPrompt prints the active items the prompt names as park#<id>, each time,
// then up to hookPromptMax active items on this repo's remote whose name or
// tags hold a ticket key or number from the prompt, each once per session.
func hookPrompt(store *park.Store, in io.Reader, out io.Writer) error {
	payload, terms, ids := decodePrompt(in)
	if len(terms) == 0 && len(ids) == 0 {
		return nil
	}
	var items, named []park.Item
	shown := map[int64]bool{}
	for _, id := range ids {
		// Named explicitly, so any remote counts.
		if it, err := store.Get(id); err == nil && it != nil && it.Status == "active" {
			shown[it.ID] = true
			items = append(items, *it)
		}
	}
	record := hookShownPath(payload.SessionID)
	if len(terms) == 0 {
		// park#<id> only: no git call needed.
	} else if remote := normalizeRemote(gitOutput("-C", payload.Cwd, "remote", "get-url", "origin")); remote != "" {
		// All matches: the session filter below may drop the best ones. On an
		// error, skip the name matches so the explicit items still print.
		if matches, err := store.NameMatches(remote, terms, -1); err == nil {
			for _, it := range unshown(matches, record) {
				if !shown[it.ID] {
					named = append(named, it)
				}
			}
		}
	}

	if len(named) > hookPromptMax {
		named = named[:hookPromptMax]
	}
	items = append(items, named...)
	if len(items) == 0 {
		return nil
	}

	var lines strings.Builder
	for _, it := range items {
		fmt.Fprintf(&lines, "#%d  %s\n", it.ID, it.Name)
	}
	if err := json.NewEncoder(out).Encode(map[string]any{
		"hookSpecificOutput": map[string]any{
			"hookEventName":     "UserPromptSubmit",
			"additionalContext": hookPromptPreamble + "\n\n" + lines.String(),
		},
	}); err != nil {
		return nil
	}
	markShown(record, items)
	// Only name matches count as surfaced: the prompt named the others itself.
	var surfaced []park.Item
	for _, it := range items {
		if !shown[it.ID] {
			surfaced = append(surfaced, it)
		}
	}
	_ = store.RecordUsage(itemUIDs(surfaced), "surfaced", "prompt-hook")
	return nil
}

// hookShownPath is where a session records the item IDs it has been shown. It
// returns "" without a usable session id, which turns the dedup off.
func hookShownPath(sessionID string) string {
	id := strings.Map(func(r rune) rune {
		if r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' {
			return r
		}
		return -1
	}, sessionID)
	if id == "" {
		return ""
	}
	return filepath.Join(os.TempDir(), "park-hook-"+id)
}

// unshown drops the items whose ID the record file already lists.
func unshown(items []park.Item, record string) []park.Item {
	data, err := os.ReadFile(record)
	if record == "" || err != nil {
		return items
	}
	seen := map[string]bool{}
	for _, id := range strings.Fields(string(data)) {
		seen[id] = true
	}
	var keep []park.Item
	for _, it := range items {
		if !seen[strconv.FormatInt(it.ID, 10)] {
			keep = append(keep, it)
		}
	}
	return keep
}

// markShown appends the item IDs to the record file; a failure only means the
// items may show again.
func markShown(record string, items []park.Item) {
	if record == "" {
		return
	}
	f, err := os.OpenFile(record, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0600)
	if err != nil {
		return
	}
	defer f.Close()
	for _, it := range items {
		fmt.Fprintln(f, it.ID)
	}
}

// ticketKeyRe matches a Jira-style key (ABC-123) or a bare number (1234) at the
// start of a branch path segment, ending it or followed by "-" or "_".
var ticketKeyRe = regexp.MustCompile(`^([A-Za-z][A-Za-z0-9]*-[0-9]+|[0-9]+)([-_]|$)`)

// ticketKey returns the uppercased ticket key that starts the first path
// segment able to hold one (feature/ABC-123-slug, ABC-123/fix), or "".
func ticketKey(branch string) string {
	for _, seg := range strings.Split(branch, "/") {
		if m := ticketKeyRe.FindStringSubmatch(seg); m != nil {
			return strings.ToUpper(m[1])
		}
	}
	return ""
}

// hookRank puts items on the session's branch first, then items tagged with
// its ticket key, then the rest. The 2 KB limit cuts the list, so order decides
// what the agent sees.
func hookRank(it park.Item, branch, key string) int {
	if branch != "" && it.Branch == branch {
		return 0
	}
	if key != "" {
		for _, t := range strings.Split(it.Tags, ",") {
			if strings.EqualFold(strings.TrimSpace(t), key) {
				return 1
			}
		}
	}
	return 2
}
