-- Note: keep this file ASCII-only, sqlc miscomputes query offsets with multi-byte characters.
-- ---------- Packages (shipments) ----------

-- name: CreatePackage :one
INSERT INTO packages (name, dest_dir, auto_aisle, priority, password, held, source, notify, position, created_at)
VALUES (?, ?, ?, ?, ?, ?, ?, 1, (SELECT COALESCE(MAX(position), 0) + 1 FROM packages), ?)
RETURNING *;

-- name: SetPackageHeld :exec
UPDATE packages SET held = ? WHERE id = ?;

-- name: SetPackageDir :exec
-- Folder chosen by the rules of the aisles, once for all.
UPDATE packages SET dest_dir = ?, auto_aisle = 0 WHERE id = ?;

-- name: SetPackagePassword :exec
UPDATE packages SET password = ? WHERE id = ?;

-- name: ListUnpackCandidates :many
-- Packages with delivered files not yet unpacked and without unpack error. What a client moved in, it
-- has unpacked itself.
SELECT DISTINCT package_id FROM files
WHERE status = 'finished' AND unpacked = 0 AND unpack_error = ''
  AND (client_id = 0 OR (archives > 0 AND placed != 'move'));

-- name: GetPackage :one
SELECT * FROM packages WHERE id = ?;

-- name: ListDockPackages :many
-- Packages on the dock (not stored in the warehouse).
SELECT * FROM packages WHERE stored_at = 0 ORDER BY position, id;

-- name: UpdatePackage :exec
UPDATE packages SET name = ?, priority = ? WHERE id = ?;

-- name: SetPackagePosition :exec
UPDATE packages SET position = ? WHERE id = ?;

-- name: DeletePackage :exec
DELETE FROM packages WHERE id = ?;

-- ---------- Files (parcels) ----------

-- name: CreateFile :one
INSERT INTO files (package_id, url, name, subdir, status, error, position, created_at, updated_at)
VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)
RETURNING *;

-- name: GetFile :one
SELECT * FROM files WHERE id = ?;

-- name: ListDockFiles :many
SELECT * FROM files
WHERE package_id IN (SELECT id FROM packages WHERE stored_at = 0)
ORDER BY package_id, position, id;

-- name: ListPackageFiles :many
SELECT * FROM files WHERE package_id = ? ORDER BY position, id;

-- name: ListFilesByStatus :many
SELECT * FROM files WHERE status IN (sqlc.slice('statuses')) ORDER BY id;

-- name: NextQueuedFiles :many
-- Next departures through a dock door (a client carries its own files): package priority (express, standard, night), then queue order, then order in package.
SELECT f.* FROM files f
JOIN packages p ON p.id = f.package_id
WHERE f.status = 'queued' AND f.client_id = 0 AND f.account_id = 0 AND p.held = 0
  AND (p.priority != 'night' OR @allow_night = 1)
ORDER BY CASE p.priority WHEN 'express' THEN 0 WHEN 'standard' THEN 1 ELSE 2 END,
         p.position, f.position, f.id
LIMIT @max_files;

-- name: FindActiveFileByURL :one
-- Same link already queued or delivered (excluding duplicates and returns): duplicate detection on add.
SELECT id FROM files
WHERE url = ? AND status NOT IN ('duplicate', 'offline', 'corrupted')
ORDER BY id LIMIT 1;

-- name: SetFileStatus :exec
UPDATE files SET status = ?, error = ?, attempts = ?, wait_until = ?, updated_at = ? WHERE id = ?;

-- name: SetFileInfo :exec
UPDATE files SET name = ?, size = ?, hoster = ?, debrid = ?, resolved_url = ?, etag = ?, last_modified = ?, updated_at = ? WHERE id = ?;

-- name: SetFileReceived :exec
UPDATE files SET received = ?, updated_at = ? WHERE id = ?;

-- name: ReleaseDueRetries :many
-- Retries and imposed waits (customs) whose delay has elapsed go back to the queue.
UPDATE files SET status = 'queued', updated_at = ?
WHERE status IN ('retrying', 'waiting') AND wait_until <= ?
RETURNING id;

-- name: DeleteFile :exec
DELETE FROM files WHERE id = ?;

-- ---------- Segments ----------

-- name: ListSegments :many
SELECT * FROM segments WHERE file_id = ? ORDER BY idx;

-- name: DeleteSegments :exec
DELETE FROM segments WHERE file_id = ?;

-- name: InsertSegment :exec
INSERT INTO segments (file_id, idx, start, end, received) VALUES (?, ?, ?, ?, ?);

-- ---------- Tracking history ----------

-- name: AddFileEvent :exec
INSERT INTO file_events (file_id, status, message, code, args, created_at) VALUES (?, ?, ?, ?, ?, ?);

-- name: ListFileEvents :many
SELECT * FROM file_events WHERE file_id = ? ORDER BY id;

-- ---------- Unpacking ----------

-- name: SetFileUnpack :exec
UPDATE files SET unpacked = ?, unpack_error = ?, updated_at = ? WHERE id = ?;

-- name: ClearPackageUnpackErrors :exec
UPDATE files SET unpack_error = '' WHERE package_id = ? AND unpacked = 0;

-- ---------- Warehouse ----------

-- name: ListStorable :many
-- Packages on the dock whose files are all delivered (or already in the warehouse), with the time
-- of their last change.
SELECT p.id, CAST(MAX(f.updated_at) AS INTEGER) AS last_change
FROM packages p JOIN files f ON f.package_id = p.id
WHERE p.stored_at = 0
GROUP BY p.id
HAVING SUM(CASE WHEN f.status IN ('finished', 'duplicate') THEN 0 ELSE 1 END) = 0;

