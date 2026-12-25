-- Files to choose before the departure of a parcel entrusted to a client: 0 no, 1 asked for, 2 the
-- client holds it and Fret waits for the choice.
ALTER TABLE files ADD COLUMN choose INTEGER NOT NULL DEFAULT 0;
