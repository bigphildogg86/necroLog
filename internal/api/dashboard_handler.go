package api

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	"github.com/Dmetrikx/necrolog/internal/ingest"
	"github.com/Dmetrikx/necrolog/internal/learning"
	"github.com/Dmetrikx/necrolog/internal/report"
	"github.com/Dmetrikx/necrolog/internal/repository"
	sqlitedb "github.com/Dmetrikx/necrolog/internal/repository/sqlite"
	"github.com/Dmetrikx/necrolog/internal/survivor"
)

// Pagination bounds. Every list endpoint is paginated from day one: a year of
// event history is not a SELECT *, and the predecessor project shipped
// unbounded list queries that were fine at hundreds of rows and would not have
// been at tens of thousands.
const (
	defaultLimit = 50
	maxLimit     = 200
)

// DashboardHandler serves the read side of the dashboard.
type DashboardHandler struct {
	db            *sql.DB
	q             *sqlitedb.Queries
	activeWorldID string
}

func NewDashboardHandler(db *sql.DB, activeWorldID string) *DashboardHandler {
	return &DashboardHandler{db: db, q: sqlitedb.New(db), activeWorldID: activeWorldID}
}

func (h *DashboardHandler) requestedWorld(w http.ResponseWriter, r *http.Request) (string, bool) {
	ctx := r.Context()
	id := r.URL.Query().Get("world")
	if id == "" {
		return h.activeWorldID, true
	}
	world, err := h.q.GetWorld(ctx, id)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such world")
		return "", false
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return "", false
	}
	return world.ID, true
}

// page reads limit/offset query params, clamped to sane bounds.
func page(r *http.Request) (limit, offset int64) {
	limit, offset = defaultLimit, 0
	if v := r.URL.Query().Get("limit"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 {
			limit = min(n, maxLimit)
		}
	}
	if v := r.URL.Query().Get("offset"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n >= 0 {
			offset = n
		}
	}
	return limit, offset
}

// Stats returns the dashboard summary tiles.
func (h *DashboardHandler) Stats(w http.ResponseWriter, r *http.Request) {
	worldID, ok := h.requestedWorld(w, r)
	if !ok {
		return
	}
	stats, err := h.q.DashboardStatsForWorld(r.Context(), worldID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	leaders, err := h.zombieKillRecords(r.Context(), worldID, "", false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load zombie kill totals")
		return
	}
	bestLives, err := h.zombieKillRecords(r.Context(), worldID, "", true)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load single-life kill records")
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{
		"world_id":               worldID,
		"zombie_kill_leaders":    leaders,
		"zombie_kill_best_lives": bestLives,
		"total_players":          stats.TotalPlayers,
		"online_players":         stats.OnlinePlayers,
		"total_deaths":           stats.TotalDeaths,
		"total_sessions":         stats.TotalSessions,
		"total_playtime_ms":      stats.TotalPlaytimeMs,
	})
}

type zombieKillLeader struct {
	PlayerID         string `json:"player_id"`
	DisplayName      string `json:"display_name"`
	ZombieKills      int64  `json:"zombie_kills"`
	RecordedDeaths   int64  `json:"recorded_deaths"`
	CurrentKills     *int64 `json:"current_kills,omitempty"`
	BestLifeKills    int64  `json:"best_life_kills"`
	CurrentCharacter string `json:"current_character,omitempty"`
}

