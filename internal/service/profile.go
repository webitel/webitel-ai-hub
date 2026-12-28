package service

import (
	"context"
	"slices"

	"github.com/google/uuid"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/auth"
	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/store"
)

// ProfileService manages the AI profiles of a domain.
type ProfileService struct {
	store  store.ProfileStore
	vendor *ModelProbe
}

func NewProfileService(profiles store.ProfileStore, vendor *ModelProbe) *ProfileService {
	return &ProfileService{store: profiles, vendor: vendor}
}

func (s *ProfileService) List(
	ctx context.Context, caller auth.Caller, filter store.ProfileFilter, page store.Page,
) ([]*model.Profile, bool, error) {
	return s.store.List(ctx, caller.DomainID, filter, page)
}

func (s *ProfileService) Get(ctx context.Context, caller auth.Caller, id uuid.UUID) (*model.Profile, error) {
	return s.store.Get(ctx, caller.DomainID, id)
}

// Create creates an active profile.
func (s *ProfileService) Create(
	ctx context.Context, caller auth.Caller, in *model.Profile,
) (*model.Profile, error) {
	p := *in
	p.DomainID = caller.DomainID
	p.State = model.StateActive
	p.CreatedBy = caller.Author()
	p.UpdatedBy = caller.Author()

	if err := validateSettings(&p); err != nil {
		return nil, err
	}

	if err := s.vendor.Check(ctx, p.DomainID, p.ConnectionID, p.ModelID); err != nil {
		return nil, err
	}

	var created *model.Profile

	err := s.store.WithinTx(ctx, func(ctx context.Context, tx store.ProfileTx) error {
		conn, err := checkConnection(ctx, tx, &p)
		if err != nil {
			return err
		}

		if err := s.checkProviderFields(ctx, tx, &p, conn); err != nil {
			return err
		}

		if err := checkFallback(ctx, tx, &p); err != nil {
			return err
		}

		if p.IsDefault {
			if err := tx.ClearDefault(ctx, &p); err != nil {
				return err
			}
		}

		created, err = tx.Create(ctx, &p)

		return err
	})

	return created, err
}

// Update changes the fields named in mask, which holds the contract names of
// the fields.
func (s *ProfileService) Update(
	ctx context.Context, caller auth.Caller, id uuid.UUID, mask []string, in *model.Profile,
) (*model.Profile, error) {
	var fallback *uuid.UUID
	if slices.Contains(mask, "fallback_profile") {
		fallback = in.FallbackProfileID
	}

	if slices.Contains(mask, "model") {
		if err := s.checkNewModel(ctx, caller.DomainID, id, in.ModelID); err != nil {
			return nil, err
		}
	}

	return s.change(ctx, caller, id, fallback, func(ctx context.Context, tx store.ProfileTx, p *model.Profile) error {
		wasDefault := p.IsDefault

		for _, field := range mask {
			if err := setProfileField(p, field, in); err != nil {
				return err
			}
		}

		if err := validateSettings(p); err != nil {
			return err
		}

		// A profile saved before a rule appeared can still be renamed or disabled.
		if slices.ContainsFunc(mask, dependsOnProvider) {
			conn, err := tx.Connection(ctx, p.DomainID, p.ConnectionID)
			if err != nil {
				return err
			}

			if err := s.checkProviderFields(ctx, tx, p, conn); err != nil {
				return err
			}
		}

		if slices.Contains(mask, "fallback_profile") || slices.Contains(mask, "data_policy") {
			if err := checkFallback(ctx, tx, p); err != nil {
				return err
			}

			if err := checkDependents(ctx, tx, p); err != nil {
				return err
			}
		}

		if !p.IsDefault || wasDefault {
			return nil
		}

		if p.State != model.StateActive {
			return errors.FailedPrecondition("only an active profile can be the default",
				errors.WithID("ai_hub.profile.default_not_active"))
		}

		return tx.ClearDefault(ctx, p)
	})
}

func dependsOnProvider(field string) bool {
	return field == "model" || field == "params" || field == "provider_options"
}

// checkNewModel asks the provider about the model a profile is about to switch to.
func (s *ProfileService) checkNewModel(ctx context.Context, domainID int64, id, modelID uuid.UUID) error {
	current, err := s.store.Get(ctx, domainID, id)
	if err != nil || current.ModelID == modelID {
		return err
	}

	return s.vendor.Check(ctx, domainID, current.ConnectionID, modelID)
}

// SetState moves the profile to a state. An archived profile stays archived.
func (s *ProfileService) SetState(
	ctx context.Context, caller auth.Caller, id uuid.UUID, state int16,
) (*model.Profile, error) {
	return s.change(ctx, caller, id, nil, func(ctx context.Context, tx store.ProfileTx, p *model.Profile) error {
		if p.State == model.StateArchived && state != model.StateArchived {
			return errors.FailedPrecondition("the profile is archived",
				errors.WithID("ai_hub.profile.archived"))
		}

		p.State = state

		if state == model.StateActive {
			// The fallback may have changed while the profile was disabled.
			return checkFallback(ctx, tx, p)
		}

		p.IsDefault = false

		return checkDependents(ctx, tx, p)
	})
}

// change locks the profile, lets edit change it and saves the result, all in
// one transaction. A new fallback profile is locked in the same step, because
// profiles must be locked in id order.
func (s *ProfileService) change(
	ctx context.Context, caller auth.Caller, id uuid.UUID, newFallback *uuid.UUID,
	edit func(ctx context.Context, tx store.ProfileTx, p *model.Profile) error,
) (*model.Profile, error) {
	ids := []uuid.UUID{id}
	if newFallback != nil {
		ids = append(ids, *newFallback)
	}

	var updated *model.Profile

	err := s.store.WithinTx(ctx, func(ctx context.Context, tx store.ProfileTx) error {
		locked, err := tx.Lock(ctx, caller.DomainID, ids...)
		if err != nil {
			return err
		}

		p, ok := locked[id]
		if !ok {
			return errors.NotFound("profile not found", errors.WithID("ai_hub.profile.not_found"))
		}

		p.UpdatedBy = caller.Author()

		if err := edit(ctx, tx, p); err != nil {
			return err
		}

		updated, err = tx.Update(ctx, p)

		return err
	})

	return updated, err
}
