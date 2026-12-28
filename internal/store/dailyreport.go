package store

import "context"

// ClaimDailyReports returns the accounts that are due their report for day
// (YYYY-MM-DD) and marks them as sent. Lines without a fresh reading or added
// in the last three hours are left out: there is nothing to report yet.
func (s *Store) ClaimDailyReports(ctx context.Context, day string) ([]Account, error) {
	return s.queryAccounts(ctx, `
UPDATE netusage.accounts SET last_report_on = $1::date
WHERE status = 'active' AND daily_report
  AND (last_report_on IS NULL OR last_report_on < $1::date)
  AND last_ok_at > now() - interval '2 hours'
  AND created_at < now() - interval '3 hours'
RETURNING `+accountCols, day)
}

// ToggleDailyReport flips the nightly report of an account owned by chatID.
func (s *Store) ToggleDailyReport(ctx context.Context, id, chatID int64) error {
	_, err := s.Pool.Exec(ctx, `UPDATE netusage.accounts SET daily_report = NOT daily_report WHERE id=$1 AND chat_id=$2`, id, chatID)
	return err
}

// DisableDailyReport turns the nightly report off.
func (s *Store) DisableDailyReport(ctx context.Context, id, chatID int64) error {
	_, err := s.Pool.Exec(ctx, `UPDATE netusage.accounts SET daily_report = false WHERE id=$1 AND chat_id=$2`, id, chatID)
	return err
}
