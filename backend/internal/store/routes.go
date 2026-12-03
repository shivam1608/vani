package store

import (
	"database/sql"
	"errors"
	"time"
)

func (s *Store) ListRoutes(direction string) ([]Route, error) {
	rows, err := s.db.Query(`SELECT id,direction,name,enabled,priority,from_mode,match_from,
		to_mode,match_to,action,stream_url,twiml_url,inline_twiml,reject_reason,sip_uri,created_at,updated_at
		FROM routes WHERE direction=? ORDER BY priority ASC, id ASC`, direction)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Route
	for rows.Next() {
		route, err := scanRoute(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *route)
	}
	return out, rows.Err()
}

func (s *Store) CountRoutes(direction string) (int, error) {
	var count int
	err := s.db.QueryRow(`SELECT COUNT(*) FROM routes WHERE direction=?`, direction).Scan(&count)
	return count, err
}

func (s *Store) CreateRoute(route *Route) error {
	var maxPriority int
	if err := s.db.QueryRow(`SELECT COALESCE(MAX(priority),0) FROM routes WHERE direction=?`,
		route.Direction).Scan(&maxPriority); err != nil {
		return err
	}
	route.Priority = maxPriority + 1
	route.CreatedAt = time.Now()
	route.UpdatedAt = route.CreatedAt
	res, err := s.db.Exec(`INSERT INTO routes(direction,name,enabled,priority,from_mode,match_from,
		to_mode,match_to,action,stream_url,twiml_url,inline_twiml,reject_reason,sip_uri,created_at,updated_at)
		VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
		route.Direction, route.Name, route.Enabled, route.Priority,
		route.FromMode, route.MatchFrom, route.ToMode, route.MatchTo,
		route.Action, route.StreamURL, route.TwiMLURL, route.InlineTwiML,
		route.RejectReason, route.SIPURI, route.CreatedAt.Unix(), route.UpdatedAt.Unix())
	if err != nil {
		return err
	}
	route.ID, _ = res.LastInsertId()
	return nil
}

func (s *Store) UpdateRoute(route *Route) error {
	route.UpdatedAt = time.Now()
	res, err := s.db.Exec(`UPDATE routes SET name=?,enabled=?,from_mode=?,match_from=?,to_mode=?,
		match_to=?,action=?,stream_url=?,twiml_url=?,inline_twiml=?,reject_reason=?,sip_uri=?,updated_at=?
		WHERE id=? AND direction=?`,
		route.Name, route.Enabled, route.FromMode, route.MatchFrom,
		route.ToMode, route.MatchTo, route.Action, route.StreamURL,
		route.TwiMLURL, route.InlineTwiML, route.RejectReason, route.SIPURI,
		route.UpdatedAt.Unix(), route.ID, route.Direction)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) DeleteRoute(direction string, id int64) error {
	res, err := s.db.Exec(`DELETE FROM routes WHERE id=? AND direction=?`, id, direction)
	if err != nil {
		return err
	}
	affected, _ := res.RowsAffected()
	if affected == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *Store) ReorderRoutes(direction string, ids []int64) error {
	tx, err := s.db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stamp := time.Now().Unix()
	for index, id := range ids {
		if _, err := tx.Exec(`UPDATE routes SET priority=?,updated_at=? WHERE id=? AND direction=?`,
			index+1, stamp, id, direction); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func scanRoute(row rowScanner) (*Route, error) {
	var route Route
	var enabled int
	var created, updated int64
	err := row.Scan(
		&route.ID, &route.Direction, &route.Name, &enabled, &route.Priority,
		&route.FromMode, &route.MatchFrom, &route.ToMode, &route.MatchTo,
		&route.Action, &route.StreamURL, &route.TwiMLURL, &route.InlineTwiML,
		&route.RejectReason, &route.SIPURI, &created, &updated,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	route.Enabled = enabled != 0
	route.CreatedAt = fromUnix(created)
	route.UpdatedAt = fromUnix(updated)
	return &route, nil
}
