package report

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"net/url"
	"time"

	"github.com/Dmetrikx/necrolog/internal/notify"
)

func Delivery(outbox *notify.Outbox, baseURL string) Published {
	return func(ctx context.Context, tx *sql.Tx, record Record) error {
		kind := record.Kind.NotificationKind()
		start, end := time.UnixMilli(record.Start).UTC(), time.UnixMilli(record.End).UTC()
		body := record.Body
		if record.Kind == DailyObituaries {
			var digest ObituaryDigest
			if err := json.Unmarshal([]byte(record.Facts), &digest); err != nil {
				return err
			}
			body = digest.format(baseURL, 3900)
		}
		_, err := outbox.EnqueueTxForWorld(ctx, tx, record.World, notify.Event{
			Kind:       kind,
			Level:      notify.LevelInfo,
			DedupeKey:  fmt.Sprintf("%s:%s:%d", kind, record.World, record.End),
			Title:      record.Kind.Title(),
			Body:       body,
			OccurredAt: end,
			URL:        "/reports/session-recap?world=" + url.QueryEscape(record.World),
			Fields: []notify.Field{
				{Name: "World", Value: record.World, Inline: true},
				{Name: "Period (UTC)", Value: start.Format(time.RFC3339) + " to " + end.Format(time.RFC3339)},
			},
		})
		return err
	}
}
