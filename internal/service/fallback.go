package service

import (
	"context"
	"strconv"
	"strings"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	"github.com/webitel/webitel-ai-hub/internal/model"
	"github.com/webitel/webitel-ai-hub/internal/store"
)

// checkFallback checks the fallback profile of p, if it has one.
func checkFallback(ctx context.Context, tx store.ProfileTx, p *model.Profile) error {
	if p.FallbackProfileID == nil {
		return nil
	}

	id := *p.FallbackProfileID
	if id == p.ID {
		return fallbackError("a profile cannot be its own fallback")
	}

	locked, err := tx.Lock(ctx, p.DomainID, id)
	if err != nil {
		return err
	}

	fallback, ok := locked[id]
	if !ok {
		return fallbackError("the fallback profile does not exist")
	}

	if problem := fallbackProblem(p, fallback); problem != "" {
		return fallbackError("the fallback profile " + problem)
	}

	return nil
}

// checkDependents checks that p, after its change, still suits the active
// profiles that use it as their fallback. The others are checked when they are enabled.
func checkDependents(ctx context.Context, tx store.ProfileTx, p *model.Profile) error {
	dependents, err := tx.Dependents(ctx, p.DomainID, p.ID)
	if err != nil {
		return err
	}

	var broken []string

	for _, dependent := range dependents {
		if problem := fallbackProblem(dependent, p); problem != "" {
			broken = append(broken, strconv.Quote(dependent.Name)+" (the fallback "+problem+")")
		}
	}

	if len(broken) > 0 {
		return errors.FailedPrecondition(
			"active profiles use this one as their fallback, and after the change it would not suit them: "+
				strings.Join(broken, ", "),
			errors.WithID("ai_hub.profile.fallback_in_use"),
		)
	}

	return nil
}

func fallbackError(message string) error {
	return errors.FailedPrecondition(message, errors.WithID("ai_hub.profile.fallback_invalid"))
}

// fallbackProblem tells why fallback cannot serve the calls of p, empty when it can.
func fallbackProblem(p, fallback *model.Profile) string {
	switch {
	case fallback.State != model.StateActive:
		return "is not active"
	case fallback.Type != p.Type:
		return "has another type"
	case fallback.FallbackProfileID != nil:
		return "has its own fallback"
	case weaker(fallback.DataPolicy, p.DataPolicy):
		return "has a weaker data policy"
	default:
		return ""
	}
}

// weaker reports whether policy a protects data less than policy b.
func weaker(a, b model.DataPolicy) bool {
	if b.ProviderStorageDisabled && !a.ProviderStorageDisabled {
		return true
	}

	if a.ContentCaptureMode == nil {
		return false
	}

	if b.ContentCaptureMode == nil {
		return true
	}

	moreCalls := *a.ContentCaptureMode == model.CaptureAll && *b.ContentCaptureMode == model.CaptureErrors

	return moreCalls || *a.ContentCaptureTTLDays > *b.ContentCaptureTTLDays
}
