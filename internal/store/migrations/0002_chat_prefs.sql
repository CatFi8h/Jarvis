-- 0002_chat_prefs: state the JSON files kept that 0001 has no home for.
--
-- GR preferences are per chat, not per search, in the bot today: /gr_stop
-- mutes every search of the chat, /gr_heartbeat_off silences the periodic
-- summary, and a chat can be "subscribed" (gets the watcher-stopped notice)
-- with no searches at all. They live on users (identity = chat) rather than
-- being copied onto every watch. warned_not_found makes the one-time
-- "train not found" warning survive restarts, as it did in gr_searches.json.

-- +goose Up
ALTER TABLE users
    ADD COLUMN gr_subscribed    boolean NOT NULL DEFAULT false,
    ADD COLUMN gr_muted         boolean NOT NULL DEFAULT false,
    ADD COLUMN gr_heartbeat_off boolean NOT NULL DEFAULT false;

ALTER TABLE watches
    ADD COLUMN warned_not_found boolean NOT NULL DEFAULT false;

-- +goose Down
ALTER TABLE watches DROP COLUMN warned_not_found;
ALTER TABLE users
    DROP COLUMN gr_heartbeat_off,
    DROP COLUMN gr_muted,
    DROP COLUMN gr_subscribed;
