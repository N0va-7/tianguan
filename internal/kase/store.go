package kase

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"tianguan/internal/ids"
)

var ErrNotFound = errors.New("case not found")

type Store struct {
	db   *sql.DB
	Emit func(Event)
}

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func nowUTC() time.Time             { return time.Now().UTC().Truncate(time.Microsecond) }
func timeString(t time.Time) string { return t.UTC().Format(time.RFC3339) }
func parseTime(s string) time.Time  { t, _ := time.Parse(time.RFC3339, s); return t }

func ValidateSeverity(v string) bool {
	switch v {
	case "critical", "high", "medium", "low", "info":
		return true
	default:
		return false
	}
}

func ValidateStatus(v string) bool {
	switch v {
	case "open", "investigating", "resolved", "false_positive":
		return true
	default:
		return false
	}
}

func ValidateLinkKind(v string) bool {
	switch v {
	case "alert", "session", "workflow_run", "ssh_audit":
		return true
	default:
		return false
	}
}

func cleanTags(tags []string) []string {
	seen := map[string]bool{}
	out := []string{}
	for _, tag := range tags {
		tag = strings.TrimSpace(tag)
		if tag != "" && !seen[tag] {
			seen[tag] = true
			out = append(out, tag)
		}
	}
	sort.Strings(out)
	return out
}

func normalizeActor(actor string) string {
	actor = strings.TrimSpace(actor)
	if actor == "" {
		return "user:unknown"
	}
	return actor
}

func (s *Store) insertEvent(ctx context.Context, q interface {
	ExecContext(context.Context, string, ...any) (sql.Result, error)
}, caseID, actor, action string, detail map[string]any, at time.Time) (*Event, error) {
	if detail == nil {
		detail = map[string]any{}
	}
	payload, err := json.Marshal(detail)
	if err != nil {
		return nil, err
	}
	ev := &Event{ID: ids.ULID(), CaseID: caseID, Actor: normalizeActor(actor), Action: action, Detail: detail, CreatedAt: at}
	_, err = q.ExecContext(ctx, `INSERT INTO case_events(id,case_id,actor,action,detail_json,created_at) VALUES (?,?,?,?,?,?)`, ev.ID, ev.CaseID, ev.Actor, ev.Action, string(payload), timeString(at))
	if err != nil {
		return nil, err
	}
	return ev, nil
}

func (s *Store) emit(events ...*Event) {
	if s.Emit == nil {
		return
	}
	for _, ev := range events {
		if ev != nil {
			s.Emit(*ev)
		}
	}
}