func (h *DashboardHandler) zombieKillRecords(ctx context.Context, worldID, playerID string, rankByLife bool) ([]zombieKillLeader, error) {
	rows, err := h.db.QueryContext(ctx, `
		WITH completed AS (
			SELECT player_id, MAX(died_at) AS last_death, SUM(zombie_kills) AS kills,
				COUNT(zombie_kills) AS recorded_deaths, MAX(zombie_kills) AS best_life
			FROM tracked_deaths WHERE world_id = ?1 AND (?2 = '' OR player_id = ?2) GROUP BY player_id
		), snapshots AS (
			SELECT e.actor, CAST(json_extract(e.payload, '$.zombie_kills') AS INTEGER) AS kills,
				COALESCE(json_extract(e.payload, '$.character_name'), '') AS character_name,
				ROW_NUMBER() OVER (PARTITION BY e.actor ORDER BY e.ts DESC, e.id DESC) AS recency
			FROM tracked_events e
			LEFT JOIN completed c ON c.player_id = e.actor
			WHERE e.world_id = ?1 AND e.kind = 'player.zombie_kill_snapshot' AND (?2 = '' OR e.actor = ?2)
				AND (c.last_death IS NULL OR e.ts > c.last_death)
		)
		SELECT p.id, p.display_name, COALESCE(c.kills, 0) + COALESCE(s.kills, 0) AS total,
			COALESCE(c.recorded_deaths, 0), s.kills,
			MAX(COALESCE(c.best_life, 0), COALESCE(s.kills, 0)) AS best_life, COALESCE(s.character_name, '')
		FROM tracked_players p
		LEFT JOIN completed c ON c.player_id = p.id
		LEFT JOIN snapshots s ON s.actor = p.id AND s.recency = 1
		WHERE p.world_id = ?1 AND (?2 = '' OR p.id = ?2) AND (c.recorded_deaths > 0 OR s.kills IS NOT NULL)
		ORDER BY CASE WHEN ?3 THEN best_life ELSE total END DESC, p.display_name COLLATE NOCASE, p.id
		LIMIT 10`, worldID, playerID, rankByLife)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	leaders := make([]zombieKillLeader, 0, 10)
	for rows.Next() {
		var leader zombieKillLeader
		if err := rows.Scan(&leader.PlayerID, &leader.DisplayName, &leader.ZombieKills, &leader.RecordedDeaths, &leader.CurrentKills, &leader.BestLifeKills, &leader.CurrentCharacter); err != nil {
			return nil, err
		}
		leaders = append(leaders, leader)
	}
	return leaders, rows.Err()
}

