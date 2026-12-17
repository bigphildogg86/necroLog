package report

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Dmetrikx/necrolog/internal/ingest"
	"github.com/Dmetrikx/necrolog/internal/repository"
)

const obituaryDigestLimit = 10

type DigestEntry struct {
	DeathID     int64     `json:"death_id"`
	Player      string    `json:"survivor"`
	At          time.Time `json:"died_at"`
	Hours       *float64  `json:"recorded_hours_survived,omitempty"`
	ZombieKills *int64    `json:"zombie_kills,omitempty"`
	PvP         bool      `json:"confirmed_pvp,omitempty"`
	Text        string    `json:"saved_obituary,omitempty"`
}

type ObituaryDigest struct {
	World   string        `json:"world"`
	Start   time.Time     `json:"start_inclusive"`
	End     time.Time     `json:"end_exclusive"`
	Deaths  int           `json:"recorded_deaths"`
	Entries []DigestEntry `json:"entries"`
}

func (s *Service) ObituaryDigest(ctx context.Context, world string, start, end time.Time, includeArchive bool) (ObituaryDigest, error) {
	digest := ObituaryDigest{World: world, Start: start.UTC(), End: end.UTC(), Entries: []DigestEntry{}}
	rows, err := s.db.QueryContext(ctx, `
		SELECT d.id,d.player_id,substr(p.display_name,1,80),d.died_at,d.hours_alive,d.zombie_kills,d.is_pvp,
		       CASE WHEN o.status='generated' THEN o.body ELSE '' END, COUNT(*) OVER ()
		FROM tracked_deaths d
		JOIN tracked_players p ON p.world_id=d.world_id AND p.id=d.player_id
		LEFT JOIN obituaries o ON o.world_id=d.world_id AND o.death_id=d.id
		WHERE d.world_id=? AND d.died_at>=? AND d.died_at<? AND (? OR d.historical=0)
		ORDER BY d.died_at,d.id LIMIT ?`, world, start.UnixMilli(), end.UnixMilli(), includeArchive, obituaryDigestLimit)
	if err != nil {
		return ObituaryDigest{}, err
	}
	defer rows.Close()
	var actors []string
	for rows.Next() {
		var entry DigestEntry
		var actor string
		var timestamp int64
		var hours sql.NullFloat64
		var zombieKills sql.NullInt64
		if err := rows.Scan(&entry.DeathID, &actor, &entry.Player, &timestamp, &hours, &zombieKills, &entry.PvP, &entry.Text, &digest.Deaths); err != nil {
			return ObituaryDigest{}, err
		}
		if zombieKills.Valid {
			entry.ZombieKills = &zombieKills.Int64
		}
		entry.At = time.UnixMilli(timestamp).UTC()
		entry.Hours = bounded(hours, 0, 100_000)
		entry.Text = strings.TrimSpace(entry.Text)
		digest.Entries = append(digest.Entries, entry)
		actors = append(actors, actor)
	}
	if err := rows.Err(); err != nil {
		return ObituaryDigest{}, err
	}
	rows.Close()
	for i := range digest.Entries {
		entry := &digest.Entries[i]
		character, err := repository.DeathCharacterName(ctx, s.db, world, actors[i], entry.At.UnixMilli(), ingest.DeathMergeWindow.Milliseconds())
		if err != nil {
			return ObituaryDigest{}, err
		}
		entry.Player = repository.SurvivorName(entry.Player, character)
	}
	return digest, nil
}

func (d ObituaryDigest) Text() string {
	return d.format("", 0)
}

func (d ObituaryDigest) format(baseURL string, budget int) string {
	lines := []string{fmt.Sprintf("%d recorded %s in %s.", d.Deaths, deathWord(d.Deaths), d.World)}
	remaining := d.Deaths - len(d.Entries)
	footer := ""
	if remaining > 0 {
		footer = fmt.Sprintf("%d more on the Obituaries page.", remaining)
	}
	prefixes := make([]string, len(d.Entries))
	links := make([]string, len(d.Entries))
	overhead := len([]rune(lines[0]+footer)) + 2
	for i, entry := range d.Entries {
		prefixes[i] = strings.Join(strings.Fields(entry.Player), " ") + " — "
		if entry.ZombieKills != nil {
			prefixes[i] += fmt.Sprintf("Zombies killed: %d. ", *entry.ZombieKills)
		}
		if baseURL != "" && entry.DeathID > 0 {
			params := url.Values{"world": {d.World}, "death": {strconv.FormatInt(entry.DeathID, 10)}}
			links[i] = "\n[Full obituary](" + baseURL + "/obituaries?" + params.Encode() + ")"
		}
		overhead += len([]rune(prefixes[i]+links[i])) + 2
	}
	allowance := 0
	if budget > 0 && len(d.Entries) > 0 {
		allowance = max(1, (budget-overhead)/len(d.Entries))
	}
	for i, entry := range d.Entries {
		detail := entry.Text
		if detail == "" {
			detail = "Death recorded."
			if entry.PvP {
				detail = "PvP death recorded."
			}
			if entry.Hours != nil {
				detail += fmt.Sprintf(" Recorded survival time: %g hours.", *entry.Hours)
			}
		}
		if allowance > 0 {
			runes := []rune(detail)
			if len(runes) > allowance {
				excerpt := string(runes[:allowance-1])
				if lastSpace := strings.LastIndex(excerpt, " "); lastSpace > len(excerpt)/2 {
					excerpt = excerpt[:lastSpace]
				}
				detail = strings.TrimSpace(excerpt) + "…"
			}
		}
		lines = append(lines, prefixes[i]+detail+links[i])
	}
	if footer != "" {
		lines = append(lines, footer)
	}
	return strings.Join(lines, "\n\n")
}

func deathWord(count int) string {
	if count == 1 {
		return "death"
	}
	return "deaths"
}

// RunDailyObituaries prepares the last completed calendar day after giving
// the active log sync and obituary generator time to settle.
func (s *Service) RunDailyObituaries(ctx context.Context, now time.Time, zone *time.Location, published Published) error {
	local := now.In(zone)
	end := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, zone)
	if now.Before(end.Add(15 * time.Minute)) {
		return nil
	}
	var world string
	if err := s.db.QueryRowContext(ctx, "SELECT world_id FROM active_world WHERE singleton=1").Scan(&world); err != nil {
		return err
	}
	start := end.AddDate(0, 0, -1)
	digest, err := s.ObituaryDigest(ctx, world, start, end, false)
	if err != nil || digest.Deaths == 0 {
		return err
	}
	facts, err := json.MarshalIndent(digest, "", "  ")
	if err != nil {
		return err
	}
	record := Record{World: world, Kind: DailyObituaries, Start: start.UnixMilli(), End: end.UnixMilli(),
		Facts: string(facts), Provider: "stored-obituaries", Status: "ready", Body: digest.Text()}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	insert, err := tx.ExecContext(ctx, `
		INSERT INTO reports (world_id,kind,period_end,period_start,facts_json,prompt_version,system_prompt,max_tokens,provider,model,status,body)
		VALUES (?,?,?,?,?,0,'',0,?,'',?,?) ON CONFLICT DO NOTHING`,
		record.World, record.Kind, record.End, record.Start, record.Facts, record.Provider, record.Status, record.Body)
	if err != nil {
		return err
	}
	added, err := insert.RowsAffected()
	if err != nil {
		return err
	}
	if added == 1 && published != nil {
		if err := published(ctx, tx, record); err != nil {
			return err
		}
	}
	return tx.Commit()
}
