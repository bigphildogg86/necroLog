ALTER TABLE deaths ADD COLUMN historical INTEGER NOT NULL DEFAULT 0 CHECK (historical IN (0, 1));
ALTER TABLE sessions ADD COLUMN archive_log TEXT NOT NULL DEFAULT '';

-- Preserve the skip even if a pre-import image opens this database.
CREATE TRIGGER skip_archive_death_obituary
AFTER INSERT ON deaths WHEN NEW.historical = 1
BEGIN
    INSERT INTO obituaries (world_id, death_id, status, last_error, created_at)
    VALUES (NEW.world_id, NEW.id, 'skipped', 'historical archive import',
            CAST(strftime('%s', 'now') AS INTEGER) * 1000);
END;

CREATE TABLE archive_import_files (
    world_id       TEXT NOT NULL REFERENCES worlds(id) ON UPDATE CASCADE,
    relative_path  TEXT NOT NULL,
    byte_offset    INTEGER NOT NULL CHECK (byte_offset >= 0),
    prefix_sha256  TEXT NOT NULL,
    observed_size  INTEGER NOT NULL,
    observed_mtime INTEGER NOT NULL,
    imported_at    INTEGER NOT NULL,
    PRIMARY KEY (world_id, relative_path)
);
