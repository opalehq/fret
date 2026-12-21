-- Version of the remote file given by the server (ETag, Last-Modified), saved at each probe: on
-- resume, a different version means the file changed and the parcel starts over. '' = unknown.
ALTER TABLE files ADD COLUMN etag TEXT NOT NULL DEFAULT '';
ALTER TABLE files ADD COLUMN last_modified TEXT NOT NULL DEFAULT '';
