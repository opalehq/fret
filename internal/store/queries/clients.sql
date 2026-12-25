-- Note: keep this file ASCII-only (sqlc offsets bug with multi-byte characters).

-- name: CreateClient :one
INSERT INTO clients (driver, label, url, credentials, mappings, created_at)
VALUES (?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetClient :one
SELECT * FROM clients WHERE id = ?;

-- name: ListClients :many
SELECT * FROM clients ORDER BY id;

-- name: UpdateClient :exec
UPDATE clients SET label = ?, url = ?, credentials = ?, mappings = ?, enabled = ? WHERE id = ?;

-- name: DeleteUnusedClient :execrows
-- A client still carrying a file is kept.
DELETE FROM clients
WHERE clients.id = ? AND NOT EXISTS (
    SELECT 1 FROM files f WHERE f.client_id = clients.id
      AND f.status NOT IN ('finished', 'offline', 'corrupted', 'duplicate'));

-- name: SetFileClient :exec
UPDATE files SET client_id = ?, remote_id = ? WHERE id = ?;

-- name: ListEntrustedFiles :many
-- Files a client carries or will carry, in the order they were added.
SELECT * FROM files
WHERE client_id > 0 AND status IN ('queued', 'resolving', 'downloading', 'paused')
ORDER BY id;

-- name: ListClientFiles :many
-- Files of a client that has them, the oldest first.
SELECT id, remote_id, status FROM files WHERE client_id = ? AND remote_id != '' ORDER BY id;

-- name: AddClientPayload :exec
INSERT INTO client_payloads (file_id, name, data) VALUES (?, ?, ?);

-- name: GetClientPayload :one
SELECT * FROM client_payloads WHERE file_id = ?;

-- name: DeleteClientPayload :exec
DELETE FROM client_payloads WHERE file_id = ?;

-- name: SetFilePlaced :exec
UPDATE files SET placed = ? WHERE id = ?;

-- name: LastFileEventCode :one
SELECT code FROM file_events WHERE file_id = ? ORDER BY id DESC LIMIT 1;

-- name: SetFileChoose :exec
UPDATE files SET choose = ? WHERE id = ?;

-- name: SetFileArchives :exec
UPDATE files SET archives = ? WHERE id = ?;

-- name: AddClientArchive :exec
INSERT INTO client_archives (file_id, dir, volumes) VALUES (?, ?, ?);

-- name: DeleteClientArchives :exec
DELETE FROM client_archives WHERE file_id = ?;

-- name: ListClientArchives :many
-- Archives of a parcel still to unpack.
SELECT * FROM client_archives WHERE file_id = ? AND unpacked = 0 ORDER BY id;

-- name: SetClientArchiveUnpacked :exec
UPDATE client_archives SET unpacked = 1 WHERE id = ?;
