ALTER TABLE deaths ADD COLUMN zombie_kills INTEGER
    CHECK (zombie_kills IS NULL OR zombie_kills >= 0);
