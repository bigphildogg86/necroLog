package sqlitedb

import (
	"context"
	"database/sql"
	"fmt"

	"__MODULE_PATH__/internal/item"
)

// SQLiteItemRepository implements repository.ItemRepository using sqlc Queries.
type SQLiteItemRepository struct {
	q  *Queries
	db *sql.DB
}

func NewItemRepository(db *sql.DB) *SQLiteItemRepository {
	return &SQLiteItemRepository{q: New(db), db: db}
}

func (r *SQLiteItemRepository) List(ctx context.Context) ([]*item.Item, error) {
	rows, err := r.q.ListItems(ctx)
	if err != nil {
		return nil, fmt.Errorf("list items: %w", err)
	}
	items := make([]*item.Item, 0, len(rows))
	for _, row := range rows {
		items = append(items, itemFromRow(row))
	}
	return items, nil
}

func (r *SQLiteItemRepository) Get(ctx context.Context, id string) (*item.Item, error) {
	row, err := r.q.GetItem(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get item %s: %w", id, err)
	}
	return itemFromRow(row), nil
}

func (r *SQLiteItemRepository) Create(ctx context.Context, i *item.Item) error {
	err := r.q.CreateItem(ctx, CreateItemParams{
		ID:          i.ID,
		Name:        i.Name,
		Description: i.Description,
		CreatedAt:   i.CreatedAt,
		UpdatedAt:   i.UpdatedAt,
	})
	if err != nil {
		return fmt.Errorf("create item: %w", err)
	}
	return nil
}

func (r *SQLiteItemRepository) Update(ctx context.Context, i *item.Item) error {
	err := r.q.UpdateItem(ctx, UpdateItemParams{
		Name:        i.Name,
		Description: i.Description,
		UpdatedAt:   i.UpdatedAt,
		ID:          i.ID,
	})
	if err != nil {
		return fmt.Errorf("update item: %w", err)
	}
	return nil
}

func (r *SQLiteItemRepository) Delete(ctx context.Context, id string) error {
	if err := r.q.DeleteItem(ctx, id); err != nil {
		return fmt.Errorf("delete item: %w", err)
	}
	return nil
}

// ── Helpers ──────────────────────────────────────────────────────────────────

func itemFromRow(row Item) *item.Item {
	return &item.Item{
		ID:          row.ID,
		Name:        row.Name,
		Description: row.Description,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}
}
