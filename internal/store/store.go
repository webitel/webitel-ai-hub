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

// ProfileFilter narrows a profile list; a zero field does not filter, except
// that archived profiles are returned only when States lists them.
type ProfileFilter struct {
	Name          string
	ConnectionIDs []uuid.UUID
	Types         []int16
	States        []int16
	Default       *bool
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
	// GetSealed is Get with EncryptedSecret, for a call to the provider.
	GetSealed(ctx context.Context, domainID int64, id uuid.UUID) (*model.Connection, error)
	Create(ctx context.Context, conn *model.Connection) (*model.Connection, error)
	// Update locks the connection, applies change to it and saves the result.
	// A nil EncryptedSecret keeps the stored secret.
	Update(
		ctx context.Context, domainID int64, id uuid.UUID, change func(*model.Connection) error,
	) (*model.Connection, error)
}

// ProfileStore persists profiles.
type ProfileStore interface {
	List(ctx context.Context, domainID int64, filter ProfileFilter, page Page) ([]*model.Profile, bool, error)
	Get(ctx context.Context, domainID int64, id uuid.UUID) (*model.Profile, error)
	// WithinTx runs fn in one transaction and commits it when fn returns nil.
	WithinTx(ctx context.Context, fn func(ctx context.Context, tx ProfileTx) error) error
}

// ProfileTx is what a profile write reads, locks and saves in one transaction.
type ProfileTx interface {
	// Lock locks the profiles and their fallback profiles in id order.
	// Profiles missing from the domain are absent from the result.
	Lock(ctx context.Context, domainID int64, ids ...uuid.UUID) (map[uuid.UUID]*model.Profile, error)
	// Dependents returns the active profiles that use id as their fallback.
	Dependents(ctx context.Context, domainID int64, id uuid.UUID) ([]*model.Profile, error)
	// Connection returns a connection and keeps it unchanged until the end of
	// the transaction.
	Connection(ctx context.Context, domainID int64, id uuid.UUID) (*model.Connection, error)
	Model(ctx context.Context, id uuid.UUID) (*model.Model, error)
	// ClearDefault takes the default flag from the active default profile of the
	// same domain and type as p, if it is another profile.
	ClearDefault(ctx context.Context, p *model.Profile) error
	Create(ctx context.Context, p *model.Profile) (*model.Profile, error)
	Update(ctx context.Context, p *model.Profile) (*model.Profile, error)
}

// ModelStore reads the global model catalog.
type ModelStore interface {
	List(ctx context.Context, filter ModelFilter, page Page) ([]*model.Model, bool, error)
	Get(ctx context.Context, id uuid.UUID) (*model.Model, error)
}

// LedgerStore records the calls to providers.
type LedgerStore interface {
	// Insert saves the records at once and skips the ones already saved.
	Insert(ctx context.Context, records []*model.LedgerRecord) error
	// EraseExpiredContent erases the expired content of up to limit records and
	// returns how many it was.
	EraseExpiredContent(ctx context.Context, limit int) (int64, error)
}
