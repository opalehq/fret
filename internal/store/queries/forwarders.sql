-- Note: keep this file ASCII-only (sqlc offsets bug with multi-byte characters).

-- name: SetFileAccount :exec
UPDATE files SET account_id = ?, remote_id = ?, hoster = ? WHERE id = ?;

-- name: ListForwardedFiles :many
-- Torrents given or to give to a forwarder, in the order they were added.
SELECT * FROM files
WHERE account_id > 0 AND status IN ('queued', 'resolving', 'downloading')
ORDER BY id;

-- name: FindForwardedFile :one
-- The oldest live parcel following a torrent of an account, another one than id.
SELECT id FROM files
WHERE account_id = ? AND remote_id = ? AND id != ? AND status NOT IN ('offline', 'corrupted', 'duplicate')
ORDER BY id LIMIT 1;

-- name: AddForwarderFile :exec
INSERT INTO forwarder_files (file_id, idx, ref, path, size) VALUES (?, ?, ?, ?, ?);

-- name: ListForwarderFiles :many
SELECT * FROM forwarder_files WHERE file_id = ? ORDER BY idx;

-- name: SetForwarderFileWanted :exec
UPDATE forwarder_files SET wanted = ? WHERE file_id = ? AND idx = ?;

-- name: DeleteForwarderFiles :exec
DELETE FROM forwarder_files WHERE file_id = ?;
