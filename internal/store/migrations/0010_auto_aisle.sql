-- Aisles: 1 while the rules have not chosen the folder of a package yet. They do it once, when its
-- first file leaves; packages created before the aisles, or with a folder, stay at 0.
ALTER TABLE packages ADD COLUMN auto_aisle INTEGER NOT NULL DEFAULT 0;
