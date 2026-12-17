CREATE TABLE excluded_players (
    player_id TEXT PRIMARY KEY NOT NULL CHECK (player_id != '')
);

CREATE VIEW tracked_players AS
SELECT * FROM players WHERE id NOT IN (SELECT player_id FROM excluded_players);

CREATE VIEW tracked_events AS
SELECT * FROM events WHERE actor NOT IN (SELECT player_id FROM excluded_players);

CREATE VIEW tracked_deaths AS
SELECT * FROM deaths WHERE player_id NOT IN (SELECT player_id FROM excluded_players);

CREATE VIEW tracked_sessions AS
SELECT * FROM sessions WHERE player_id NOT IN (SELECT player_id FROM excluded_players);
