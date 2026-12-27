// Package store declares the storage contracts of the service.
package store

import (
	"context"

	"github.com/google/uuid"

	"github.com/webitel/webitel-ai-hub/internal/model"
)

// Page selects one page of a list. Number starts from 1 and Size is positive.
// Sort holds comma-separated field names, "-" for descending; empty is the
// default order of the list.
type Page struct {
	Number int
	Size   int
	Sort   string
}

// ConnectionFilter narrows a connection list; a zero field does not filter.
type ConnectionFilter struct {
	Name     string
	Provider string
	Modes    []int16
	Tiers    []int16
	Enabled  *bool
}

// ModelFilter narrows a catalog list; a zero field does not filter.
type ModelFilter struct {
	Provider string
	Tiers    []int16
	Types    []int16
}

// ConnectionStore persists provider connections.
type ConnectionStore interface {
	List(ctx context.Context, domainID int64, filter ConnectionFilter, page Page) ([]*model.Connection, bool, error)
	Get(ctx context.Context, domainID int64, id uuid.UUID) (*model.Connection, error)
	Create(ctx context.Context, conn *model.Connection) (*model.Connection, error)
	// Update locks the connection, applies change to it and saves the result.
	// A nil EncryptedSecret keeps the stored secret.
	Update(
		ctx context.Context, domainID int64, id uuid.UUID, change func(*model.Connection) error,
	) (*model.Connection, error)
}

// ModelStore reads the global model catalog.
type ModelStore interface {
	List(ctx context.Context, filter ModelFilter, page Page) ([]*model.Model, bool, error)
	Get(ctx context.Context, id uuid.UUID) (*model.Model, error)
}
