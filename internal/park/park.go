package park

import (
	"database/sql"
	"errors"
	"strings"
	"time"

	"github.com/svandragt/park/internal/synclog"
)

var ErrNotFound = errors.New("park item not found")

// NotActiveError reports a claim on an item whose status is not active.
type NotActiveError struct{ Status string }

func (e *NotActiveError) Error() string { return "item is " + e.Status + ", not active" }

// ClaimedError reports a claim on an item another claim already holds.
type ClaimedError struct{ Holder string }

func (e *ClaimedError) Error() string { return "item is already claimed by " + e.Holder }

type Item struct {
	ID          int64
	Name        string
	Description string
	Type        string
	Body        string
	Why         string
	HowToApply  string
	Remote      string
	Branch      string
	Tags        string
	Status      string
	Device      string
	UID         string
	Parent      string // parent item's UID, empty for none
	Due         string // YYYY-MM-DD, empty for none
	Claim       string // link or text naming where the work is under way, empty for none
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Sink receives one event per successful write, best-effort. A nil sink
// (the default) keeps today's single-machine behaviour unchanged.
type Sink interface {
	Emit(ev synclog.Event) error
}

type Store struct {
	db   *sql.DB
	sink Sink
}

func New(db *sql.DB) *Store {
	return &Store{db: db}
}

func (s *Store) DB() *sql.DB { return s.db }

// SetSink wires up the sync log sink. Pass nil to disable emission again.
func (s *Store) SetSink(sink Sink) { s.sink = sink }

// emit is best-effort: a broken sink must never fail the caller's command,
// since the log is reconciled later by the (not-yet-built) fold path.
func (s *Store) emit(ev synclog.Event) {
	if s.sink == nil {
		return
	}
	s.sink.Emit(ev)
}

func (s *Store) Add(item Item) (int64, error) {
	uid := synclog.NewULID()
	res, err := s.db.Exec(`
INSERT INTO parks (name, description, type, body, why, how_to_apply, remote, branch, tags, device, uid, parent, due, claim)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		item.Name, item.Description, item.Type, item.Body,
		item.Why, item.HowToApply, item.Remote, item.Branch,
		item.Tags, item.Device, uid, item.Parent, item.Due, item.Claim,
	)
	if err != nil {
		return 0, err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return 0, err
	}
	s.emit(synclog.Event{
		UID: uid,
		Op:  "add",
		TS:  time.Now().UTC().Format(time.RFC3339Nano),
		Fields: map[string]any{
			"name": item.Name, "description": item.Description, "type": item.Type,
			"body": item.Body, "why": item.Why, "how_to_apply": item.HowToApply,
			"remote": item.Remote, "branch": item.Branch, "tags": item.Tags,
			"status": "active", "device": item.Device, "parent": item.Parent, "due": item.Due, "claim": item.Claim,
		},
	})
	return id, nil
}

type ListFilter struct {
	Status string
	Remote string
	Branch string
	Tag    string
	Type   string
	Parent string // parent item's UID
}

func (s *Store) List(f ListFilter) ([]Item, error) {
	query := `SELECT id, name, description, type, body, why, how_to_apply, remote, branch, tags, status, device, uid, parent, due, claim, created_at, updated_at FROM parks WHERE 1=1`
	args := []any{}

	if f.Status != "" {
		query += ` AND status = ?`
		args = append(args, f.Status)
	}
	if f.Remote != "" {
		query += ` AND remote = ?`
		args = append(args, f.Remote)
	}
	if f.Branch != "" {
		query += ` AND branch = ?`
		args = append(args, f.Branch)
	}
	if f.Tag != "" {
		query += ` AND (',' || tags || ',' LIKE ? ESCAPE '\')`
		args = append(args, "%,"+likeEscaper.Replace(f.Tag)+",%")
	}
	if f.Type != "" {
		query += ` AND type = ?`
		args = append(args, f.Type)
	}
	if f.Parent != "" {
		query += ` AND parent = ?`
		args = append(args, f.Parent)
	}
	query += ` ORDER BY updated_at DESC, id DESC`

	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRows(rows)
}

// likeEscaper makes text match literally inside a LIKE pattern with ESCAPE '\'.
var likeEscaper = strings.NewReplacer(`\`, `\\`, `%`, `\%`, `_`, `\_`)

// Mentions returns the active items on remote whose name, description, body,
// why or how_to_apply contain text. LIKE ignores ASCII case.
func (s *Store) Mentions(remote, text string) ([]Item, error) {
	pat := "%" + likeEscaper.Replace(text) + "%"
	rows, err := s.db.Query(`SELECT id, name, description, type, body, why, how_to_apply, remote, branch, tags, status, device, uid, parent, due, claim, created_at, updated_at FROM parks
WHERE status = 'active' AND remote = ?
  AND (name LIKE ? ESCAPE '\' OR description LIKE ? ESCAPE '\' OR body LIKE ? ESCAPE '\' OR why LIKE ? ESCAPE '\' OR how_to_apply LIKE ? ESCAPE '\')
ORDER BY updated_at DESC, id DESC`, remote, pat, pat, pat, pat, pat)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRows(rows)
}

// Due returns the active items whose due date is today (a YYYY-MM-DD string)
// or earlier and whose remote is the given one or empty, most overdue first
// (then newest updated). An
// empty remote argument returns only the items with no remote.
func (s *Store) Due(today, remote string) ([]Item, error) {
	rows, err := s.db.Query(`SELECT id, name, description, type, body, why, how_to_apply, remote, branch, tags, status, device, uid, parent, due, claim, created_at, updated_at FROM parks
WHERE status = 'active' AND due != '' AND due <= ? AND (remote = '' OR remote = ?)
ORDER BY due ASC, updated_at DESC, id DESC`, today, remote)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRows(rows)
}

func (s *Store) Search(keyword string, f ListFilter) ([]Item, error) {
	query := `
SELECT p.id, p.name, p.description, p.type, p.body, p.why, p.how_to_apply,
       p.remote, p.branch, p.tags, p.status, p.device, p.uid, p.parent, p.due, p.claim, p.created_at, p.updated_at
FROM parks_fts f
JOIN parks p ON p.id = f.rowid
WHERE parks_fts MATCH ?`
	args := []any{ftsQuery(keyword)}
	if f.Status != "" {
		query += ` AND p.status = ?`
		args = append(args, f.Status)
	}
	if f.Remote != "" {
		query += ` AND p.remote = ?`
		args = append(args, f.Remote)
	}
	if f.Branch != "" {
		query += ` AND p.branch = ?`
		args = append(args, f.Branch)
	}
	if f.Tag != "" {
		query += ` AND (',' || p.tags || ',' LIKE ? ESCAPE '\')`
		args = append(args, "%,"+likeEscaper.Replace(f.Tag)+",%")
	}
	if f.Type != "" {
		query += ` AND p.type = ?`
		args = append(args, f.Type)
	}
	if f.Parent != "" {
		query += ` AND p.parent = ?`
		args = append(args, f.Parent)
	}
	query += ` ORDER BY bm25(parks_fts)`
	rows, err := s.db.Query(query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	return scanRows(rows)
}

func scanRows(rows *sql.Rows) ([]Item, error) {
	var items []Item
	for rows.Next() {
		var it Item
		if err := rows.Scan(&it.ID, &it.Name, &it.Description, &it.Type, &it.Body,
			&it.Why, &it.HowToApply, &it.Remote, &it.Branch, &it.Tags,
			&it.Status, &it.Device, &it.UID, &it.Parent, &it.Due, &it.Claim, &it.CreatedAt, &it.UpdatedAt); err != nil {
			return nil, err
		}
		items = append(items, it)
	}
	return items, nil
}

func (s *Store) Get(id int64) (*Item, error) {
	return s.getWhere(`id = ?`, id)
}

func (s *Store) GetByUID(uid string) (*Item, error) {
	return s.getWhere(`uid = ?`, uid)
}

// Children returns the direct children of the item with the given uid, in
// every status, so callers can count how many are done.
func (s *Store) Children(uid string) ([]Item, error) {
	if uid == "" {
		return nil, nil
	}
	return s.List(ListFilter{Parent: uid})
}

func (s *Store) getWhere(where string, arg any) (*Item, error) {
	row := s.db.QueryRow(`SELECT id, name, description, type, body, why, how_to_apply, remote, branch, tags, status, device, uid, parent, due, claim, created_at, updated_at FROM parks WHERE `+where, arg)
	var it Item
	if err := row.Scan(&it.ID, &it.Name, &it.Description, &it.Type, &it.Body,
		&it.Why, &it.HowToApply, &it.Remote, &it.Branch, &it.Tags,
		&it.Status, &it.Device, &it.UID, &it.Parent, &it.Due, &it.Claim, &it.CreatedAt, &it.UpdatedAt); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	return &it, nil
}

type UpdateFields struct {
	Name        *string
	Description *string
	Body        *string
	Why         *string
	HowToApply  *string
	Tags        *string
	Type        *string
	Parent      *string
	Remote      *string
	Branch      *string
	Due         *string
	Claim       *string
}

// Claim sets the claim of an active, unclaimed item in one statement, so two
// sessions cannot both win. Claiming with the link the item already holds
// succeeds and writes nothing.
func (s *Store) Claim(id int64, link string) error {
	res, err := s.db.Exec(`UPDATE parks SET claim = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ? AND status = 'active' AND claim = ''`, link, id)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 1 {
		if uid, err := s.uidFor(id); err == nil {
			s.emit(synclog.Event{UID: uid, Op: "edit", TS: time.Now().UTC().Format(time.RFC3339Nano), Fields: map[string]any{"claim": link}})
		}
		return nil
	}
	it, err := s.Get(id)
	if err != nil {
		return err
	}
	switch {
	case it.Status != "active":
		return &NotActiveError{it.Status}
	case it.Claim == link:
		return nil
	}
	return &ClaimedError{it.Claim}
}

func (s *Store) Update(id int64, f UpdateFields) error {
	sets := []string{}
	args := []any{}
	fields := map[string]any{}
	if f.Name != nil {
		sets = append(sets, "name = ?")
		args = append(args, *f.Name)
		fields["name"] = *f.Name
	}
	if f.Description != nil {
		sets = append(sets, "description = ?")
		args = append(args, *f.Description)
		fields["description"] = *f.Description
	}
	if f.Body != nil {
		sets = append(sets, "body = ?")
		args = append(args, *f.Body)
		fields["body"] = *f.Body
	}
	if f.Why != nil {
		sets = append(sets, "why = ?")
		args = append(args, *f.Why)
		fields["why"] = *f.Why
	}
	if f.HowToApply != nil {
		sets = append(sets, "how_to_apply = ?")
		args = append(args, *f.HowToApply)
		fields["how_to_apply"] = *f.HowToApply
	}
	if f.Tags != nil {
		sets = append(sets, "tags = ?")
		args = append(args, *f.Tags)
		fields["tags"] = *f.Tags
	}
	if f.Type != nil {
		sets = append(sets, "type = ?")
		args = append(args, *f.Type)
		fields["type"] = *f.Type
	}
	if f.Parent != nil {
		sets = append(sets, "parent = ?")
		args = append(args, *f.Parent)
		fields["parent"] = *f.Parent
	}
	if f.Remote != nil {
		sets = append(sets, "remote = ?")
		args = append(args, *f.Remote)
		fields["remote"] = *f.Remote
	}
	if f.Branch != nil {
		sets = append(sets, "branch = ?")
		args = append(args, *f.Branch)
		fields["branch"] = *f.Branch
	}
	if f.Due != nil {
		sets = append(sets, "due = ?")
		args = append(args, *f.Due)
		fields["due"] = *f.Due
	}
	claiming := f.Claim != nil && *f.Claim != ""
	if f.Claim != nil {
		sets = append(sets, "claim = ?")
		args = append(args, *f.Claim)
		fields["claim"] = *f.Claim
	}
	if len(sets) == 0 {
		return nil
	}
	args = append(args, id)
	query := "UPDATE parks SET updated_at = CURRENT_TIMESTAMP"
	for _, s := range sets {
		query += ", " + s
	}
	query += " WHERE id = ?"
	if claiming {
		// A close can run between the caller's status check and this write; then nothing is written.
		query += " AND status = 'active'"
	}
	res, err := s.db.Exec(query, args...)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		it, err := s.Get(id)
		if err != nil {
			return err
		}
		return &NotActiveError{it.Status}
	}
	if uid, err := s.uidFor(id); err == nil {
		s.emit(synclog.Event{UID: uid, Op: "edit", TS: time.Now().UTC().Format(time.RFC3339Nano), Fields: fields})
	}
	return nil
}

func (s *Store) UpdateRemote(oldURL, newURL string) (int64, error) {
	uids, err := s.uidsWhere(`remote = ?`, oldURL)
	if err != nil {
		return 0, err
	}
	res, err := s.db.Exec(`UPDATE parks SET remote = ?, updated_at = CURRENT_TIMESTAMP WHERE remote = ?`, newURL, oldURL)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	for _, uid := range uids {
		s.emit(synclog.Event{UID: uid, Op: "edit", TS: time.Now().UTC().Format(time.RFC3339Nano), Fields: map[string]any{"remote": newURL}})
	}
	return n, nil
}

// RetypeAll changes the type of every item of type oldType, emitting one edit
// event per item so other devices converge.
func (s *Store) RetypeAll(oldType, newType string) (int64, error) {
	uids, err := s.uidsWhere(`type = ?`, oldType)
	if err != nil {
		return 0, err
	}
	res, err := s.db.Exec(`UPDATE parks SET type = ?, updated_at = CURRENT_TIMESTAMP WHERE type = ?`, newType, oldType)
	if err != nil {
		return 0, err
	}
	n, err := res.RowsAffected()
	if err != nil {
		return 0, err
	}
	for _, uid := range uids {
		s.emit(synclog.Event{UID: uid, Op: "edit", TS: time.Now().UTC().Format(time.RFC3339Nano), Fields: map[string]any{"type": newType}})
	}
	return n, nil
}

// orphanChildren clears parent on the children of items about to be deleted,
// so no item points at a uid that no longer exists.
func (s *Store) orphanChildren(parentUIDs ...string) error {
	for _, parent := range parentUIDs {
		uids, err := s.uidsWhere(`parent = ?`, parent)
		if err != nil {
			return err
		}
		if _, err := s.db.Exec(`UPDATE parks SET parent = '', updated_at = CURRENT_TIMESTAMP WHERE parent = ?`, parent); err != nil {
			return err
		}
		for _, uid := range uids {
			s.emit(synclog.Event{UID: uid, Op: "edit", TS: time.Now().UTC().Format(time.RFC3339Nano), Fields: map[string]any{"parent": ""}})
		}
	}
	return nil
}

// uidFor looks up a single item's uid so a write's sync event can carry it
// without threading uid through every call site.
func (s *Store) uidFor(id int64) (string, error) {
	var uid string
	err := s.db.QueryRow(`SELECT uid FROM parks WHERE id = ?`, id).Scan(&uid)
	return uid, err
}

// uidsWhere collects uids affected by a bulk write before it runs, since the
// rows (or their old values) may be gone or changed afterwards.
func (s *Store) uidsWhere(where string, args ...any) ([]string, error) {
	rows, err := s.db.Query(`SELECT uid FROM parks WHERE `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var uids []string
	for rows.Next() {
		var uid string
		if err := rows.Scan(&uid); err != nil {
			return nil, err
		}
		uids = append(uids, uid)
	}
	return uids, rows.Err()
}

func (s *Store) GetLast() (*Item, error) {
	items, err := s.List(ListFilter{})
	if err != nil {
		return nil, err
	}
	if len(items) == 0 {
		return nil, ErrNotFound
	}
	return &items[0], nil
}

func (s *Store) Prune(before time.Time) (int64, error) {
	cutoff := before.UTC().Format("2006-01-02 15:04:05")
	uids, err := s.uidsWhere(`status IN ('resolved','archived') AND updated_at < ?`, cutoff)
	if err != nil {
		return 0, err
	}
	if err := s.orphanChildren(uids...); err != nil {
		return 0, err
	}
	res, err := s.db.Exec(
		`DELETE FROM parks WHERE status IN ('resolved','archived') AND updated_at < ?`,
		cutoff,
	)
	if err != nil {
		return 0, err
	}
	n, _ := res.RowsAffected()
	for _, uid := range uids {
		s.emit(synclog.Event{UID: uid, Op: "delete", TS: time.Now().UTC().Format(time.RFC3339Nano)})
	}
	return n, nil
}

func (s *Store) Delete(id int64) error {
	uid, uidErr := s.uidFor(id)
	if uidErr == nil {
		if err := s.orphanChildren(uid); err != nil {
			return err
		}
	}
	res, err := s.db.Exec(`DELETE FROM parks WHERE id = ?`, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	if uidErr == nil {
		s.emit(synclog.Event{UID: uid, Op: "delete", TS: time.Now().UTC().Format(time.RFC3339Nano)})
	}
	return nil
}

func (s *Store) SetStatus(id int64, status string) error {
	query, fields := `UPDATE parks SET status = ?, updated_at = CURRENT_TIMESTAMP WHERE id = ?`, map[string]any{"status": status}
	if status == "resolved" || status == "archived" {
		// A closed item is no longer being worked on, so a reopened one starts unclaimed.
		query = `UPDATE parks SET status = ?, claim = '', updated_at = CURRENT_TIMESTAMP WHERE id = ?`
		fields["claim"] = ""
	}
	res, err := s.db.Exec(query, status, id)
	if err != nil {
		return err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return ErrNotFound
	}
	if uid, err := s.uidFor(id); err == nil {
		s.emit(synclog.Event{UID: uid, Op: "status", TS: time.Now().UTC().Format(time.RFC3339Nano), Fields: fields})
	}
	return nil
}

// ftsQuery quotes each word as an FTS5 string, so "-", ":" and quotes in
// input such as ABC-716 search as text instead of parsing as operators.
func ftsQuery(keyword string) string {
	words := strings.Fields(keyword)
	for i, w := range words {
		words[i] = `"` + strings.ReplaceAll(w, `"`, `""`) + `"`
	}
	return strings.Join(words, " ")
}
