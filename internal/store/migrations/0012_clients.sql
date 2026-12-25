-- External clients (torrent, usenet) Fret drives. AUTOINCREMENT: the id of a removed client is never
-- given to another one, since files keep it.
CREATE TABLE clients (
    id          INTEGER PRIMARY KEY AUTOINCREMENT,
    driver      TEXT    NOT NULL,
    label       TEXT    NOT NULL DEFAULT '',
    url         TEXT    NOT NULL,
    credentials BLOB    NOT NULL,                      -- encrypted (AES-GCM)
    mappings    TEXT    NOT NULL DEFAULT '[]',         -- JSON: folders of the client as Fret sees them
    enabled     INTEGER NOT NULL DEFAULT 1,
    created_at  INTEGER NOT NULL
);

-- A file entrusted to a client: no dock door, the client carries it. remote_id is its id there, ''
-- until the client has it.
ALTER TABLE files ADD COLUMN client_id INTEGER NOT NULL DEFAULT 0;
ALTER TABLE files ADD COLUMN remote_id TEXT NOT NULL DEFAULT '';
CREATE INDEX files_client ON files (client_id) WHERE client_id > 0;

-- Content of a .torrent or .nzb, kept to hand it over once the client answers, or again later.
CREATE TABLE client_payloads (
    file_id INTEGER PRIMARY KEY REFERENCES files (id) ON DELETE CASCADE,
    name    TEXT NOT NULL,
    data    BLOB NOT NULL
);
