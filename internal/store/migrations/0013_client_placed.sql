-- How the files of a client got into the warehouse: 'link' (hard links), 'copy', 'move', or 'here' when
-- the client downloads straight into it. '' for a parcel that came through a dock door.
ALTER TABLE files ADD COLUMN placed TEXT NOT NULL DEFAULT '';
