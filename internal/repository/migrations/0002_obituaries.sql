-- Personas and LLM-generated obituaries.
--
-- As in 0001, every timestamp column is INTEGER epoch milliseconds.

-- personas is the voice a death is announced in: a system prompt for the
-- model plus the Discord identity the webhook posts under. Discord webhooks
-- accept a per-message username and avatar_url override, which is the whole
-- reason this project uses a webhook rather than a bot -- a bot's identity is
-- global and rate limited.
--
-- avatar_url is a plain URL rather than an uploaded file because Discord
-- requires a publicly reachable URL either way. Storing bytes here would buy
-- nothing except a multipart handler and an unauthenticated serving route.
CREATE TABLE IF NOT EXISTS personas (
    id            INTEGER PRIMARY KEY AUTOINCREMENT,
    name          TEXT    NOT NULL,
    username      TEXT    NOT NULL,
    avatar_url    TEXT    NOT NULL DEFAULT '',
    system_prompt TEXT    NOT NULL,
    active        INTEGER NOT NULL DEFAULT 0,
    created_at    INTEGER NOT NULL,
    updated_at    INTEGER NOT NULL
);
CREATE INDEX IF NOT EXISTS idx_personas_active ON personas (active DESC, id DESC);

-- obituaries is a projection over deaths, one row per death at most.
--
-- deaths is the work queue: it is durable, written inside the ingest
-- transaction, and itself derivable from events. That means a prompt change
-- can be applied retroactively by resetting rows here, the same bet the
-- append-only events table makes one layer down.
--
-- status:
--   pending   -- not generated yet, or a retryable failure; eligible for a run
--   generated -- body holds the obituary; the notification was enqueued
--   failed    -- gave up after attempts hit the cap, or the model refused;
--                the plain death embed was enqueued instead
--   skipped   -- deliberately never announced (see the backfill guard below)
CREATE TABLE IF NOT EXISTS obituaries (
    death_id     INTEGER PRIMARY KEY REFERENCES deaths (id) ON DELETE CASCADE,
    persona_id   INTEGER REFERENCES personas (id) ON DELETE SET NULL,
    status       TEXT    NOT NULL DEFAULT 'pending',
    body         TEXT    NOT NULL DEFAULT '',
    provider     TEXT    NOT NULL DEFAULT '',
    model        TEXT    NOT NULL DEFAULT '',
    attempts     INTEGER NOT NULL DEFAULT 0,
    last_error   TEXT    NOT NULL DEFAULT '',
    created_at   INTEGER NOT NULL,
    generated_at INTEGER
);
CREATE INDEX IF NOT EXISTS idx_obituaries_pending
    ON obituaries (death_id) WHERE status = 'pending';

-- Backfill guard. Announcement moved out of the ingest path and into the
-- obituary-generate job, which treats "a death with no obituaries row" as
-- work to do. Without this, the first run after deploying finds the entire
-- death history unannounced and replays years of obituaries into Discord in
-- one burst, at full API cost.
--
-- Marking history skipped is deterministic and needs no clock-based watermark
-- in the job. A specific old death can still be written up later by deleting
-- its row here.
INSERT OR IGNORE INTO obituaries (death_id, status, created_at)
SELECT id, 'skipped', CAST(strftime('%s', 'now') AS INTEGER) * 1000 FROM deaths;

-- A default persona, so the feature works before anyone opens the admin page.
-- Deliberately plain: it is a starting point to edit, not a house style.
INSERT INTO personas (name, username, avatar_url, system_prompt, active, created_at, updated_at)
VALUES (
    'The Chronicler',
    'The Chronicler',
    '',
    'You are the Chronicler, who records the deaths of survivors in a Project Zomboid'
    || ' apocalypse. Write a short obituary: two or three sentences, at most 80 words.'
    || char(10) || char(10)
    || 'Be specific. Use the facts you are given -- how long they survived, where they'
    || ' fell, what they were good at, how many times they have died before -- and let'
    || ' those details carry the weight. A veteran of forty hours dying in the same'
    || ' street as last time is a different story from a fresh spawn who never made it'
    || ' out of Muldraugh.'
    || char(10) || char(10)
    || 'Be wry and a little elegiac. Do not be cruel, do not moralise, and do not'
    || ' address the reader. Never use bullet points or headings. Write plain prose.',
    1,
    CAST(strftime('%s', 'now') AS INTEGER) * 1000,
    CAST(strftime('%s', 'now') AS INTEGER) * 1000
);
