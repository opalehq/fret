-- Delivery log, for the statistics: one row per parcel delivered, without its name or link. It has no
-- foreign key on purpose: it outlives the shipments removed from the register.
CREATE TABLE deliveries (
    id           INTEGER PRIMARY KEY,
    delivered_at INTEGER NOT NULL,
    hoster       TEXT    NOT NULL DEFAULT '',          -- carrier, or domain of a direct link
    debrid       TEXT    NOT NULL DEFAULT '',          -- forwarder used, '' for none
    bytes        INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX deliveries_at ON deliveries (delivered_at);

-- The parcels still known: a parcel was delivered when its history first says "finished".
INSERT INTO deliveries (delivered_at, hoster, debrid, bytes)
SELECT MIN(e.created_at), f.hoster, f.debrid, CASE WHEN f.size > 0 THEN f.size ELSE 0 END
FROM files f JOIN file_events e ON e.file_id = f.id AND e.status = 'finished'
GROUP BY f.id
ORDER BY 1;
