-- Archives found in the files of a client once stored. A download is one parcel whatever it holds, so
-- each archive says on its own whether it was unpacked. dir is relative to the folder of the parcel,
-- volumes is a JSON list of names.
CREATE TABLE client_archives (
    id       INTEGER PRIMARY KEY,
    file_id  INTEGER NOT NULL REFERENCES files (id) ON DELETE CASCADE,
    dir      TEXT    NOT NULL,
    volumes  TEXT    NOT NULL,
    unpacked INTEGER NOT NULL DEFAULT 0
);
CREATE INDEX client_archives_file ON client_archives (file_id);
ALTER TABLE files ADD COLUMN archives INTEGER NOT NULL DEFAULT 0;
