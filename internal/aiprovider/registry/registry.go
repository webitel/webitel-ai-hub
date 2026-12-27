// Package registry maps a vendor surface (provider, tier) to the constructors
// of its adapter.
//
// An adapter is a struct with one constructor per capability. New builds the
// registry once at startup and returns it read-only, so it needs no lock.
package registry

import (
	"errors"
	"fmt"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// ErrUnsupported reports that the provider and tier do not offer the capability.
var ErrUnsupported = errors.New("registry: capability not registered")

// ErrDuplicate reports two adapters for one provider and tier.
var ErrDuplicate = errors.New("registry: adapter already registered")

// UnsupportedError says which capability was asked of which vendor surface.
// errors.Is(err, ErrUnsupported) is true for it.
type UnsupportedError struct {
	Descriptor aiprovider.Descriptor
	// Capability is the client interface name, for example "LLMClient".
	Capability string
}

func (e *UnsupportedError) Error() string {
	return fmt.Sprintf("%s: provider=%q tier=%q capability=%s",
		ErrUnsupported, e.Descriptor.Provider, e.Descriptor.Tier, e.Capability)
}

// Is makes errors.Is(err, ErrUnsupported) true.
func (e *UnsupportedError) Is(target error) bool { return target == ErrUnsupported }

// Constructor binds Endpoint and Credential to one client of capability C. It calls
// no vendor and refuses settings of the Endpoint that the capability cannot use, so
// building a client also tells whether a profile can work.
type Constructor[C any] func(aiprovider.Endpoint, aiprovider.Credential) (C, error)

// Adapter is one vendor surface. A nil constructor means that the surface does
// not offer the capability.
type Adapter struct {
	aiprovider.Descriptor

	Models     Constructor[aiprovider.ModelsClient]
	LLM        Constructor[aiprovider.LLMClient]
	Embed      Constructor[aiprovider.EmbedClient]
	Rerank     Constructor[aiprovider.RerankClient]
	TTS        Constructor[aiprovider.TTSClient]
	Transcribe Constructor[aiprovider.TranscribeClient]
	STT        Constructor[aiprovider.STTClient]
	Realtime   Constructor[aiprovider.RealtimeClient]
}

// Registry is read-only.
type Registry struct {
	m map[aiprovider.Descriptor]Adapter
}

// New builds a registry. It fails on an adapter without a provider or a tier
// and on two adapters for one vendor surface.
func New(adapters ...Adapter) (*Registry, error) {
	m := make(map[aiprovider.Descriptor]Adapter, len(adapters))

	for _, a := range adapters {
		if a.Provider == "" || a.Tier == "" {
			return nil, errors.New("registry: adapter requires provider and tier")
		}

		if _, dup := m[a.Descriptor]; dup {
			return nil, fmt.Errorf("%w: provider=%q tier=%q", ErrDuplicate, a.Provider, a.Tier)
		}

		m[a.Descriptor] = a
	}

	return &Registry{m: m}, nil
}

// Supports reports whether the vendor surface can serve a profile of type t,
// without building a client. Use it to validate a profile when it is saved.
func (r *Registry) Supports(d aiprovider.Descriptor, t aiprovider.CapabilityType) bool {
	a := r.adapter(d)

	switch t {
	case aiprovider.CapabilityTypeLLM:
		return a.LLM != nil
	case aiprovider.CapabilityTypeTTS:
		return a.TTS != nil
	case aiprovider.CapabilityTypeSTT:
		return a.STT != nil || a.Transcribe != nil
	case aiprovider.CapabilityTypeEmbedding:
		return a.Embed != nil
	case aiprovider.CapabilityTypeRealtime:
		return a.Realtime != nil
	case aiprovider.CapabilityTypeReranker:
		return a.Rerank != nil
	default:
		return false
	}
}

// Models returns a client that lists the models of the vendor.
func (r *Registry) Models(d aiprovider.Descriptor, ep aiprovider.Endpoint, cred aiprovider.Credential) (aiprovider.ModelsClient, error) {
	return bind(r.adapter(d).Models, d, "ModelsClient", ep, cred)
}

// LLM returns a text generation client.
func (r *Registry) LLM(d aiprovider.Descriptor, ep aiprovider.Endpoint, cred aiprovider.Credential) (aiprovider.LLMClient, error) {
	return bind(r.adapter(d).LLM, d, "LLMClient", ep, cred)
}

// Embed returns an embedding client.
func (r *Registry) Embed(d aiprovider.Descriptor, ep aiprovider.Endpoint, cred aiprovider.Credential) (aiprovider.EmbedClient, error) {
	return bind(r.adapter(d).Embed, d, "EmbedClient", ep, cred)
}

// Rerank returns a rerank client.
func (r *Registry) Rerank(d aiprovider.Descriptor, ep aiprovider.Endpoint, cred aiprovider.Credential) (aiprovider.RerankClient, error) {
	return bind(r.adapter(d).Rerank, d, "RerankClient", ep, cred)
}

// TTS returns a speech synthesis client.
func (r *Registry) TTS(d aiprovider.Descriptor, ep aiprovider.Endpoint, cred aiprovider.Credential) (aiprovider.TTSClient, error) {
	return bind(r.adapter(d).TTS, d, "TTSClient", ep, cred)
}

// Transcribe returns a client that transcribes finished recordings.
func (r *Registry) Transcribe(d aiprovider.Descriptor, ep aiprovider.Endpoint, cred aiprovider.Credential) (aiprovider.TranscribeClient, error) {
	return bind(r.adapter(d).Transcribe, d, "TranscribeClient", ep, cred)
}

// STT returns a live speech recognition client.
func (r *Registry) STT(d aiprovider.Descriptor, ep aiprovider.Endpoint, cred aiprovider.Credential) (aiprovider.STTClient, error) {
	return bind(r.adapter(d).STT, d, "STTClient", ep, cred)
}

// Realtime returns a live duplex session client.
func (r *Registry) Realtime(d aiprovider.Descriptor, ep aiprovider.Endpoint, cred aiprovider.Credential) (aiprovider.RealtimeClient, error) {
	return bind(r.adapter(d).Realtime, d, "RealtimeClient", ep, cred)
}

// adapter returns the zero Adapter, which offers nothing, for an unknown
// surface or a nil registry.
func (r *Registry) adapter(d aiprovider.Descriptor) Adapter {
	if r == nil {
		return Adapter{}
	}

	return r.m[d]
}

func bind[C any](
	ctor Constructor[C], d aiprovider.Descriptor, capability string,
	ep aiprovider.Endpoint, cred aiprovider.Credential,
) (C, error) {
	var zero C

	if ctor == nil {
		return zero, &UnsupportedError{Descriptor: d, Capability: capability}
	}

	c, err := ctor(ep, cred)
	if err != nil {
		return zero, err
	}

	if any(c) == nil {
		return zero, fmt.Errorf("registry: constructor returned a nil %s: provider=%q tier=%q",
			capability, d.Provider, d.Tier)
	}

	return c, nil
}
