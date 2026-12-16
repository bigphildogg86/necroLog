-- Non-secret operator settings that may be changed from the authenticated
-- dashboard. Environment variables remain the deployment defaults; rows here
-- are explicit runtime overrides and can be deleted to restore those defaults.
CREATE TABLE IF NOT EXISTS app_settings (
    key        TEXT PRIMARY KEY,
    value      TEXT NOT NULL,
    updated_at INTEGER NOT NULL
);
