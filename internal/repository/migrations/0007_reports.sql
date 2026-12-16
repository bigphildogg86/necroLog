CREATE TABLE reports (
    world_id TEXT NOT NULL REFERENCES worlds(id),
    kind TEXT NOT NULL,
    period_end INTEGER NOT NULL,
    period_start INTEGER NOT NULL,
    facts_json TEXT NOT NULL,
    prompt_version INTEGER NOT NULL,
    system_prompt TEXT NOT NULL,
    max_tokens INTEGER NOT NULL,
    provider TEXT NOT NULL,
    model TEXT NOT NULL,
    status TEXT NOT NULL CHECK (status IN ('pending', 'ready', 'facts-only')),
    body TEXT NOT NULL DEFAULT '',
    attempts INTEGER NOT NULL DEFAULT 0,
    PRIMARY KEY (world_id, kind, period_end)
);

CREATE INDEX idx_reports_world_period ON reports (world_id, period_end DESC);
