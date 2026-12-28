// Package store is the PostgreSQL access layer. The service is the only
// writer of the netusage schema.
package store

import (
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

//go:embed schema.sql
var schemaSQL string

// Store wraps a pgx pool.
type Store struct{ Pool *pgxpool.Pool }

// Open connects and applies the idempotent schema.
func Open(ctx context.Context, url string) (*Store, error) {
	cfg, err := pgxpool.ParseConfig(url)
	if err != nil {
		return nil, err
	}
	cfg.MaxConns = 8
	pool, err := pgxpool.NewWithConfig(ctx, cfg)
	if err != nil {
		return nil, err
	}
	if err := pool.Ping(ctx); err != nil {
		return nil, err
	}
	if _, err := pool.Exec(ctx, schemaSQL); err != nil {
		return nil, fmt.Errorf("apply schema: %w", err)
	}
	return &Store{Pool: pool}, nil
}

// Account is a monitored subscriber line.
type Account struct {
	ID               int64
	ChatID           int64
	Operator         string
	MSISDN           string
	SessionEnc       []byte
	Status           string
	ViewToken        string
	CreatedAt        time.Time
	LastPollAt       *time.Time
	LastOKAt         *time.Time
	LastError        *string
	ReauthNotifiedAt *time.Time
	FailNotifiedAt   *time.Time
	DailyReport      bool
}

const accountCols = `id, chat_id, operator, msisdn, session_enc, status, view_token, created_at, last_poll_at, last_ok_at, last_error, reauth_notified_at, fail_notified_at, daily_report`

func scanAccount(r pgx.Row) (Account, error) {
	var a Account
	err := r.Scan(&a.ID, &a.ChatID, &a.Operator, &a.MSISDN, &a.SessionEnc, &a.Status, &a.ViewToken,
		&a.CreatedAt, &a.LastPollAt, &a.LastOKAt, &a.LastError, &a.ReauthNotifiedAt, &a.FailNotifiedAt, &a.DailyReport)
	return a, err
}

// UpsertAccount creates the account or replaces its session (re-login).
func (s *Store) UpsertAccount(ctx context.Context, chatID int64, operator, msisdn string, sessionEnc []byte, viewToken string) (Account, bool, error) {
	row := s.Pool.QueryRow(ctx, `
INSERT INTO netusage.accounts (chat_id, operator, msisdn, session_enc, view_token)
VALUES ($1,$2,$3,$4,$5)
ON CONFLICT (chat_id, operator, msisdn) DO UPDATE
  SET session_enc = EXCLUDED.session_enc, status = 'active', last_error = NULL, reauth_notified_at = NULL
RETURNING `+accountCols+`, (xmax = 0)`, chatID, operator, msisdn, sessionEnc, viewToken)
	var a Account
	var inserted bool
	err := row.Scan(&a.ID, &a.ChatID, &a.Operator, &a.MSISDN, &a.SessionEnc, &a.Status, &a.ViewToken,
		&a.CreatedAt, &a.LastPollAt, &a.LastOKAt, &a.LastError, &a.ReauthNotifiedAt, &a.FailNotifiedAt, &a.DailyReport, &inserted)
	return a, inserted, err
}

// AccountsForChat lists a chat's accounts.
func (s *Store) AccountsForChat(ctx context.Context, chatID int64) ([]Account, error) {
	return s.queryAccounts(ctx, `SELECT `+accountCols+` FROM netusage.accounts WHERE chat_id=$1 ORDER BY id`, chatID)
}

// ActiveAccounts lists every account that should be polled.
func (s *Store) ActiveAccounts(ctx context.Context) ([]Account, error) {
	return s.queryAccounts(ctx, `SELECT `+accountCols+` FROM netusage.accounts WHERE status='active' ORDER BY id`)
}

func (s *Store) queryAccounts(ctx context.Context, q string, args ...any) ([]Account, error) {
	rows, err := s.Pool.Query(ctx, q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Account
	for rows.Next() {
		a, err := scanAccount(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// AccountByID returns one account owned by chatID (chatID 0 skips the owner check).
func (s *Store) AccountByID(ctx context.Context, id, chatID int64) (Account, error) {
	q := `SELECT ` + accountCols + ` FROM netusage.accounts WHERE id=$1`
	args := []any{id}
	if chatID != 0 {
		q += ` AND chat_id=$2`
		args = append(args, chatID)
	}
	return scanAccount(s.Pool.QueryRow(ctx, q, args...))
}

// AccountByToken resolves a public view token.
func (s *Store) AccountByToken(ctx context.Context, token string) (Account, error) {
	return scanAccount(s.Pool.QueryRow(ctx, `SELECT `+accountCols+` FROM netusage.accounts WHERE view_token=$1`, token))
}

// DeleteAccount removes an account and (by cascade) its samples and alerts.
func (s *Store) DeleteAccount(ctx context.Context, id, chatID int64) (bool, error) {
	t, err := s.Pool.Exec(ctx, `DELETE FROM netusage.accounts WHERE id=$1 AND chat_id=$2`, id, chatID)
	return t.RowsAffected() > 0, err
}

// SaveSession stores a refreshed session.
func (s *Store) SaveSession(ctx context.Context, id int64, enc []byte) error {
	_, err := s.Pool.Exec(ctx, `UPDATE netusage.accounts SET session_enc=$2 WHERE id=$1`, id, enc)
	return err
}

// MarkPoll records the outcome of a poll.
func (s *Store) MarkPoll(ctx context.Context, id int64, ok bool, errMsg string) error {
	if ok {
		_, err := s.Pool.Exec(ctx, `UPDATE netusage.accounts SET last_poll_at=now(), last_ok_at=now(), last_error=NULL WHERE id=$1`, id)
		return err
	}
	_, err := s.Pool.Exec(ctx, `UPDATE netusage.accounts SET last_poll_at=now(), last_error=$2 WHERE id=$1`, id, errMsg)
	return err
}

// MarkReauth flags the account as needing a new login. It returns true the
// first time (so the user is told once).
func (s *Store) MarkReauth(ctx context.Context, id int64) (bool, error) {
	t, err := s.Pool.Exec(ctx, `UPDATE netusage.accounts SET status='reauth', reauth_notified_at=now() WHERE id=$1 AND status<>'reauth'`, id)
	return t.RowsAffected() > 0, err
}

// Sample is one stored observation.
type Sample struct {
	TS          time.Time
	RemainingMB float64
	TotalMB     *float64
	ExpiresAt   *time.Time
	Packages    []PackageRow
}

// LatestSample returns the newest sample.
func (s *Store) LatestSample(ctx context.Context, accountID int64) (*Sample, error) {
	var x Sample
	var pk []byte
	err := s.Pool.QueryRow(ctx, `SELECT ts, remaining_mb, total_mb, expires_at, packages FROM netusage.samples WHERE account_id=$1 ORDER BY ts DESC LIMIT 1`, accountID).
		Scan(&x.TS, &x.RemainingMB, &x.TotalMB, &x.ExpiresAt, &pk)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, nil
	}
	if len(pk) > 0 {
		_ = json.Unmarshal(pk, &x.Packages)
	}
	return &x, err
}

// AddSample stores a reading. To keep the table small a sample is written
// only when the amount (or total) changed, or when the last row is older than
// heartbeat. It reports the previous sample and whether a row was written.
func (s *Store) AddSample(ctx context.Context, accountID int64, remaining float64, total *float64, expires *time.Time, pk []PackageRow, raw json.RawMessage, heartbeat time.Duration) (prev *Sample, wrote bool, err error) {
	prev, err = s.LatestSample(ctx, accountID)
	if err != nil {
		return nil, false, err
	}
	if prev != nil && prev.RemainingMB == remaining && eqPtr(prev.TotalMB, total) && time.Since(prev.TS) < heartbeat && !packagesChanged(prev, pk) {
		return prev, false, nil
	}
	// A change of the package total or an expired package means the drop (or
	// rise) in remaining volume is a package event, not consumption.
	reset := prev != nil && (!eqPtr(prev.TotalMB, total) || (prev.ExpiresAt != nil && prev.ExpiresAt.Before(time.Now())))
	var pkJSON []byte
	if pk != nil {
		pkJSON, _ = json.Marshal(pk)
	}
	_, err = s.Pool.Exec(ctx, `INSERT INTO netusage.samples (account_id, remaining_mb, total_mb, expires_at, raw, reset, packages) VALUES ($1,$2,$3,$4,$5,$6,$7)`,
		accountID, remaining, total, expires, []byte(raw), reset, pkJSON)
	return prev, err == nil, err
}

func eqPtr(a, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

// Point is one value on a time axis.
type Point struct {
	T time.Time
	V float64
}

// RemainingSeries returns remaining volume samples in [from, now].
func (s *Store) RemainingSeries(ctx context.Context, accountID int64, from time.Time) ([]Point, error) {
	rows, err := s.Pool.Query(ctx, `SELECT ts, remaining_mb FROM netusage.samples WHERE account_id=$1 AND ts>=$2 ORDER BY ts`, accountID, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Point
	for rows.Next() {
		var p Point
		if err := rows.Scan(&p.T, &p.V); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UsageBuckets returns consumed MB per bucket ("hour" or "day", Asia/Tehran
// day boundaries) between from and to. Consumption is the sum of decreases
// between consecutive samples; increases (a package purchase or renewal) are
// ignored.
func (s *Store) UsageBuckets(ctx context.Context, accountID int64, bucket string, from, to time.Time) ([]Point, error) {
	if bucket != "hour" && bucket != "day" {
		return nil, errors.New("bad bucket")
	}
	q := fmt.Sprintf(`
WITH s AS (
  SELECT ts, remaining_mb, reset, lag(remaining_mb) OVER (ORDER BY ts) AS prev
  FROM netusage.samples WHERE account_id=$1 AND ts >= $2::timestamptz - interval '1 day' AND ts < $3
)
SELECT date_trunc('%s', ts AT TIME ZONE 'Asia/Tehran') AT TIME ZONE 'Asia/Tehran' AS b,
       sum(greatest(prev - remaining_mb, 0))
FROM s WHERE prev IS NOT NULL AND NOT reset AND ts >= $2 GROUP BY 1 ORDER BY 1`, bucket)
	rows, err := s.Pool.Query(ctx, q, accountID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Point
	for rows.Next() {
		var p Point
		if err := rows.Scan(&p.T, &p.V); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

// UsageBetween is the total consumption in [from, to).
func (s *Store) UsageBetween(ctx context.Context, accountID int64, from, to time.Time) (float64, error) {
	var v *float64
	err := s.Pool.QueryRow(ctx, `
WITH s AS (
  SELECT ts, remaining_mb, reset, lag(remaining_mb) OVER (ORDER BY ts) AS prev
  FROM netusage.samples WHERE account_id=$1 AND ts >= $2::timestamptz - interval '1 day' AND ts < $3
)
SELECT sum(greatest(prev - remaining_mb, 0)) FROM s WHERE prev IS NOT NULL AND NOT reset AND ts >= $2`, accountID, from, to).Scan(&v)
	if err != nil || v == nil {
		return 0, err
	}
	return *v, nil
}

// Alert is a configured usage alert.
type Alert struct {
	ID          int64
	AccountID   int64
	Kind        string
	Threshold   float64
	Enabled     bool
	Armed       bool
	LastFiredAt *time.Time
}

// AddAlert inserts an alert; the smart alert is unique per account.
func (s *Store) AddAlert(ctx context.Context, accountID int64, kind string, threshold float64) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO netusage.alerts (account_id, kind, threshold) VALUES ($1,$2,$3) ON CONFLICT DO NOTHING`, accountID, kind, threshold)
	return err
}

// Alerts lists an account's alerts.
func (s *Store) Alerts(ctx context.Context, accountID int64) ([]Alert, error) {
	rows, err := s.Pool.Query(ctx, `SELECT id, account_id, kind, threshold, enabled, armed, last_fired_at FROM netusage.alerts WHERE account_id=$1 ORDER BY id`, accountID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Alert
	for rows.Next() {
		var a Alert
		if err := rows.Scan(&a.ID, &a.AccountID, &a.Kind, &a.Threshold, &a.Enabled, &a.Armed, &a.LastFiredAt); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}

// DeleteAlert removes an alert owned by chatID.
func (s *Store) DeleteAlert(ctx context.Context, id, chatID int64) (bool, error) {
	t, err := s.Pool.Exec(ctx, `DELETE FROM netusage.alerts a USING netusage.accounts c WHERE a.id=$1 AND a.account_id=c.id AND c.chat_id=$2`, id, chatID)
	return t.RowsAffected() > 0, err
}

// ToggleAlert flips enabled.
func (s *Store) ToggleAlert(ctx context.Context, id, chatID int64) error {
	_, err := s.Pool.Exec(ctx, `UPDATE netusage.alerts a SET enabled = NOT enabled, armed = true FROM netusage.accounts c WHERE a.id=$1 AND a.account_id=c.id AND c.chat_id=$2`, id, chatID)
	return err
}

// SetAlertState records a firing or re-arming.
func (s *Store) SetAlertState(ctx context.Context, id int64, armed bool, fired bool) error {
	if fired {
		_, err := s.Pool.Exec(ctx, `UPDATE netusage.alerts SET armed=$2, last_fired_at=now() WHERE id=$1`, id, armed)
		return err
	}
	_, err := s.Pool.Exec(ctx, `UPDATE netusage.alerts SET armed=$2 WHERE id=$1`, id, armed)
	return err
}

// DailyMedian is the median of the daily consumption over the previous
// `days` Tehran days (today excluded), and how many days had data.
func (s *Store) DailyMedian(ctx context.Context, accountID int64, days int) (float64, int, error) {
	pts, err := s.UsageBuckets(ctx, accountID, "day", time.Now().AddDate(0, 0, -days), TehranMidnight(time.Now()))
	if err != nil || len(pts) == 0 {
		return 0, 0, err
	}
	vs := make([]float64, 0, len(pts))
	for _, p := range pts {
		vs = append(vs, p.V)
	}
	return Median(vs), len(vs), nil
}

// ChatState reads and writes the conversation state of a chat.
type ChatState struct {
	State string
	Data  map[string]any
}

// GetState returns the state or an empty one.
func (s *Store) GetState(ctx context.Context, chatID int64) (ChatState, error) {
	var st ChatState
	var raw []byte
	err := s.Pool.QueryRow(ctx, `SELECT state, data FROM netusage.chat_state WHERE chat_id=$1 AND updated_at > now() - interval '30 minutes'`, chatID).Scan(&st.State, &raw)
	if errors.Is(err, pgx.ErrNoRows) {
		return ChatState{Data: map[string]any{}}, nil
	}
	if err != nil {
		return st, err
	}
	st.Data = map[string]any{}
	_ = json.Unmarshal(raw, &st.Data)
	return st, nil
}

// SetState stores the state ("" clears it).
func (s *Store) SetState(ctx context.Context, chatID int64, state string, data map[string]any) error {
	if state == "" {
		_, err := s.Pool.Exec(ctx, `DELETE FROM netusage.chat_state WHERE chat_id=$1`, chatID)
		return err
	}
	b, _ := json.Marshal(data)
	_, err := s.Pool.Exec(ctx, `INSERT INTO netusage.chat_state (chat_id, state, data, updated_at) VALUES ($1,$2,$3,now())
ON CONFLICT (chat_id) DO UPDATE SET state=EXCLUDED.state, data=EXCLUDED.data, updated_at=now()`, chatID, state, b)
	return err
}

// AllowOTP enforces the OTP request limits (per chat and per number) and
// records the request when allowed.
func (s *Store) AllowOTP(ctx context.Context, chatID int64, msisdn string) (bool, string, error) {
	var perChat, perNumber int
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM netusage.otp_requests WHERE chat_id=$1 AND created_at > now() - interval '1 hour'`, chatID).Scan(&perChat); err != nil {
		return false, "", err
	}
	if perChat >= 5 {
		return false, "تعداد درخواست کد در یک ساعت گذشته زیاد بوده؛ کمی بعد دوباره تلاش کنید.", nil
	}
	if err := s.Pool.QueryRow(ctx, `SELECT count(*) FROM netusage.otp_requests WHERE msisdn=$1 AND created_at > now() - interval '2 minutes'`, msisdn).Scan(&perNumber); err != nil {
		return false, "", err
	}
	if perNumber >= 1 {
		return false, "برای این شماره همین الان کد فرستاده شده؛ چند لحظه صبر کنید.", nil
	}
	_, err := s.Pool.Exec(ctx, `INSERT INTO netusage.otp_requests (chat_id, msisdn) VALUES ($1,$2)`, chatID, msisdn)
	return true, "", err
}

// GetOffset / SetOffset persist the Telegram update cursor.
func (s *Store) GetOffset(ctx context.Context) (int64, error) {
	var v int64
	err := s.Pool.QueryRow(ctx, `SELECT update_id FROM netusage.bot_offset WHERE id=1`).Scan(&v)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, nil
	}
	return v, err
}

func (s *Store) SetOffset(ctx context.Context, v int64) error {
	_, err := s.Pool.Exec(ctx, `INSERT INTO netusage.bot_offset (id, update_id) VALUES (1,$1) ON CONFLICT (id) DO UPDATE SET update_id=EXCLUDED.update_id`, v)
	return err
}

// Purge deletes old samples and OTP bookkeeping.
func (s *Store) Purge(ctx context.Context, retentionDays int) error {
	if _, err := s.Pool.Exec(ctx, `DELETE FROM netusage.samples WHERE ts < now() - make_interval(days => $1)`, retentionDays); err != nil {
		return err
	}
	_, err := s.Pool.Exec(ctx, `DELETE FROM netusage.otp_requests WHERE created_at < now() - interval '2 days'`)
	return err
}

// CountAccounts is used for metrics.
func (s *Store) CountAccounts(ctx context.Context) (map[string]int, error) {
	rows, err := s.Pool.Query(ctx, `SELECT operator||'/'||status, count(*) FROM netusage.accounts GROUP BY 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string]int{}
	for rows.Next() {
		var k string
		var n int
		if err := rows.Scan(&k, &n); err != nil {
			return nil, err
		}
		out[k] = n
	}
	return out, rows.Err()
}

// SetFailNotified records (or clears, with false) that the user was told about a long outage.
func (s *Store) SetFailNotified(ctx context.Context, id int64, v bool) error {
	q := `UPDATE netusage.accounts SET fail_notified_at = NULL WHERE id=$1`
	if v {
		q = `UPDATE netusage.accounts SET fail_notified_at = now() WHERE id=$1`
	}
	_, err := s.Pool.Exec(ctx, q, id)
	return err
}

// FirstSampleAt is when the account was first measured.
func (s *Store) FirstSampleAt(ctx context.Context, accountID int64) (*time.Time, error) {
	var t *time.Time
	err := s.Pool.QueryRow(ctx, `SELECT min(ts) FROM netusage.samples WHERE account_id=$1`, accountID).Scan(&t)
	return t, err
}

// Baseline describes the person's own usage pattern. It is only Ready after
// MinBaselineDays of history, so the "smart" alerts stay silent while the bot
// is still learning.
type Baseline struct {
	Ready      bool
	DaysHave   float64
	DailyLimit float64 // MB/day above which a day is abnormal
	HourLimit  float64 // MB/hour above which an hour is abnormal
	DailyMed   float64
}

// MinBaselineDays is the history needed before smart alerts switch on.
const MinBaselineDays = 5

// Baseline computes the personal thresholds from the last 14 days.
func (s *Store) Baseline(ctx context.Context, accountID int64) (Baseline, error) {
	var b Baseline
	first, err := s.FirstSampleAt(ctx, accountID)
	if err != nil || first == nil {
		return b, err
	}
	b.DaysHave = time.Since(*first).Hours() / 24
	if b.DaysHave < MinBaselineDays {
		return b, nil
	}
	now := time.Now()
	from := TehranMidnight(now).AddDate(0, 0, -14)
	if from.Before(*first) {
		from = TehranMidnight(*first).AddDate(0, 0, 1) // skip the partial first day
	}
	days, err := s.UsageBuckets(ctx, accountID, "day", from, TehranMidnight(now))
	if err != nil {
		return b, err
	}
	nDays := int(TehranMidnight(now).Sub(from).Hours()/24 + 0.5)
	if nDays < 3 {
		return b, nil
	}
	vals := make([]float64, nDays) // days without any decrease count as zero usage
	byDay := map[string]float64{}
	for _, p := range days {
		byDay[p.T.Format("2006-01-02")] = p.V
	}
	for i := 0; i < nDays; i++ {
		vals[i] = byDay[from.AddDate(0, 0, i).In(Tehran()).Format("2006-01-02")]
	}
	b.DailyMed = Median(vals)
	b.DailyLimit = max2(2*b.DailyMed, 1.3*Percentile(vals, 0.9), 300)

	hours, err := s.UsageBuckets(ctx, accountID, "hour", from, now)
	if err != nil {
		return b, err
	}
	var hv []float64
	for _, p := range hours {
		if p.V > 0 {
			hv = append(hv, p.V)
		}
	}
	b.HourLimit = max2(1.5*Percentile(hv, 0.95), 150, 0)
	b.Ready = true
	return b, nil
}

func max2(a, b, c float64) float64 {
	m := a
	if b > m {
		m = b
	}
	if c > m {
		m = c
	}
	return m
}

// Gauges are point-in-time figures for /metrics.
type Gauges struct {
	Users       int
	Samples     int64
	OldestOKAge map[string]float64 // operator -> seconds since the stalest active account last read OK
	Consumed24h map[string]float64 // operator -> MB used over the last 24 hours
}

// Gauges collects the figures; it never returns identifiers of accounts.
func (s *Store) Gauges(ctx context.Context) (Gauges, error) {
	g := Gauges{OldestOKAge: map[string]float64{}, Consumed24h: map[string]float64{}}
	if err := s.Pool.QueryRow(ctx, `SELECT count(DISTINCT chat_id) FROM netusage.accounts`).Scan(&g.Users); err != nil {
		return g, err
	}
	if err := s.Pool.QueryRow(ctx, `SELECT coalesce(reltuples,0)::bigint FROM pg_class WHERE oid='netusage.samples'::regclass`).Scan(&g.Samples); err != nil {
		return g, err
	}
	rows, err := s.Pool.Query(ctx, `SELECT operator, max(extract(epoch FROM now()-coalesce(last_ok_at, created_at)))
		FROM netusage.accounts WHERE status='active' GROUP BY 1`)
	if err != nil {
		return g, err
	}
	for rows.Next() {
		var op string
		var v float64
		if err := rows.Scan(&op, &v); err != nil {
			rows.Close()
			return g, err
		}
		g.OldestOKAge[op] = v
	}
	rows.Close()
	rows, err = s.Pool.Query(ctx, `SELECT a.operator, coalesce(sum(d),0) FROM netusage.accounts a
		LEFT JOIN LATERAL (
		  SELECT greatest(lag(remaining_mb) OVER (ORDER BY ts) - remaining_mb, 0) AS d, reset
		  FROM netusage.samples WHERE account_id=a.id AND ts > now()-interval '25 hours'
		) x ON NOT x.reset GROUP BY 1`)
	if err != nil {
		return g, err
	}
	defer rows.Close()
	for rows.Next() {
		var op string
		var v float64
		if err := rows.Scan(&op, &v); err != nil {
			return g, err
		}
		g.Consumed24h[op] = v
	}
	return g, rows.Err()
}

// PackageRow is one package inside a sample.
type PackageRow struct {
	Key       string     `json:"key"`
	Name      string     `json:"name"`
	Remaining float64    `json:"remaining"`
	Total     *float64   `json:"total,omitempty"`
	Expires   *time.Time `json:"expires,omitempty"`
}

func packagesChanged(prev *Sample, pk []PackageRow) bool {
	if pk == nil {
		return false
	}
	if len(prev.Packages) != len(pk) {
		return true
	}
	for i := range pk {
		if prev.Packages[i].Key != pk[i].Key || prev.Packages[i].Remaining != pk[i].Remaining || !eqPtr(prev.Packages[i].Total, pk[i].Total) {
			return true
		}
	}
	return false
}

// PackageSeries returns, per package key, the remaining volume over time.
func (s *Store) PackageSeries(ctx context.Context, accountID int64, from time.Time) (map[string][]Point, error) {
	rows, err := s.Pool.Query(ctx, `SELECT s.ts, p->>'key', (p->>'remaining')::float8
		FROM netusage.samples s, jsonb_array_elements(s.packages) p
		WHERE s.account_id=$1 AND s.ts>=$2 AND jsonb_typeof(s.packages)='array' ORDER BY s.ts`, accountID, from)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Point{}
	for rows.Next() {
		var t time.Time
		var k string
		var v float64
		if err := rows.Scan(&t, &k, &v); err != nil {
			return nil, err
		}
		out[k] = append(out[k], Point{T: t, V: v})
	}
	return out, rows.Err()
}

// PackageUsageBuckets is UsageBuckets split per package key. A change of a
// package's total (renewal or replacement) is not counted as consumption.
func (s *Store) PackageUsageBuckets(ctx context.Context, accountID int64, bucket string, from, to time.Time) (map[string][]Point, error) {
	if bucket != "hour" && bucket != "day" {
		return nil, errors.New("bad bucket")
	}
	q := fmt.Sprintf(`
WITH e AS (
  SELECT s.ts, p->>'key' AS k, (p->>'remaining')::float8 AS rem, (p->>'total')::float8 AS tot
  FROM netusage.samples s, jsonb_array_elements(s.packages) p
  WHERE s.account_id=$1 AND s.ts >= $2::timestamptz - interval '1 day' AND s.ts < $3 AND jsonb_typeof(s.packages)='array'
), w AS (
  SELECT ts, k, rem, tot, lag(rem) OVER (PARTITION BY k ORDER BY ts) AS prev, lag(tot) OVER (PARTITION BY k ORDER BY ts) AS ptot FROM e
)
SELECT k, date_trunc('%s', ts AT TIME ZONE 'Asia/Tehran') AT TIME ZONE 'Asia/Tehran' AS b, sum(greatest(prev - rem, 0))
FROM w WHERE prev IS NOT NULL AND tot IS NOT DISTINCT FROM ptot AND ts >= $2 GROUP BY 1,2 ORDER BY 2`, bucket)
	rows, err := s.Pool.Query(ctx, q, accountID, from, to)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[string][]Point{}
	for rows.Next() {
		var k string
		var p Point
		if err := rows.Scan(&k, &p.T, &p.V); err != nil {
			return nil, err
		}
		out[k] = append(out[k], p)
	}
	return out, rows.Err()
}