func (s *Store) Create(ctx context.Context, input Input, actor string) (*Details, error) {
	title := strings.TrimSpace(input.Title)
	if title == "" {
		return nil, fmt.Errorf("title is required")
	}
	severity := strings.ToLower(strings.TrimSpace(input.Severity))
	if severity == "" {
		severity = "medium"
	}
	if !ValidateSeverity(severity) {
		return nil, fmt.Errorf("severity must be critical|high|medium|low|info")
	}
	for _, link := range input.Links {
		if err := s.validateLinkTarget(ctx, link.Kind, link.RefID); err != nil {
			return nil, err
		}
	}
	now := nowUTC()
	c := &Case{ID: ids.ULID(), Title: title, Severity: severity, Status: "open", Summary: input.Summary, Tags: cleanTags(input.Tags), CreatedAt: now, UpdatedAt: now}
	c.DisplayID = displayID(c.ID)
	tagsJSON, err := json.Marshal(c.Tags)
	if err != nil {
		return nil, err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `INSERT INTO cases(id,title,severity,status,summary,tags_json,created_at,updated_at) VALUES (?,?,?,?,?,?,?,?)`, c.ID, c.Title, c.Severity, c.Status, c.Summary, string(tagsJSON), timeString(now), timeString(now)); err != nil {
		return nil, err
	}
	events := []*Event{}
	ev, err := s.insertEvent(ctx, tx, c.ID, actor, "create", map[string]any{"title": c.Title, "severity": c.Severity}, now)
	if err != nil {
		return nil, err
	}
	events = append(events, ev)
	links := []Link{}
	for _, inputLink := range input.Links {
		link, err := s.insertLink(ctx, tx, c.ID, inputLink.Kind, inputLink.RefID, now)
		if err != nil {
			return nil, err
		}
		if link != nil {
			links = append(links, *link)
			ev, err := s.insertEvent(ctx, tx, c.ID, actor, "link", map[string]any{"kind": link.Kind, "ref_id": link.RefID}, now)
			if err != nil {
				return nil, err
			}
			events = append(events, ev)
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.emit(events...)
	for i := range links {
		links[i].Summary = s.linkSummary(ctx, links[i].Kind, links[i].RefID)
	}
	return &Details{Case: c, Links: links}, nil
}

func scanCase(row interface{ Scan(...any) error }) (*Case, error) {
	var c Case
	var tags, created, updated string
	var closed sql.NullString
	if err := row.Scan(&c.ID, &c.Title, &c.Severity, &c.Status, &c.Summary, &tags, &created, &updated, &closed); err != nil {
		return nil, err
	}
	c.DisplayID = displayID(c.ID)
	c.Tags = []string{}
	_ = json.Unmarshal([]byte(tags), &c.Tags)
	c.CreatedAt = parseTime(created)
	c.UpdatedAt = parseTime(updated)
	if closed.Valid {
		t := parseTime(closed.String)
		c.ClosedAt = &t
	}
	return &c, nil
}

func (s *Store) resolveID(ctx context.Context, id string) (string, error) {
	id = strings.TrimSpace(id)
	if !strings.HasPrefix(strings.ToUpper(id), "C-") {
		return id, nil
	}
	suffix := strings.ToUpper(strings.TrimPrefix(strings.ToUpper(id), "C-"))
	if suffix == "" || len(suffix) > 26 {
		return id, nil
	}
	rows, err := s.db.QueryContext(ctx, `SELECT id FROM cases WHERE substr(id, -?) = ? LIMIT 2`, len(suffix), suffix)
	if err != nil {
		return "", err
	}
	idsFound := []string{}
	for rows.Next() {
		var found string
		if err := rows.Scan(&found); err != nil {
			rows.Close()
			return "", err
		}
		idsFound = append(idsFound, found)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return "", err
	}
	if err := rows.Close(); err != nil {
		return "", err
	}
	if len(idsFound) == 0 {
		return "", ErrNotFound
	}
	if len(idsFound) > 1 {
		return "", fmt.Errorf("display id %q is ambiguous; use the full case id", id)
	}
	return idsFound[0], nil
}

const caseColumns = `id,title,severity,status,summary,tags_json,created_at,updated_at,closed_at`

func (s *Store) Get(ctx context.Context, id string) (*Case, error) {
	id, err := s.resolveID(ctx, id)
	if err != nil {
		return nil, err
	}
	c, err := scanCase(s.db.QueryRowContext(ctx, `SELECT `+caseColumns+` FROM cases WHERE id=?`, id))
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	return c, err
}

func (s *Store) Details(ctx context.Context, id string) (*Details, error) {
	c, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	links, err := s.Links(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	return &Details{Case: c, Links: links}, nil
}

func likeContains(value string) string {
	escaped := strings.ReplaceAll(value, `\`, `\\`)
	escaped = strings.ReplaceAll(escaped, `%`, `\%`)
	escaped = strings.ReplaceAll(escaped, `_`, `\_`)
	return "%" + escaped + "%"
}

func (s *Store) List(ctx context.Context, f Filter) ([]Case, int, error) {
	where := []string{}
	args := []any{}
	if f.Status != "" {
		where = append(where, "status=?")
		args = append(args, strings.ToLower(f.Status))
	}
	if f.Severity != "" {
		where = append(where, "severity=?")
		args = append(args, strings.ToLower(f.Severity))
	}
	if f.Query != "" {
		where = append(where, "(title LIKE ? ESCAPE '\\' OR summary LIKE ? ESCAPE '\\')")
		like := likeContains(f.Query)
		args = append(args, like, like)
	}
	clause := ""
	if len(where) > 0 {
		clause = " WHERE " + strings.Join(where, " AND ")
	}
	var total int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM cases`+clause, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	limit := f.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 500 {
		limit = 500
	}
	queryArgs := append(append([]any{}, args...), limit, f.Offset)
	rows, err := s.db.QueryContext(ctx, `SELECT `+caseColumns+` FROM cases`+clause+` ORDER BY updated_at DESC,id DESC LIMIT ? OFFSET ?`, queryArgs...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := []Case{}
	for rows.Next() {
		c, err := scanCase(rows)
		if err != nil {
			return nil, 0, err
		}
		out = append(out, *c)
	}
	return out, total, rows.Err()
}

func (s *Store) Update(ctx context.Context, id string, patch Patch, actor string) (*Case, error) {
	current, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	id = current.ID
	changed := map[string]any{}
	next := *current
	if patch.Title != nil {
		title := strings.TrimSpace(*patch.Title)
		if title == "" {
			return nil, fmt.Errorf("title must be non-empty")
		}
		next.Title = title
		changed["title"] = title
	}
	if patch.Severity != nil {
		severity := strings.ToLower(strings.TrimSpace(*patch.Severity))
		if !ValidateSeverity(severity) {
			return nil, fmt.Errorf("severity must be critical|high|medium|low|info")
		}
		next.Severity = severity
		changed["severity"] = severity
	}
	if patch.Status != nil {
		status := strings.ToLower(strings.TrimSpace(*patch.Status))
		if !ValidateStatus(status) {
			return nil, fmt.Errorf("status must be open|investigating|resolved|false_positive")
		}
		next.Status = status
		changed["status"] = status
	}
	if patch.Summary != nil {
		next.Summary = *patch.Summary
		changed["summary"] = true
	}
	if patch.Tags != nil {
		next.Tags = cleanTags(*patch.Tags)
		changed["tags"] = next.Tags
	}
	if len(changed) == 0 {
		return current, nil
	}
	now := nowUTC()
	next.UpdatedAt = now
	if next.Status == "resolved" || next.Status == "false_positive" {
		if current.ClosedAt == nil || current.Status != next.Status {
			next.ClosedAt = &now
		} else {
			next.ClosedAt = current.ClosedAt
		}
	} else {
		next.ClosedAt = nil
	}
	tagsJSON, err := json.Marshal(next.Tags)
	if err != nil {
		return nil, err
	}
	var closed any
	if next.ClosedAt != nil {
		closed = timeString(*next.ClosedAt)
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	res, err := tx.ExecContext(ctx, `UPDATE cases SET title=?,severity=?,status=?,summary=?,tags_json=?,updated_at=?,closed_at=? WHERE id=?`, next.Title, next.Severity, next.Status, next.Summary, string(tagsJSON), timeString(now), closed, id)
	if err != nil {
		return nil, err
	}
	if n, _ := res.RowsAffected(); n == 0 {
		return nil, ErrNotFound
	}
	ev, err := s.insertEvent(ctx, tx, id, actor, "update", map[string]any{"changed": changed}, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.emit(ev)
	return &next, nil
}

func (s *Store) Delete(ctx context.Context, id string, actor string) error {
	id, err := s.resolveID(ctx, id)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var exists int
	if err := tx.QueryRowContext(ctx, `SELECT COUNT(*) FROM cases WHERE id=?`, id).Scan(&exists); err != nil {
		return err
	}
	if exists == 0 {
		return ErrNotFound
	}
	if _, err := tx.ExecContext(ctx, `UPDATE alerts SET case_id=NULL WHERE case_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `UPDATE sessions SET case_id=NULL WHERE case_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM case_links WHERE case_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM case_events WHERE case_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.ExecContext(ctx, `DELETE FROM cases WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Comment(ctx context.Context, id, markdown, actor string) (*Event, error) {
	if strings.TrimSpace(markdown) == "" {
		return nil, fmt.Errorf("markdown is required")
	}
	c, err := s.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	id = c.ID
	now := nowUTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	if _, err := tx.ExecContext(ctx, `UPDATE cases SET updated_at=? WHERE id=?`, timeString(now), id); err != nil {
		return nil, err
	}
	ev, err := s.insertEvent(ctx, tx, id, actor, "comment", map[string]any{"markdown": markdown}, now)
	if err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	s.emit(ev)
	return ev, nil
}

func (s *Store) validateLinkTarget(ctx context.Context, kind, refID string) error {
	kind = strings.TrimSpace(kind)
	refID = strings.TrimSpace(refID)
	if !ValidateLinkKind(kind) {
		return fmt.Errorf("link kind must be alert|session|workflow_run|ssh_audit")
	}
	if refID == "" {
		return fmt.Errorf("ref_id is required")
	}
	var table string
	switch kind {
	case "alert":
		table = "alerts"
	case "session":
		table = "sessions"
	case "workflow_run":
		table = "workflow_executions"
	case "ssh_audit":
		table = "ssh_audit"
	}
	var count int
	if err := s.db.QueryRowContext(ctx, `SELECT COUNT(*) FROM `+table+` WHERE id=?`, refID).Scan(&count); err != nil {
		return err
	}
	if count == 0 {
		return fmt.Errorf("%s %q not found", kind, refID)
	}
	return nil
}

func (s *Store) insertLink(ctx context.Context, tx *sql.Tx, caseID, kind, refID string, at time.Time) (*Link, error) {
	kind = strings.TrimSpace(kind)
	refID = strings.TrimSpace(refID)
	res, err := tx.ExecContext(ctx, `INSERT OR IGNORE INTO case_links(case_id,kind,ref_id,created_at) VALUES (?,?,?,?)`, caseID, kind, refID, timeString(at))
	if err != nil {
		return nil, err
	}
	n, _ := res.RowsAffected()
	if n == 0 {
		return nil, nil
	}
	switch kind {
	case "alert":
		_, _ = tx.ExecContext(ctx, `UPDATE alerts SET case_id=? WHERE id=? AND (case_id IS NULL OR case_id='')`, caseID, refID)
	case "session":
		_, _ = tx.ExecContext(ctx, `UPDATE sessions SET case_id=? WHERE id=? AND (case_id IS NULL OR case_id='')`, caseID, refID)
	}
	return &Link{CaseID: caseID, Kind: kind, RefID: refID, CreatedAt: at}, nil
}

func (s *Store) Link(ctx context.Context, caseID, kind, refID, actor string) (*Link, bool, error) {
	if err := s.validateLinkTarget(ctx, kind, refID); err != nil {
		return nil, false, err
	}
	c, err := s.Get(ctx, caseID)
	if err != nil {
		return nil, false, err
	}
	caseID = c.ID
	now := nowUTC()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return nil, false, err
	}
	defer tx.Rollback()
	link, err := s.insertLink(ctx, tx, caseID, kind, refID, now)
	if err != nil {
		return nil, false, err
	}
	if link == nil {
		if err := tx.Commit(); err != nil {
			return nil, false, err
		}
		existing := &Link{CaseID: caseID, Kind: strings.TrimSpace(kind), RefID: strings.TrimSpace(refID)}
		var created string
		if err := s.db.QueryRowContext(ctx, `SELECT created_at FROM case_links WHERE case_id=? AND kind=? AND ref_id=?`, caseID, existing.Kind, existing.RefID).Scan(&created); err == nil {
			existing.CreatedAt = parseTime(created)
		}
		existing.Summary = s.linkSummary(ctx, existing.Kind, existing.RefID)
		return existing, false, nil
	}
	if _, err := tx.ExecContext(ctx, `UPDATE cases SET updated_at=? WHERE id=?`, timeString(now), caseID); err != nil {
		return nil, false, err
	}
	ev, err := s.insertEvent(ctx, tx, caseID, actor, "link", map[string]any{"kind": link.Kind, "ref_id": link.RefID}, now)
	if err != nil {
		return nil, false, err
	}
	if err := tx.Commit(); err != nil {
		return nil, false, err
	}
	s.emit(ev)
	link.Summary = s.linkSummary(ctx, link.Kind, link.RefID)
	return link, true, nil
}

func (s *Store) Links(ctx context.Context, caseID string) ([]Link, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT kind,ref_id,created_at FROM case_links WHERE case_id=? ORDER BY created_at,kind,ref_id`, caseID)
	if err != nil {
		return nil, err
	}
	out := []Link{}
	for rows.Next() {
		var link Link
		var created string
		if err := rows.Scan(&link.Kind, &link.RefID, &created); err != nil {
			rows.Close()
			return nil, err
		}
		link.CaseID = caseID
		link.CreatedAt = parseTime(created)
		out = append(out, link)
	}
	if err := rows.Err(); err != nil {
		rows.Close()
		return nil, err
	}
	if err := rows.Close(); err != nil {
		return nil, err
	}
	for i := range out {
		out[i].Summary = s.linkSummary(ctx, out[i].Kind, out[i].RefID)
	}
	return out, nil
}

func scanEvent(row interface{ Scan(...any) error }) (*Event, error) {
	var ev Event
	var detail, created string
	if err := row.Scan(&ev.ID, &ev.CaseID, &ev.Actor, &ev.Action, &detail, &created); err != nil {
		return nil, err
	}
	ev.Detail = map[string]any{}
	_ = json.Unmarshal([]byte(detail), &ev.Detail)
	ev.CreatedAt = parseTime(created)
	return &ev, nil
}

func (s *Store) Events(ctx context.Context, caseID string) ([]Event, error) {
	rows, err := s.db.QueryContext(ctx, `SELECT id,case_id,actor,action,detail_json,created_at FROM case_events WHERE case_id=? ORDER BY created_at,id`, caseID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Event{}
	for rows.Next() {
		ev, err := scanEvent(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *ev)
	}
	return out, rows.Err()
}

func (s *Store) Timeline(ctx context.Context, caseID string) (*Timeline, error) {
	c, err := s.Get(ctx, caseID)
	if err != nil {
		return nil, err
	}
	events, err := s.Events(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	links, err := s.Links(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	items := make([]TimelineItem, 0, len(events)+len(links))
	for i := range events {
		items = append(items, TimelineItem{Type: "event", CreatedAt: events[i].CreatedAt, Event: &events[i]})
	}
	for i := range links {
		items = append(items, TimelineItem{Type: "link", CreatedAt: links[i].CreatedAt, Link: &links[i]})
	}
	sort.SliceStable(items, func(i, j int) bool {
		if items[i].CreatedAt.Equal(items[j].CreatedAt) {
			return items[i].Type < items[j].Type
		}
		return items[i].CreatedAt.Before(items[j].CreatedAt)
	})
	return &Timeline{Case: c, Items: items}, nil
}
