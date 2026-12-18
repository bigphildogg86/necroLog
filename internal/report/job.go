package report

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"time"
)

const maxAttempts = 3

// Published runs inside the transaction that finalizes a report. The
// dispatcher can see an outbox entry only after the report commits.
type Published func(context.Context, *sql.Tx, Record) error

type Record struct {
	World         string `json:"world"`
	Kind          Kind   `json:"kind"`
	Start         int64  `json:"start"`
	End           int64  `json:"end"`
	Facts         string `json:"facts_json"`
	PromptVersion int    `json:"prompt_version"`
	Provider      string `json:"provider"`
	Model         string `json:"model"`
	Status        string `json:"status"`
	Body          string `json:"body"`
}

func (s *Service) Run(ctx context.Context, opts Options, now time.Time, published Published) error {
	start, end, due := reportPeriod(opts, now)
	if !due {
		return nil
	}
	// Capture the ingest world once. A world switch during generation must
	// not move the report or its delivery to a different world.
	var world string
	if err := s.db.QueryRowContext(ctx, "SELECT world_id FROM active_world WHERE singleton=1").Scan(&world); err != nil {
		return err
	}
	record := Record{World: world, Kind: opts.Kind, End: end.UnixMilli()}
	var pendingEnd int64
	err := s.db.QueryRowContext(ctx, `
		SELECT period_end FROM reports WHERE world_id=? AND kind=? AND status='pending' AND period_end BETWEEN ? AND ?
		ORDER BY period_end LIMIT 1`, world, opts.Kind, opts.FirstPeriodEnd.UnixMilli(), record.End).Scan(&pendingEnd)
	if err == nil {
		record.End = pendingEnd
	} else if err != sql.ErrNoRows {
		return err
	}
	var attempts, maxTokens int
	var prompt string
	read := func() error {
		return s.db.QueryRowContext(ctx, `
			SELECT period_start, facts_json, prompt_version, provider, model, status, attempts, system_prompt, max_tokens
			FROM reports WHERE world_id=? AND kind=? AND period_end=?`, world, opts.Kind, record.End).
			Scan(&record.Start, &record.Facts, &record.PromptVersion, &record.Provider, &record.Model, &record.Status,
				&attempts, &prompt, &maxTokens)
	}
	if err := read(); err == sql.ErrNoRows {
		facts, err := s.Collect(ctx, opts.Kind, world, start, end)
		if err != nil {
			return err
		}
		if !facts.HasActivity() {
			return nil
		}
		encoded, err := facts.savedJSON()
		if err != nil {
			return err
		}
		if _, err := s.db.ExecContext(ctx, `
			INSERT INTO reports (world_id, kind, period_end, period_start, facts_json, prompt_version, system_prompt,
			                     max_tokens, provider, model, status)
			VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?, ?, 'pending') ON CONFLICT DO NOTHING`,
			world, opts.Kind, record.End, start.UnixMilli(), encoded, PromptVersion, instructionFor(opts),
			opts.MaxTokens, s.provider.Name(), opts.Model); err != nil {
			return err
		}
		if err := read(); err != nil {
			return err
		}
	} else if err != nil {
		return err
	}
	if record.Status != "pending" {
		return nil
	}

	modelFacts := record.Facts
	if record.PromptVersion >= 11 {
		var snapshot reportEvidence
		if err := json.Unmarshal([]byte(record.Facts), &snapshot); err != nil {
			return fmt.Errorf("decode saved report evidence: %w", err)
		}
		snapshot.Facts.usePlayerNames(snapshot.ProsePlayers)
		modelFacts, err = snapshot.Facts.JSON()
		if err != nil {
			return err
		}
	}
	if attempts > 0 {
		prompt += "\nFor this retry, write three to six standalone sentences totaling at most 160 words. Use one recorded observation per sentence. Omit transitions, interpretations, and statements about what did not happen."
	}
	input, err := generationInput(modelFacts, attempts > 0)
	if err != nil {
		return err
	}
	result, genErr := s.generate(ctx, prompt, record.Model, maxTokens, input, modelFacts)
	record.Status, record.Body = "ready", result.Text
	if genErr != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if attempts+1 < maxAttempts {
			if _, err := s.db.ExecContext(ctx, `UPDATE reports SET attempts=attempts+1
				WHERE world_id=? AND kind=? AND period_end=? AND status='pending' AND attempts=?`,
				world, opts.Kind, record.End, attempts); err != nil {
				return err
			}
			return fmt.Errorf("generate %s: %w", opts.Kind, genErr)
		}
		var facts Facts
		if err := json.Unmarshal([]byte(modelFacts), &facts); err != nil {
			return err
		}
		record.Status, record.Body = "facts-only", facts.EditorialFallback(opts.Kind)
	} else {
		record.Model = result.Model
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	updated, err := tx.ExecContext(ctx, `UPDATE reports SET status=?, body=?, model=?, attempts=attempts+1
		WHERE world_id=? AND kind=? AND period_end=? AND status='pending' AND attempts=?`,
		record.Status, record.Body, record.Model, world, opts.Kind, record.End, attempts)
	if err != nil {
		return err
	}
	changed, err := updated.RowsAffected()
	if err != nil {
		return err
	}
	if changed == 1 && published != nil && record.Status == "ready" {
		if err := published(ctx, tx, record); err != nil {
			return err
		}
	}
	return tx.Commit()
}

func reportPeriod(opts Options, now time.Time) (time.Time, time.Time, bool) {
	if opts.CalendarZone == nil {
		end := now.UTC().Truncate(opts.Interval)
		return end.Add(-opts.Lookback), end, true
	}
	local := now.In(opts.CalendarZone)
	end := time.Date(local.Year(), local.Month(), local.Day(), 0, 0, 0, 0, opts.CalendarZone)
	if opts.Interval == 7*24*time.Hour {
		daysSinceMonday := (int(local.Weekday()) + 6) % 7
		end = end.AddDate(0, 0, -daysSinceMonday)
	}
	start := end.AddDate(0, 0, -int(opts.Lookback/(24*time.Hour)))
	return start, end, !now.Before(end.Add(opts.CalendarDelay)) && !end.Before(opts.FirstPeriodEnd)
}

func (s *Service) Recent(ctx context.Context, world string) ([]Record, error) {
	rows, err := s.db.QueryContext(ctx, `
		SELECT world_id, kind, period_start, period_end, facts_json, prompt_version, provider, model, status, body
		FROM reports WHERE world_id=? AND status IN ('ready', 'facts-only') ORDER BY period_end DESC, kind LIMIT 20`, world)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	records := []Record{}
	for rows.Next() {
		var record Record
		if err := rows.Scan(&record.World, &record.Kind, &record.Start, &record.End, &record.Facts,
			&record.PromptVersion, &record.Provider, &record.Model, &record.Status, &record.Body); err != nil {
			return nil, err
		}
		records = append(records, record)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	rows.Close()
	for i, record := range records {
		if record.Kind != DailyObituaries {
			continue
		}
		var digest ObituaryDigest
		if err := json.Unmarshal([]byte(record.Facts), &digest); err != nil ||
			len(digest.Entries) == 0 || digest.Entries[0].DeathID != 0 {
			continue
		}
		// Older digests stored excerpts only. Read the saved obituaries for the
		// same world and time window without changing the posted digest.
		full, err := s.ObituaryDigest(ctx, world, time.UnixMilli(record.Start), time.UnixMilli(record.End), false)
		if err == nil && full.Deaths > 0 {
			records[i].Body = full.Text()
		}
	}
	return records, nil
}
