package store

import "context"

// SaveSource records where a chat first came from. Later starts keep the first.
func (s *Store) SaveSource(ctx context.Context, chatID int64, source string) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO netusage.chat_sources (chat_id, source) VALUES ($1,$2) ON CONFLICT (chat_id) DO NOTHING`, chatID, source)
	return err
}

// ClaimReminders returns chats that stopped half way through adding their first
// number (idle between 20 minutes and a day) and marks them as reminded.
func (s *Store) ClaimReminders(ctx context.Context) ([]int64, error) {
	rows, err := s.Pool.Query(ctx, `
INSERT INTO netusage.reminders (chat_id)
SELECT c.chat_id FROM netusage.chat_state c
WHERE c.state IN ('await_phone','await_otp')
  AND c.updated_at BETWEEN now() - interval '24 hours' AND now() - interval '20 minutes'
  AND NOT EXISTS (SELECT 1 FROM netusage.accounts a WHERE a.chat_id = c.chat_id)
ON CONFLICT (chat_id) DO NOTHING
RETURNING chat_id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}
