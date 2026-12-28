-- Idempotent; applied at every start. The service is the only writer of the
-- netusage schema. CREATE SCHEMA IF NOT EXISTS would require CREATE on the
-- database even when the schema already exists, hence the DO block.
DO $$
BEGIN
    IF NOT EXISTS (SELECT 1 FROM pg_namespace WHERE nspname = 'netusage') THEN
        CREATE SCHEMA netusage;
    END IF;
END
$$;

CREATE TABLE IF NOT EXISTS netusage.accounts (
    id            bigserial PRIMARY KEY,
    chat_id       bigint      NOT NULL,
    operator      text        NOT NULL,
    msisdn        text        NOT NULL,
    session_enc   bytea       NOT NULL,
    status        text        NOT NULL DEFAULT 'active',  -- active | reauth
    view_token    text        NOT NULL UNIQUE,
    created_at    timestamptz NOT NULL DEFAULT now(),
    last_poll_at  timestamptz,
    last_ok_at    timestamptz,
    last_error    text,
    reauth_notified_at timestamptz,
    UNIQUE (chat_id, operator, msisdn)
);

CREATE TABLE IF NOT EXISTS netusage.samples (
    id           bigserial PRIMARY KEY,
    account_id   bigint           NOT NULL REFERENCES netusage.accounts(id) ON DELETE CASCADE,
    ts           timestamptz      NOT NULL DEFAULT now(),
    remaining_mb double precision NOT NULL,
    total_mb     double precision,
    expires_at   timestamptz,
    raw          jsonb
);
CREATE INDEX IF NOT EXISTS samples_account_ts ON netusage.samples (account_id, ts);

CREATE TABLE IF NOT EXISTS netusage.alerts (
    id            bigserial PRIMARY KEY,
    account_id    bigint           NOT NULL REFERENCES netusage.accounts(id) ON DELETE CASCADE,
    kind          text             NOT NULL, -- daily | hourly | low | expiry | smart_day | smart_hour
    threshold     double precision NOT NULL DEFAULT 0, -- MB, or days for expiry
    enabled       boolean          NOT NULL DEFAULT true,
    armed         boolean          NOT NULL DEFAULT true,
    last_fired_at timestamptz,
    created_at    timestamptz      NOT NULL DEFAULT now()
);
CREATE UNIQUE INDEX IF NOT EXISTS alerts_unique_smart ON netusage.alerts (account_id, kind) WHERE kind IN ('smart_day','smart_hour');

CREATE TABLE IF NOT EXISTS netusage.chat_state (
    chat_id    bigint      PRIMARY KEY,
    state      text        NOT NULL,
    data       jsonb       NOT NULL DEFAULT '{}'::jsonb,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE IF NOT EXISTS netusage.otp_requests (
    id         bigserial PRIMARY KEY,
    chat_id    bigint      NOT NULL,
    msisdn     text        NOT NULL,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX IF NOT EXISTS otp_requests_chat ON netusage.otp_requests (chat_id, created_at);
CREATE INDEX IF NOT EXISTS otp_requests_msisdn ON netusage.otp_requests (msisdn, created_at);

CREATE TABLE IF NOT EXISTS netusage.bot_offset (
    id      smallint PRIMARY KEY DEFAULT 1 CHECK (id = 1),
    update_id bigint NOT NULL
);

ALTER TABLE netusage.samples ADD COLUMN IF NOT EXISTS reset boolean NOT NULL DEFAULT false;
ALTER TABLE netusage.accounts ADD COLUMN IF NOT EXISTS fail_notified_at timestamptz;

-- Per-package breakdown of each sample: [{key,name,remaining,total,expires}].
ALTER TABLE netusage.samples ADD COLUMN IF NOT EXISTS packages jsonb;

-- First /start of each chat and the deep-link payload it came with ('' = none),
-- so sign-ups can be traced back to where they came from.
CREATE TABLE IF NOT EXISTS netusage.chat_sources (
    chat_id    bigint      PRIMARY KEY,
    source     text        NOT NULL DEFAULT '',
    created_at timestamptz NOT NULL DEFAULT now()
);

-- Chats already nudged to finish adding a number; each is nudged at most once.
CREATE TABLE IF NOT EXISTS netusage.reminders (
    chat_id bigint      PRIMARY KEY,
    sent_at timestamptz NOT NULL DEFAULT now()
);

-- Nightly usage report: on by default, sent at most once per Tehran day.
ALTER TABLE netusage.accounts ADD COLUMN IF NOT EXISTS daily_report boolean NOT NULL DEFAULT true;
ALTER TABLE netusage.accounts ADD COLUMN IF NOT EXISTS last_report_on date;
