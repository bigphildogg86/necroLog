package item

import (
	"context"
	"fmt"
	"time"

	"github.com/google/uuid"
)

// Repository is the persistence interface the service depends on.
type Repository interface {
	List(ctx context.Context) ([]*Item, error)
	Get(ctx context.Context, id string) (*Item, error)
	Create(ctx context.Context, i *Item) error
	Update(ctx context.Context, i *Item) error
	Delete(ctx context.Context, id string) error
}

// Service handles item business logic.
type Service struct {
	repo Repository
}

func NewService(repo Repository) *Service {
	return &Service{repo: repo}
}

func (s *Service) List(ctx context.Context) ([]*Item, error) {
	return s.repo.List(ctx)
}

func (s *Service) Get(ctx context.Context, id string) (*Item, error) {
	i, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get item: %w", err)
	}
	return i, nil
}

func (s *Service) Create(ctx context.Context, name, description string) (*Item, error) {
	if name == "" {
		return nil, fmt.Errorf("item name is required")
	}
	now := time.Now().UTC()
	i := &Item{
		ID:          uuid.NewString(),
		Name:        name,
		Description: description,
		CreatedAt:   now,
		UpdatedAt:   now,
	}
	if err := s.repo.Create(ctx, i); err != nil {
		return nil, fmt.Errorf("create item: %w", err)
	}
	return i, nil
}

func (s *Service) Update(ctx context.Context, id, name, description string) (*Item, error) {
	i, err := s.repo.Get(ctx, id)
	if err != nil {
		return nil, fmt.Errorf("get item: %w", err)
	}
	if name == "" {
		return nil, fmt.Errorf("item name is required")
	}
	i.Name = name
	i.Description = description
	i.UpdatedAt = time.Now().UTC()
	if err := s.repo.Update(ctx, i); err != nil {
		return nil, fmt.Errorf("update item: %w", err)
	}
	return i, nil
}

func (s *Service) Delete(ctx context.Context, id string) error {
	return s.repo.Delete(ctx, id)
}
