-- 1 while a package owes a message, sent once nothing moves in it any more. Packages created before
-- the notifications owe none.
ALTER TABLE packages ADD COLUMN notify INTEGER NOT NULL DEFAULT 0;
CREATE INDEX packages_notify ON packages (id) WHERE notify = 1;

-- Messages waiting to be sent, removed once received. No foreign key: a message outlives its package.
CREATE TABLE notifications (
    id         INTEGER PRIMARY KEY,
    target     TEXT    NOT NULL,           -- ntfy, webhook
    body       TEXT    NOT NULL,           -- JSON
    attempts   INTEGER NOT NULL DEFAULT 0,
    next_at    INTEGER NOT NULL,
    created_at INTEGER NOT NULL
);
