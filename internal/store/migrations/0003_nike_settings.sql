-- 0003_nike_settings: poll tunables for the nike provider (gr's are in 0001).
-- POLL_INTERVAL from env is gone; intervals live in app_settings now.

-- +goose Up
INSERT INTO app_settings (key, value) VALUES
    ('nike.check_interval', '"10m"'),
    ('nike.max_rps',        '0.2')
ON CONFLICT (key) DO NOTHING;

-- +goose Down
DELETE FROM app_settings WHERE key IN ('nike.check_interval', 'nike.max_rps');
