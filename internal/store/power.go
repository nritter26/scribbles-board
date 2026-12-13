package store

import (
	"context"
	"database/sql"
)

// PowerEvent is one recorded power operation, successful or refused.
type PowerEvent struct {
	ID        int64  `json:"id"`
	Node      string `json:"node"`
	Action    string `json:"action"`
	Outcome   string `json:"outcome"`
	Detail    string `json:"detail"`
	Actor     string `json:"actor"`
	CreatedAt string `json:"created_at"`
}

// RecordPowerEvent appends an operation to the audit log.
func (s *Store) RecordPowerEvent(ctx context.Context, e PowerEvent) error {
	_, err := s.W.ExecContext(ctx,
		`INSERT INTO power_events(node,action,outcome,detail,actor,created_at) VALUES(?,?,?,?,?,?)`,
		e.Node, e.Action, e.Outcome, e.Detail, e.Actor, Now())
	return err
}

// ListPowerEvents returns the most recent operations, newest first.
func (s *Store) ListPowerEvents(ctx context.Context, limit int) ([]PowerEvent, error) {
	if limit <= 0 || limit > 500 {
		limit = 50
	}
	rows, err := s.R.QueryContext(ctx,
		`SELECT id,node,action,outcome,COALESCE(detail,''),COALESCE(actor,''),created_at
		 FROM power_events ORDER BY id DESC LIMIT ?`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []PowerEvent
	for rows.Next() {
		var e PowerEvent
		var detail, actor sql.NullString
		if err := rows.Scan(&e.ID, &e.Node, &e.Action, &e.Outcome, &detail, &actor, &e.CreatedAt); err != nil {
			return nil, err
		}
		e.Detail = detail.String
		e.Actor = actor.String
		out = append(out, e)
	}
	return out, rows.Err()
}