-- name: StorePackage :execrows
UPDATE packages SET stored_at = ? WHERE id = ? AND stored_at = 0;

-- name: ForgetStoredPackages :execrows
-- Removes from the register the packages stored until a time, except those kept and those with a file
-- not delivered or whose unpacking failed.
DELETE FROM packages
WHERE stored_at > 0 AND stored_at <= @until
  AND packages.id NOT IN (sqlc.slice('keep'))
  AND NOT EXISTS (
    SELECT 1 FROM files f WHERE f.package_id = packages.id
      AND (f.status NOT IN ('finished', 'duplicate') OR f.unpack_error != ''));

-- name: ListStoredPackages :many
-- Stored packages, most recent first. needle (lower case, empty for any) is searched in the package
-- name, the file names and links or a parcel number (file_id, 0 for none); hoster filters on a carrier.
SELECT * FROM packages p
WHERE p.stored_at > 0
  AND p.stored_at >= @since
  AND (@needle = '' OR instr(lower(p.name), @needle) > 0 OR EXISTS (
        SELECT 1 FROM files f WHERE f.package_id = p.id
          AND (instr(lower(f.name), @needle) > 0 OR instr(lower(f.url), @needle) > 0
               OR f.id = @file_id)))
  AND (@hoster = '' OR EXISTS (
        SELECT 1 FROM files f WHERE f.package_id = p.id AND f.hoster = @hoster))
ORDER BY p.stored_at DESC, p.id DESC
LIMIT @lim OFFSET @off;

-- name: CountStoredPackages :one
SELECT COUNT(*) FROM packages p
WHERE p.stored_at > 0
  AND p.stored_at >= @since
  AND (@needle = '' OR instr(lower(p.name), @needle) > 0 OR EXISTS (
        SELECT 1 FROM files f WHERE f.package_id = p.id
          AND (instr(lower(f.name), @needle) > 0 OR instr(lower(f.url), @needle) > 0
               OR f.id = @file_id)))
  AND (@hoster = '' OR EXISTS (
        SELECT 1 FROM files f WHERE f.package_id = p.id AND f.hoster = @hoster));

-- name: StoredTotals :one
-- Stored shipments, their delivered parcels and weight.
SELECT
  CAST((SELECT COUNT(*) FROM packages WHERE stored_at > 0) AS INTEGER) AS shipments,
  CAST(COUNT(f.id) AS INTEGER) AS parcels,
  CAST(COALESCE(SUM(CASE WHEN f.size > 0 THEN f.size ELSE 0 END), 0) AS INTEGER) AS bytes
FROM files f JOIN packages p ON p.id = f.package_id
WHERE p.stored_at > 0 AND f.status = 'finished';

-- name: DeliveredSince :one
-- Parcels delivered since a time, and their weight (from the delivery log).
SELECT
  CAST(COUNT(*) AS INTEGER) AS parcels,
  CAST(COALESCE(SUM(bytes), 0) AS INTEGER) AS bytes
FROM deliveries WHERE delivered_at >= ?;

-- name: WeightByFolder :many
-- Weight of the delivered parcels per warehouse folder, heaviest first.
SELECT p.dest_dir,
  CAST(COUNT(DISTINCT p.id) AS INTEGER) AS shipments,
  CAST(COALESCE(SUM(CASE WHEN f.size > 0 THEN f.size ELSE 0 END), 0) AS INTEGER) AS bytes
FROM packages p JOIN files f ON f.package_id = p.id
WHERE f.status = 'finished'
GROUP BY p.dest_dir
ORDER BY bytes DESC
LIMIT ?;

-- name: AddUnpackedItem :exec
INSERT INTO unpacked_items (package_id, path) VALUES (?, ?);

-- name: ListUnpackedItems :many
SELECT path FROM unpacked_items WHERE package_id = ?;

-- ---------- Delivery log ----------

-- name: AddDelivery :exec
INSERT INTO deliveries (delivered_at, hoster, debrid, bytes) VALUES (?, ?, ?, ?);

-- name: FirstDelivery :one
-- Time of the oldest delivery, 0 when there is none.
SELECT CAST(COALESCE(MIN(delivered_at), 0) AS INTEGER) FROM deliveries;

-- name: DeliveriesByQuarter :many
-- Deliveries since a time, grouped by quarter of an hour: every time zone starts its days on one, so
-- the caller can add them up into its own days and months.
SELECT CAST(delivered_at / 900 * 900 AS INTEGER) AS at,
  CAST(COUNT(*) AS INTEGER) AS parcels,
  CAST(COALESCE(SUM(bytes), 0) AS INTEGER) AS bytes
FROM deliveries WHERE delivered_at >= ?
GROUP BY 1 ORDER BY 1;

-- name: DeliveriesByHoster :many
SELECT hoster,
  CAST(COUNT(*) AS INTEGER) AS parcels,
  CAST(COALESCE(SUM(bytes), 0) AS INTEGER) AS bytes
FROM deliveries WHERE delivered_at >= ?
GROUP BY hoster ORDER BY parcels DESC, bytes DESC, hoster;

-- name: DeliveriesByDebrid :many
SELECT debrid,
  CAST(COUNT(*) AS INTEGER) AS parcels,
  CAST(COALESCE(SUM(bytes), 0) AS INTEGER) AS bytes
FROM deliveries WHERE delivered_at >= ?
GROUP BY debrid ORDER BY parcels DESC, bytes DESC, debrid;
