-- Account slug for the archive path, and per-folder sync progress.
ALTER TABLE accounts ADD COLUMN slug TEXT NOT NULL DEFAULT '';
ALTER TABLE folders ADD COLUMN last_uid INTEGER NOT NULL DEFAULT 0;
