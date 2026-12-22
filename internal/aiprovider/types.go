// Package aiprovider is the vendor port of the on-box Hub runtime.
//
// An adapter turns one Hub request into one vendor call and the answer back
// into a Hub type. Adapters register one constructor per capability in
// package registry; the runtime resolves a bound client per call.
// Retry, fallback, tracing and usage recording belong to the runtime.
package aiprovider

import "encoding/json"

// Tier is the vendor API surface. It matches Tier in webitel.ai.v1.
type Tier string

const (
	TierConsumer   Tier = "consumer"
	TierEnterprise Tier = "enterprise"
)

// Descriptor identifies the vendor surface an adapter covers.
type Descriptor struct {
	Provider string
	Tier     Tier
}

// Endpoint is the vendor target for one call. The runtime fills it from the
// connection and the profile. Mode, limits, price class and profile id stay
// outside.
type Endpoint struct {
	// ModelName is the vendor model id, Model.name in webitel.ai.v1. For Azure
	// it is the deployment name.
	ModelName string
	// BaseURL is empty for the vendor default host.
	BaseURL string
	// Region is validated by the adapter constructor.
	Region string
	// Project is the cloud project of an enterprise connection (Agent Platform).
	// Empty for vendors that do not scope calls to a project.
	Project string
	// ProviderStorageDisabled mirrors the data policy of the profile. The
	// adapter sends store=false and does not enable stateful vendor features
	// (background mode, stored conversations, explicit caching).
	ProviderStorageDisabled bool
	Params                  json.RawMessage // profile config.params only; limits stay in the runtime
	ProviderOptions         json.RawMessage // profile provider_options; the runtime merges call overrides
}

// Meta is vendor-side identity of one response, for telemetry and support.
type Meta struct {
	// ResponseModel is the model that actually answered.
	ResponseModel string
	ResponseID    string
	// RequestID is the vendor request id to quote in a support ticket.
	RequestID string
}

// MetaProvider is implemented by every unary response type.
type MetaProvider interface {
	ResponseMeta() Meta
}
