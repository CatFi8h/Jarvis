-- 0005_auth: sessions cleanup index and the reserved quota setting.

-- +goose Up
CREATE INDEX sessions_expires_idx ON sessions (expires_at);

INSERT INTO app_settings (key, value) VALUES
    ('quota.free.min_check_interval', '"60s"') -- reserved: not enforced yet
ON CONFLICT (key) DO NOTHING;

-- +goose Down
DELETE FROM app_settings WHERE key = 'quota.free.min_check_interval';
DROP INDEX sessions_expires_idx;
