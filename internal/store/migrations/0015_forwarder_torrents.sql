-- A torrent waiting at a forwarder: account_id is the account it was given with, remote_id its id there. It
-- takes no dock door, and once ready its files take its place in the shipment.
ALTER TABLE files ADD COLUMN account_id INTEGER NOT NULL DEFAULT 0;

-- Files of such a torrent, kept while they are to be chosen.
CREATE TABLE forwarder_files (
    file_id INTEGER NOT NULL REFERENCES files (id) ON DELETE CASCADE,
    idx     INTEGER NOT NULL,
    ref     TEXT    NOT NULL, -- of the file at the forwarder
    path    TEXT    NOT NULL,
    size    INTEGER NOT NULL,
    wanted  INTEGER NOT NULL DEFAULT 1,
    PRIMARY KEY (file_id, idx)
);
