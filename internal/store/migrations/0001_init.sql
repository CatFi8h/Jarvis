-- 0001_init: the Phase 1 data model from docs/architecture.md.
-- Enums are text + CHECK (cheap to extend with a new migration, readable in
-- psql). All timestamps are timestamptz (UTC); GR business dates are `date`.

-- +goose Up

CREATE TABLE users (
    id             bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    telegram_id    bigint      NOT NULL UNIQUE,
    username       text,
    first_name     text,
    lang           text        NOT NULL DEFAULT 'en'   CHECK (lang IN ('en', 'ru', 'ka')),
    role           text        NOT NULL DEFAULT 'user' CHECK (role IN ('user', 'admin')),
    plan           text        NOT NULL DEFAULT 'free' CHECK (plan IN ('free')),
    banned_at      timestamptz,
    blocked_bot_at timestamptz,
    created_at     timestamptz NOT NULL DEFAULT now(),
    last_seen_at   timestamptz
);

CREATE TABLE sessions (
    token_hash bytea       PRIMARY KEY CHECK (octet_length(token_hash) = 32), -- SHA-256 of the cookie token
    user_id    bigint      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    expires_at timestamptz NOT NULL,
    user_agent text,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX sessions_user_id_idx ON sessions (user_id);

CREATE TABLE watches (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id       bigint      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    provider      text        NOT NULL,
    params        jsonb       NOT NULL,
    target_key    text        NOT NULL, -- dedup key, gr: "56014-57151-2027-01-15"
    status        text        NOT NULL DEFAULT 'active'
                              CHECK (status IN ('active', 'paused', 'expired', 'cancelled')),
    muted         boolean     NOT NULL DEFAULT false,
    heartbeat_off boolean     NOT NULL DEFAULT false,
    last_alert_at timestamptz,
    last_result   text,
    available     boolean     NOT NULL DEFAULT false,
    expires_on    date,                 -- Asia/Tbilisi business date
    created_at    timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX watches_status_provider_target_idx ON watches (status, provider, target_key);
CREATE INDEX watches_user_id_idx ON watches (user_id);

CREATE TABLE poll_runs (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    provider    text        NOT NULL,
    target_key  text        NOT NULL,
    started_at  timestamptz NOT NULL DEFAULT now(),
    duration_ms integer     NOT NULL DEFAULT 0 CHECK (duration_ms >= 0),
    http_status integer,
    ok          boolean     NOT NULL,
    error       text
);
CREATE INDEX poll_runs_provider_started_idx ON poll_runs (provider, started_at);

CREATE TABLE seat_snapshots (
    id          bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    provider    text        NOT NULL,
    target_key  text        NOT NULL,
    train_no    text        NOT NULL,
    dep_time    text        NOT NULL, -- HH:MM, Tbilisi local time
    seat_class  text        NOT NULL,
    free_seats  integer     NOT NULL CHECK (free_seats >= 0),
    price       numeric(10, 2),
    observed_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX seat_snapshots_target_observed_idx ON seat_snapshots (target_key, observed_at);

CREATE TABLE notifications (
    id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    user_id    bigint      NOT NULL REFERENCES users (id) ON DELETE CASCADE,
    watch_id   bigint      REFERENCES watches (id) ON DELETE SET NULL, -- NULL for system messages
    kind       text        NOT NULL CHECK (kind IN ('alert', 'heartbeat', 'system')),
    payload    jsonb       NOT NULL DEFAULT '{}'::jsonb,
    status     text        NOT NULL DEFAULT 'pending' CHECK (status IN ('pending', 'sent', 'failed')),
    attempts   integer     NOT NULL DEFAULT 0 CHECK (attempts >= 0),
    sent_at    timestamptz,
    created_at timestamptz NOT NULL DEFAULT now()
);
CREATE INDEX notifications_status_id_idx ON notifications (status, id);

CREATE TABLE app_settings (
    key        text        PRIMARY KEY,
    value      jsonb       NOT NULL,
    updated_at timestamptz NOT NULL DEFAULT now()
);

CREATE TABLE audit_log (
    id            bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
    actor_user_id bigint      REFERENCES users (id) ON DELETE SET NULL, -- NULL = system
    action        text        NOT NULL,
    entity        text        NOT NULL,
    data          jsonb       NOT NULL DEFAULT '{}'::jsonb,
    at            timestamptz NOT NULL DEFAULT now()
);

INSERT INTO app_settings (key, value) VALUES
    ('gr.check_interval',               '"60s"'),
    ('gr.max_rps',                      '0.5'),
    ('alert_repeat',                    '"10m"'),
    ('heartbeat_every',                 '"6h"'),
    ('quota.free.max_active_watches',   '5'),
    ('retention.poll_runs_days',        '30'),
    ('retention.seat_snapshots_days',   '180'),
    ('retention.notifications_days',    '90');

-- +goose Down

DROP TABLE audit_log;
DROP TABLE app_settings;
DROP TABLE notifications;
DROP TABLE seat_snapshots;
DROP TABLE poll_runs;
DROP TABLE watches;
DROP TABLE sessions;
DROP TABLE users;
