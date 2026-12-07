// Package registry maps (provider, tier, capability) to one adapter constructor.
//
// Adapters declare what they support in Adapter.Register. New builds the
// registry once at startup and returns it read-only, so Resolve needs no lock.
package registry

import (
	"errors"
	"fmt"
	"reflect"
	"strings"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

// ErrUnsupported reports that the provider and tier do not offer the capability.
var ErrUnsupported = errors.New("registry: capability not registered")

// ErrDuplicate reports that the capability is already registered for the provider and tier.
var ErrDuplicate = errors.New("registry: capability already registered")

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

// Adapter registers the capabilities of one vendor.
type Adapter interface {
	Register(r *Registrar)
}

type key struct {
	provider   string
	tier       string
	capability reflect.Type
}

func keyOf[C any](d aiprovider.Descriptor) key {
	return key{
		provider:   strings.ToLower(d.Provider),
		tier:       strings.ToLower(string(d.Tier)),
		capability: reflect.TypeFor[C](),
	}
}

// Registrar collects registrations while the registry is being built.
// It keeps the first error and New returns it.
type Registrar struct {
	m   map[key]any
	err error
}

// Register adds a constructor of capability C for the descriptor.
// Name C explicitly: Register[aiprovider.LLMClient](r, d, ctor). Without it Go
// infers the concrete return type of ctor and Resolve would not find it.
func Register[C any](r *Registrar, d aiprovider.Descriptor, ctor func(aiprovider.Endpoint, aiprovider.Credential) (C, error)) {
	if r.err != nil {
		return
	}

	if d.Provider == "" || d.Tier == "" {
		r.err = errors.New("registry: descriptor requires provider and tier")

		return
	}

	if ctor == nil {
		r.err = fmt.Errorf("registry: nil constructor: provider=%q tier=%q", d.Provider, d.Tier)

		return
	}

	k := keyOf[C](d)
	if _, dup := r.m[k]; dup {
		r.err = fmt.Errorf("%w: provider=%q tier=%q capability=%s",
			ErrDuplicate, d.Provider, d.Tier, k.capability.Name())

		return
	}

	r.m[k] = ctor
}

// Registry is read-only. It has no Register.
type Registry struct {
	m map[key]any
}

// New builds a registry from adapters. It fails on an invalid or duplicate
// registration.
func New(adapters ...Adapter) (*Registry, error) {
	rr := &Registrar{m: make(map[key]any)}

	for _, a := range adapters {
		if a == nil {
			return nil, errors.New("registry: nil adapter")
		}

		a.Register(rr)

		if rr.err != nil {
			return nil, rr.err
		}
	}

	return &Registry{m: rr.m}, nil
}

// Resolve binds endpoint and credential to one client of capability C.
// It returns an *UnsupportedError when the vendor surface does not offer C.
func Resolve[C any](r *Registry, d aiprovider.Descriptor, ep aiprovider.Endpoint, cred aiprovider.Credential) (C, error) {
	var zero C

	if r == nil {
		return zero, &UnsupportedError{Descriptor: d, Capability: reflect.TypeFor[C]().Name()}
	}

	ctor, ok := r.m[keyOf[C](d)].(func(aiprovider.Endpoint, aiprovider.Credential) (C, error))
	if !ok {
		return zero, &UnsupportedError{Descriptor: d, Capability: reflect.TypeFor[C]().Name()}
	}

	c, err := ctor(ep, cred)
	if err != nil {
		return zero, err
	}

	if any(c) == nil {
		return zero, fmt.Errorf("registry: constructor returned a nil %s: provider=%q tier=%q",
			reflect.TypeFor[C]().Name(), d.Provider, d.Tier)
	}

	return c, nil
}

// Supports reports whether the vendor surface offers capability C, without
// building a client. Use it to validate a profile kind when it is created.
func Supports[C any](r *Registry, d aiprovider.Descriptor) bool {
	if r == nil {
		return false
	}

	_, ok := r.m[keyOf[C](d)]

	return ok
}
