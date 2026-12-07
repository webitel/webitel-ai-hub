package main

import (
	"errors"
	"fmt"
	"time"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// recordView is one ledger record as the UI shows it.
type recordView struct {
	ID       string    `json:"id"`
	At       time.Time `json:"at"`
	Profile  string    `json:"profile"`
	Provider string    `json:"provider"`
	Model    string    `json:"model"`
	Kind     string    `json:"kind"`
	Outcome  string    `json:"outcome"`
	Err      string    `json:"err,omitempty"`
	Streamed bool      `json:"streamed"`
	Usage    string    `json:"usage"`
}

func viewRecords(recs []hub.UsageRecord) []recordView {
	out := make([]recordView, 0, len(recs))

	for _, r := range recs {
		out = append(out, recordView{
			ID:       r.ID.String(),
			At:       r.At,
			Profile:  r.Profile,
			Provider: r.Provider,
			Model:    r.Model,
			Kind:     string(r.Kind),
			Outcome:  string(r.Outcome),
			Err:      r.Err,
			Streamed: r.Streamed,
			Usage:    usageText(r),
		})
	}

	return out
}

// usageText is the one-line usage of a record, read from the field its kind fills.
func usageText(r hub.UsageRecord) string {
	switch {
	case r.Tokens != nil:
		return tokensText(r.Tokens.BaseTokenUsage)
	case r.Embed != nil:
		return fmt.Sprintf("tokens=%d chunks=%d", r.Embed.Tokens, r.Embed.Chunks)
	case r.Rerank != nil:
		return fmt.Sprintf("pairs=%d", r.Rerank.Pairs)
	case r.Voice != nil:
		return fmt.Sprintf("%s audio_in_ms=%d audio_out_ms=%d",
			tokensText(r.Voice.BaseTokenUsage), r.Voice.AudioInMs, r.Voice.AudioOutMs)
	case r.Transcribe != nil:
		if r.Transcribe.BaseTokenUsage == (aiprovider.BaseTokenUsage{}) {
			return "not reported by the provider"
		}

		return tokensText(r.Transcribe.BaseTokenUsage)
	default:
		return "none"
	}
}

func tokensText(u aiprovider.BaseTokenUsage) string {
	s := fmt.Sprintf("prompt=%d response=%d", u.PromptTokens, u.ResponseTokens)

	if u.ThinkingTokens != 0 {
		s += fmt.Sprintf(" thinking=%d", u.ThinkingTokens)
	}

	if u.CachedReadTokens != 0 {
		s += fmt.Sprintf(" cached=%d", u.CachedReadTokens)
	}

	return s
}

// sessionView is one open session as the UI shows it.
type sessionView struct {
	ID         string    `json:"id"`
	Profile    string    `json:"profile"`
	Provider   string    `json:"provider"`
	Model      string    `json:"model"`
	Kind       string    `json:"kind"`
	State      string    `json:"state"`
	Turns      int       `json:"turns"`
	Started    time.Time `json:"started"`
	LastActive time.Time `json:"last_active"`
}

func viewSessions(infos []hub.SessionInfo) []sessionView {
	out := make([]sessionView, 0, len(infos))

	for _, i := range infos {
		out = append(out, sessionView{
			ID:         i.ID.String(),
			Profile:    i.Profile,
			Provider:   i.Provider,
			Model:      i.Model,
			Kind:       string(i.Kind),
			State:      i.State,
			Turns:      i.Turns,
			Started:    i.Started,
			LastActive: i.LastActive,
		})
	}

	return out
}

// providerView is one provider with what the registry offers per tier.
type providerView struct {
	Name  string     `json:"name"`
	Tiers []tierView `json:"tiers"`
}

type tierView struct {
	Tier         string   `json:"tier"`
	Capabilities []string `json:"capabilities"`
}

// capability names a client interface the registry can bind.
type capability struct {
	name    string
	offered func(*registry.Registry, aiprovider.Descriptor) bool
}

var capabilities = []capability{
	{"llm", offers[aiprovider.LLMClient]},
	{"embed", offers[aiprovider.EmbedClient]},
	{"rerank", offers[aiprovider.RerankClient]},
	{"transcribe", offers[aiprovider.TranscribeClient]},
	{"tts", offers[aiprovider.TTSClient]},
	{"stt", offers[aiprovider.STTClient]},
	{"realtime", offers[aiprovider.RealtimeClient]},
}

// offers asks the registry whether it can bind C for the descriptor. The
// registry has no listing, so the demo asks it per capability: a constructor
// that rejects the empty endpoint still counts as registered; only
// ErrUnsupported means the provider does not offer C.
func offers[C any](reg *registry.Registry, d aiprovider.Descriptor) bool {
	_, err := registry.Resolve[C](reg, d, aiprovider.Endpoint{}, aiprovider.Credential{})

	return !errors.Is(err, registry.ErrUnsupported)
}

func describeRegistry(reg *registry.Registry, providers []string) []providerView {
	out := make([]providerView, 0, len(providers))

	for _, name := range providers {
		pv := providerView{Name: name, Tiers: []tierView{}}

		for _, tier := range []aiprovider.Tier{aiprovider.TierConsumer, aiprovider.TierEnterprise} {
			d := aiprovider.Descriptor{Provider: name, Tier: tier}
			caps := []string{}

			for _, c := range capabilities {
				if c.offered(reg, d) {
					caps = append(caps, c.name)
				}
			}

			if len(caps) > 0 {
				pv.Tiers = append(pv.Tiers, tierView{Tier: string(tier), Capabilities: caps})
			}
		}

		out = append(out, pv)
	}

	return out
}
