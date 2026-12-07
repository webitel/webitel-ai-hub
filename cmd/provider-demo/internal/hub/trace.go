package hub

// Names of the steps every call passes, in order. Each is a span under the call's
// span, named "hub.<step>".
const (
	StepProfile = "profile"
	StepResolve = "resolve"
	StepCall    = "call"
	StepUsage   = "usage"
)
