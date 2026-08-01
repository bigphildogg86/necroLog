package item

import (
	"context"
	"testing"
)

type fakeRepo struct {
	items map[string]*Item
}

func newFakeRepo() *fakeRepo {
	return &fakeRepo{items: make(map[string]*Item)}
}

func (r *fakeRepo) List(ctx context.Context) ([]*Item, error) {
	out := make([]*Item, 0, len(r.items))
	for _, i := range r.items {
		out = append(out, i)
	}
	return out, nil
}

func (r *fakeRepo) Get(ctx context.Context, id string) (*Item, error) {
	i, ok := r.items[id]
	if !ok {
		return nil, context.DeadlineExceeded
	}
	return i, nil
}

func (r *fakeRepo) Create(ctx context.Context, i *Item) error {
	r.items[i.ID] = i
	return nil
}

func (r *fakeRepo) Update(ctx context.Context, i *Item) error {
	r.items[i.ID] = i
	return nil
}

func (r *fakeRepo) Delete(ctx context.Context, id string) error {
	delete(r.items, id)
	return nil
}

func TestCreate_RequiresName(t *testing.T) {
	svc := NewService(newFakeRepo())

	if _, err := svc.Create(context.Background(), "", "some description"); err == nil {
		t.Fatal("expected error for empty name, got nil")
	}
}

func TestCreate_Success(t *testing.T) {
	svc := NewService(newFakeRepo())

	got, err := svc.Create(context.Background(), "Widget", "a test widget")
	if err != nil {
		t.Fatalf("unexpected error: %v", err)
	}
	if got.ID == "" {
		t.Error("expected generated ID, got empty string")
	}
	if got.Name != "Widget" {
		t.Errorf("Name = %q, want %q", got.Name, "Widget")
	}
}

func TestUpdate_RequiresName(t *testing.T) {
	repo := newFakeRepo()
	svc := NewService(repo)

	created, err := svc.Create(context.Background(), "Widget", "")
	if err != nil {
		t.Fatalf("setup: unexpected error: %v", err)
	}

	if _, err := svc.Update(context.Background(), created.ID, "", "new description"); err == nil {
		t.Fatal("expected error for empty name, got nil")
	}
}
