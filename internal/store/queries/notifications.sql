-- name: AddNotification :exec
INSERT INTO notifications (target, body, next_at, created_at) VALUES (?, ?, ?, ?);

-- name: ListDueNotifications :many
SELECT * FROM notifications WHERE next_at <= ? ORDER BY id LIMIT 100;

-- name: DelayNotification :exec
UPDATE notifications SET attempts = attempts + 1, next_at = ? WHERE id = ?;

-- name: DeleteNotification :exec
DELETE FROM notifications WHERE id = ?;

-- name: ListSettledPackages :many
-- Packages that owe a message and where nothing moves any more: every file is delivered, returned,
-- damaged, already there, or held with an error. A file held by the user (no error) will move again.
SELECT p.id FROM packages p
WHERE p.notify = 1 AND NOT EXISTS (
    SELECT 1 FROM files f WHERE f.package_id = p.id
      AND f.status NOT IN ('finished', 'duplicate', 'offline', 'corrupted')
      AND NOT (f.status = 'paused' AND f.error != ''));

-- name: SetPackageNotify :exec
UPDATE packages SET notify = ? WHERE id = ?;