// ServerStatus reports whether the server is up and who is on it.
func (h *DashboardHandler) ServerStatus(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	worldID, ok := h.requestedWorld(w, r)
	if !ok {
		return
	}

	resp := map[string]any{"online": false, "known": false}

	ping, err := h.q.LatestServerPingForWorld(ctx, worldID)
	switch {
	case errors.Is(err, sql.ErrNoRows):
		// No poll has run yet. Reporting "offline" would be a lie — we simply
		// don't know, and the UI shows a different state for that.
		writeJSON(w, http.StatusOK, resp)
		return
	case err != nil:
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	resp["known"] = true
	resp["online"] = ping.Online == 1
	resp["checked_at"] = ping.Ts
	resp["player_count"] = ping.PlayerCount
	if ping.LatencyMs.Valid {
		resp["latency_ms"] = ping.LatencyMs.Int64
	}
	if ping.Error != "" && !guestRequest(r) {
		resp["error"] = ping.Error
	}

	players, err := h.q.ListOnlinePlayersForWorld(ctx, worldID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	online := make([]map[string]any, 0, len(players))
	now := time.Now().UnixMilli()
	for _, p := range players {
		character, err := repository.CharacterName(ctx, h.db, worldID, p.ID, now, now)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not load character names")
			return
		}
		online = append(online, map[string]any{
			"id":                p.ID,
			"display_name":      p.DisplayName,
			"character_name":    character,
			"death_count":       p.DeathCount,
			"total_playtime_ms": p.TotalPlaytimeMs,
		})
	}
	resp["players"] = online

	writeJSON(w, http.StatusOK, resp)
}

// ServerHistory returns the uptime timeseries behind the dashboard strip.
func (h *DashboardHandler) ServerHistory(w http.ResponseWriter, r *http.Request) {
	worldID, ok := h.requestedWorld(w, r)
	if !ok {
		return
	}
	hours := int64(24)
	if v := r.URL.Query().Get("hours"); v != "" {
		if n, err := strconv.ParseInt(v, 10, 64); err == nil && n > 0 && n <= 24*30 {
			hours = n
		}
	}
	since := time.Now().Add(-time.Duration(hours) * time.Hour).UnixMilli()

	pings, err := h.q.ListServerPingsSinceForWorld(r.Context(), sqlitedb.ListServerPingsSinceForWorldParams{
		RequestedWorldID: worldID, Since: since,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	out := make([]map[string]any, 0, len(pings))
	for _, p := range pings {
		out = append(out, map[string]any{
			"ts":           p.Ts,
			"online":       p.Online == 1,
			"player_count": p.PlayerCount,
		})
	}
	writeJSON(w, http.StatusOK, out)
}

// Players lists the roster.
func (h *DashboardHandler) Players(w http.ResponseWriter, r *http.Request) {
	worldID, ok := h.requestedWorld(w, r)
	if !ok {
		return
	}
	query, ok := readTableQuery(w, r, map[string][]string{
		"survivor": {"display_name COLLATE NOCASE", "character COLLATE NOCASE"},
		"status":   {"status_label COLLATE NOCASE"}, "playtime": {"total_playtime_ms"},
		"sessions": {"session_count"}, "deaths": {"death_count"}, "last-seen": {"last_seen_at"},
	}, "online DESC, last_seen_at DESC, id ASC", "id ASC")
	if !ok {
		return
	}
	records := `WITH records AS (
		SELECT p.*, CASE WHEN :historical THEN 'Historical' WHEN p.online=1 THEN 'online' ELSE 'offline' END AS status_label,
			` + repository.CharacterNameExpression("p.world_id", "p.id", ":now", ":now") + ` AS character
		FROM tracked_players p WHERE p.world_id=:world
	)`
	args := []any{sql.Named("world", worldID), sql.Named("historical", worldID != h.activeWorldID), sql.Named("now", time.Now().UnixMilli())}
	items := make([]map[string]any, 0)
	total, err := query.read(r.Context(), h.db, records,
		searchableSurvivor("display_name")+`||' '||status_label||' '||session_count||' '||death_count||' '||
			total_playtime_ms||' '||COALESCE(datetime(last_seen_at/1000,'unixepoch'),'')`,
		`world_id,id,display_name,steam_id,first_seen_at,last_seen_at,total_playtime_ms,session_count,death_count,online,
			COALESCE(character,'')`, args, func(rows *sql.Rows) error {
			var p sqlitedb.Player
			var character string
			if err := rows.Scan(&p.WorldID, &p.ID, &p.DisplayName, &p.SteamID, &p.FirstSeenAt, &p.LastSeenAt,
				&p.TotalPlaytimeMs, &p.SessionCount, &p.DeathCount, &p.Online, &character); err != nil {
				return err
			}
			item := playerJSON(p, guestRequest(r))
			item["character_name"] = character
			items = append(items, item)
			return nil
		})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

// Player returns one player with their sessions, skills, and deaths.
func (h *DashboardHandler) Player(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	worldID, ok := h.requestedWorld(w, r)
	if !ok {
		return
	}
	id := chi.URLParam(r, "id")

	p, err := h.q.GetPlayerForWorld(ctx, sqlitedb.GetPlayerForWorldParams{
		RequestedWorldID: worldID, ID: id,
	})
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such player")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	sessions, err := h.q.ListSessionsForPlayerInWorld(ctx, sqlitedb.ListSessionsForPlayerInWorldParams{
		RequestedWorldID: worldID, PlayerID: id, Limit: 50,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	skills, err := h.q.ListSkillsForPlayerInWorld(ctx, sqlitedb.ListSkillsForPlayerInWorldParams{
		RequestedWorldID: worldID, PlayerID: id,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}
	deaths, err := h.q.ListDeathsForPlayerInWorld(ctx, sqlitedb.ListDeathsForPlayerInWorldParams{
		RequestedWorldID: worldID, PlayerID: id, Limit: 50,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	sessionItems := make([]map[string]any, 0, len(sessions))
	for _, s := range sessions {
		item := map[string]any{"started_at": s.StartedAt, "end_reason": s.EndReason}
		if s.EndedAt.Valid {
			item["ended_at"] = s.EndedAt.Int64
		}
		if s.DurationMs.Valid {
			item["duration_ms"] = s.DurationMs.Int64
		}
		sessionItems = append(sessionItems, item)
	}

	skillItems := make([]map[string]any, 0, len(skills))
	for _, s := range skills {
		skillItems = append(skillItems, map[string]any{"perk": s.Perk, "level": s.Level})
	}

	deathItems := make([]map[string]any, 0, len(deaths))
	characters := make(map[int64]string, len(deaths))
	for _, d := range deaths {
		item := deathJSON(d.ID, d.DiedAt, d.IsPvp, d.Cause, d.HoursAlive, d.X, d.Y, d.ZombieKills, d.ObituaryTitle, d.Obituary)
		name, err := repository.DeathCharacterName(ctx, h.db, worldID, id, d.DiedAt, ingest.DeathMergeWindow.Milliseconds())
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not load character names")
			return
		}
		if name != "" {
			item["character_name"] = name
			characters[d.ID] = name
		}
		deathItems = append(deathItems, item)
	}

	activity, err := learning.ForPlayer(ctx, h.db, worldID, id)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load learning activity")
		return
	}
	killRecords, err := h.zombieKillRecords(ctx, worldID, id, false)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load zombie kills for survivor")
		return
	}
	var killRecord *zombieKillLeader
	if len(killRecords) > 0 {
		killRecord = &killRecords[0]
	}
	roadkills, err := report.PlayerRoadkills(ctx, h.db, worldID, id, 0, currentLifeEnd)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load likely roadkills")
		return
	}
	var selectedLife *characterLife
	now := time.Now().UnixMilli()
	character, err := repository.CharacterName(ctx, h.db, worldID, id, now, now)
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load character name")
		return
	}
	if selected := r.URL.Query().Get("life"); selected != "" {
		current := selected == "current"
		end := currentLifeEnd
		var deathID *int64
		var hours *float64
		var kills *int64
		if current {
			if killRecord != nil {
				kills = killRecord.CurrentKills
			}
		} else {
			for _, death := range deaths {
				if strconv.FormatInt(death.ID, 10) != selected {
					continue
				}
				end, deathID = death.DiedAt, &death.ID
				if death.HoursAlive.Valid {
					hours = &death.HoursAlive.Float64
				}
				if death.ZombieKills.Valid {
					kills = &death.ZombieKills.Int64
				}
				break
			}
			if deathID == nil {
				writeError(w, http.StatusNotFound, "no such life for this survivor in the selected world")
				return
			}
		}
		life, err := h.characterLife(ctx, worldID, id, end, current)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not load character life")
			return
		}
		var timelineOffset int64
		if raw := r.URL.Query().Get("timeline_offset"); raw != "" {
			timelineOffset, err = strconv.ParseInt(raw, 10, 64)
			if err != nil || timelineOffset < 0 {
				writeError(w, http.StatusBadRequest, "timeline_offset must be a nonnegative integer")
				return
			}
		}
		life.Timeline, err = h.lifeTimeline(ctx, worldID, id, life.start, life.end, timelineOffset)
		if err != nil {
			writeError(w, http.StatusInternalServerError, "could not load character timeline")
			return
		}
		if signedInAdmin(r) {
			life.Injuries, err = survivor.Injuries(ctx, h.db, worldID, id, life.start, life.end)
			if err != nil {
				writeError(w, http.StatusInternalServerError, "could not load injury history")
				return
			}
		}
		lifeCharacter := character
		if deathID != nil {
			lifeCharacter = characters[*deathID]
		}
		for i := range life.Telemetry {
			life.Telemetry[i].Player = repository.SurvivorName(life.Telemetry[i].Player, lifeCharacter)
		}
		for i := range life.Injuries {
			life.Injuries[i].Player = repository.SurvivorName(life.Injuries[i].Player, lifeCharacter)
		}
		life.DeathID, life.HoursAlive, life.Kills = deathID, hours, kills
		selectedLife = &life
	}
	player := playerJSON(p, guestRequest(r))
	player["character_name"] = character
	writeJSON(w, http.StatusOK, map[string]any{
		"life":             selectedLife,
		"zombie_kills":     killRecord,
		"likely_roadkills": roadkills,
		"player":           player,
		"sessions":         sessionItems,
		"skills":           skillItems,
		"deaths":           deathItems,
		"learning":         activity,
	})
}

// Deaths is the obituary list.
func (h *DashboardHandler) Deaths(w http.ResponseWriter, r *http.Request) {
	worldID, ok := h.requestedWorld(w, r)
	if !ok {
		return
	}
	if only := r.URL.Query().Get("death"); only != "" {
		h.singleDeath(w, r, worldID, only)
		return
	}
	query, ok := readTableQuery(w, r, map[string][]string{
		"survivor": {"display_name COLLATE NOCASE", "character COLLATE NOCASE"},
		"cause":    {"cause_label COLLATE NOCASE"}, "survived": {"hours_alive"},
		"location": {"map_x", "map_y"}, "died": {"died_at"},
	}, "died_at DESC, id DESC", "id DESC")
	if !ok {
		return
	}
	records := `WITH records AS (
		SELECT d.id,d.player_id,d.died_at,d.is_pvp,d.cause,d.hours_alive,d.x,d.y,d.zombie_kills,p.display_name,
			CASE WHEN d.x IS NOT NULL AND d.y IS NOT NULL THEN ROUND(d.x) END AS map_x,
			CASE WHEN d.x IS NOT NULL AND d.y IS NOT NULL THEN ROUND(d.y) END AS map_y,
			CASE WHEN d.is_pvp=1 THEN 'PvP' ELSE 'Zombie' END AS cause_label, o.title, o.body,
			` + repository.DeathCharacterNameExpression("d.world_id", "d.player_id", "d.died_at", ":tolerance") + ` AS character
		FROM tracked_deaths d JOIN tracked_players p ON p.world_id=d.world_id AND p.id=d.player_id
		LEFT JOIN obituaries o ON o.world_id=d.world_id AND o.death_id=d.id AND o.status='generated'
		WHERE d.world_id=:world
	)`
	args := []any{sql.Named("world", worldID), sql.Named("tolerance", ingest.DeathMergeWindow.Milliseconds())}
	items := make([]map[string]any, 0)
	total, err := query.read(r.Context(), h.db, records,
		searchableSurvivor("display_name")+`||' '||cause_label||' '||COALESCE(title,'')||' '||COALESCE(body,'')||' '||
			COALESCE(hours_alive,'')||' '||COALESCE(zombie_kills,'')||' '||
			CASE WHEN map_x IS NOT NULL THEN printf('%d, %d',map_x,map_y) ELSE '' END||' '||COALESCE(datetime(died_at/1000,'unixepoch'),'')`,
		`id,player_id,died_at,is_pvp,cause,hours_alive,x,y,zombie_kills,display_name,title,body,COALESCE(character,'')`,
		args, func(rows *sql.Rows) error {
			var id, diedAt, pvp int64
			var player, account, cause, character string
			var hours, x, y sql.NullFloat64
			var kills sql.NullInt64
			var title, body sql.NullString
			if err := rows.Scan(&id, &player, &diedAt, &pvp, &cause, &hours, &x, &y, &kills, &account, &title, &body, &character); err != nil {
				return err
			}
			item := deathJSON(id, diedAt, pvp, cause, hours, x, y, kills, title, body)
			item["player_id"], item["display_name"], item["character_name"] = player, account, character
			items = append(items, item)
			return nil
		})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

func (h *DashboardHandler) singleDeath(w http.ResponseWriter, r *http.Request, world, value string) {
	id, err := strconv.ParseInt(value, 10, 64)
	if err != nil || id < 1 {
		writeError(w, http.StatusBadRequest, "invalid death ID")
		return
	}
	var diedAt, pvp int64
	var playerID, name, cause string
	var hours, x, y sql.NullFloat64
	var zombieKills sql.NullInt64
	var title, obituary sql.NullString
	err = h.db.QueryRowContext(r.Context(), `
		SELECT d.died_at, d.is_pvp, d.player_id, p.display_name, d.cause, d.hours_alive, d.x, d.y, d.zombie_kills, o.title, o.body
		FROM tracked_deaths d JOIN tracked_players p ON p.world_id=d.world_id AND p.id=d.player_id
		LEFT JOIN obituaries o ON o.world_id=d.world_id AND o.death_id=d.id AND o.status='generated'
		WHERE d.world_id=? AND d.id=?`, world, id).Scan(&diedAt, &pvp, &playerID, &name, &cause, &hours, &x, &y, &zombieKills, &title, &obituary)
	if errors.Is(err, sql.ErrNoRows) {
		writeError(w, http.StatusNotFound, "no such obituary in this world")
		return
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, "obituary lookup failed")
		return
	}
	item := deathJSON(id, diedAt, pvp, cause, hours, x, y, zombieKills, title, obituary)
	item["player_id"], item["display_name"] = playerID, name
	character, err := repository.DeathCharacterName(r.Context(), h.db, world, playerID, diedAt, ingest.DeathMergeWindow.Milliseconds())
	if err != nil {
		writeError(w, http.StatusInternalServerError, "could not load character name")
		return
	}
	item["character_name"] = character
	writeJSON(w, http.StatusOK, map[string]any{"items": []map[string]any{item}, "total": 1})
}

// Events is the raw activity feed.
func (h *DashboardHandler) Events(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	worldID, ok := h.requestedWorld(w, r)
	if !ok {
		return
	}
	limit, offset := page(r)

	var rows []sqlitedb.Event
	var err error
	if kind := r.URL.Query().Get("kind"); kind != "" {
		rows, err = h.q.ListEventsByKindForWorld(ctx, sqlitedb.ListEventsByKindForWorldParams{
			RequestedWorldID: worldID, Kind: kind, Limit: limit, Offset: offset,
		})
	} else {
		rows, err = h.q.ListEventsForWorld(ctx, sqlitedb.ListEventsForWorldParams{
			RequestedWorldID: worldID, Limit: limit, Offset: offset,
		})
	}
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	total, err := h.q.CountEventsForWorld(ctx, worldID)
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	items := make([]map[string]any, 0, len(rows))
	for _, e := range rows {
		items = append(items, map[string]any{
			"id":       e.ID,
			"world_id": e.WorldID,
			"ts":       e.Ts,
			"kind":     e.Kind,
			"actor":    e.Actor,
			"payload":  e.Payload,
			"source":   e.Source,
		})
	}
	writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": total})
}

// IngestRuns is the operational history on the admin page.
func (h *DashboardHandler) IngestRuns(w http.ResponseWriter, r *http.Request) {
	worldID, ok := h.requestedWorld(w, r)
	if !ok {
		return
	}
	limit, _ := page(r)

	rows, err := h.q.ListIngestRunsForWorld(r.Context(), sqlitedb.ListIngestRunsForWorldParams{
		RequestedWorldID: worldID, Limit: limit,
	})
	if err != nil {
		writeError(w, http.StatusInternalServerError, err.Error())
		return
	}

	items := make([]map[string]any, 0, len(rows))
	for _, run := range rows {
		item := map[string]any{
			"id":              run.ID,
			"source":          run.Source,
			"trigger":         run.TriggerSource,
			"started_at":      run.StartedAt,
			"status":          run.Status,
			"events_ingested": run.EventsIngested,
		}
		if run.FinishedAt.Valid {
			item["finished_at"] = run.FinishedAt.Int64
		}
		if run.Error != "" {
			item["error"] = run.Error
		}
		items = append(items, item)
	}
	writeJSON(w, http.StatusOK, items)
}

func playerJSON(p sqlitedb.Player, guest bool) map[string]any {
	item := map[string]any{
		"world_id":          p.WorldID,
		"id":                p.ID,
		"display_name":      p.DisplayName,
		"first_seen_at":     p.FirstSeenAt,
		"last_seen_at":      p.LastSeenAt,
		"total_playtime_ms": p.TotalPlaytimeMs,
		"session_count":     p.SessionCount,
		"death_count":       p.DeathCount,
		"online":            p.Online == 1,
	}
	if !guest {
		item["steam_id"] = p.SteamID
	}
	return item
}

// deathJSON shapes one death for the API.
//
// id is included because a death has to be addressable: regenerating its
// obituary is a call against that id. obituary is the generated prose, absent
// when none was written -- either because generation is off, or because it
// failed and the death fell back to the plain embed.
func deathJSON(
	id, diedAt, isPvP int64, cause string, hours, x, y sql.NullFloat64,
	zombieKills sql.NullInt64,
	obituaryTitle, obituary sql.NullString,
) map[string]any {
	item := map[string]any{
		"id":      id,
		"died_at": diedAt,
		"is_pvp":  isPvP == 1,
	}
	if cause != "" {
		item["cause"] = cause
	}
	if hours.Valid {
		item["hours_alive"] = hours.Float64
	}
	if zombieKills.Valid {
		item["zombie_kills"] = zombieKills.Int64
	}
	if x.Valid && y.Valid {
		item["x"], item["y"] = x.Float64, y.Float64
	}
	if obituary.Valid && obituary.String != "" {
		item["obituary"] = obituary.String
	}
	// Empty for a death written up before the model was asked for a headline.
	// The dashboard shows the prose without one rather than inventing a title
	// that is not what Discord actually got.
	if obituaryTitle.Valid && obituaryTitle.String != "" {
		item["obituary_title"] = obituaryTitle.String
	}
	return item
}
