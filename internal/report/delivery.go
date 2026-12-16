package report

import (
	"context"
	"database/sql"
	"fmt"
	"net/url"
	"time"

	"github.com/Dmetrikx/necrolog/internal/notify"
)

func Delivery(outbox *notify.Outbox) Published {
	return func(ctx context.Context, tx *sql.Tx, record Record) error {
		kind := record.Kind.NotificationKind()
		start, end := time.UnixMilli(record.Start).UTC(), time.UnixMilli(record.End).UTC()
		_, err := outbox.EnqueueTxForWorld(ctx, tx, record.World, notify.Event{
			Kind:       kind,
			Level:      notify.LevelInfo,
			DedupeKey:  fmt.Sprintf("%s:%s:%d", kind, record.World, record.End),
			Title:      record.Kind.Title(),
			Body:       record.Body,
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
