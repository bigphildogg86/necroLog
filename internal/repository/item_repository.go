package repository

import (
	"context"

	"__MODULE_PATH__/internal/item"
)

// ItemRepository defines persistence operations for items.
type ItemRepository interface {
	List(ctx context.Context) ([]*item.Item, error)
	Get(ctx context.Context, id string) (*item.Item, error)
	Create(ctx context.Context, i *item.Item) error
	Update(ctx context.Context, i *item.Item) error
	Delete(ctx context.Context, id string) error
}
