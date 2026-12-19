package store

import (
	"time"

	"github.com/Kori1c/ecs-controller/internal/app"
)

func (s *Store) ListSessions(currentID string) ([]app.SessionRecord, error) {
	now := time.Now().Unix()
	rows, err := s.DB.Query(`SELECT id,COALESCE(ip,''),COALESCE(user_agent,''),created_at,expires_at FROM sessions WHERE expires_at>=? ORDER BY created_at DESC`, now)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	items := make([]app.SessionRecord, 0)
	for rows.Next() {
		var rec app.SessionRecord
		if err := rows.Scan(&rec.ID, &rec.IP, &rec.UserAgent, &rec.CreatedAt, &rec.ExpiresAt); err != nil {
			return nil, err
		}
		if len(rec.ID) > 10 {
			rec.IDPrefix = rec.ID[:10] + "..."
		} else {
			rec.IDPrefix = rec.ID
		}
		rec.Current = rec.ID == currentID
		items = append(items, rec)
	}
	return items, rows.Err()
}

func (s *Store) DeleteOtherSessions(currentID string) error {
	_, err := s.DB.Exec(`DELETE FROM sessions WHERE id<>?`, currentID)
	return err
}
