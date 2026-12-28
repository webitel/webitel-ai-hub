package grpc_test

import (
	"context"
	"strings"
	"sync"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/structpb"

	general "buf.build/gen/go/webitel/general/protocolbuffers/go"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
)

const (
	llm       = aiv1.CapabilityType_CAPABILITY_TYPE_LLM
	tts       = aiv1.CapabilityType_CAPABILITY_TYPE_TTS
	embedding = aiv1.CapabilityType_CAPABILITY_TYPE_EMBEDDING
)

// profileSetup is a domain with a connection and one model of each type.
type profileSetup struct {
	ctx        context.Context //nolint:containedctx // identifies the test domain
	connection *general.UUIDLookup
	models     map[aiv1.CapabilityType]string
}

func newProfileSetup(t *testing.T) profileSetup {
	t.Helper()

	ctx := newDomain(t)
	connection := createConnection(t, ctx, geminiConnection("main"))

	models := make(map[aiv1.CapabilityType]string)
	for _, typ := range []aiv1.CapabilityType{llm, tts, embedding} {
		models[typ] = createModel(t, "gemini", aiv1.Tier_TIER_CONSUMER, typ)
	}

	return profileSetup{ctx: ctx, connection: &general.UUIDLookup{Id: connection.GetId()}, models: models}
}

func (s profileSetup) profile(name string, typ aiv1.CapabilityType) *aiv1.Profile {
	return &aiv1.Profile{
		Name: name, Type: typ, Connection: s.connection, Model: &general.UUIDLookup{Id: s.models[typ]},
	}
}

func (s profileSetup) create(in *aiv1.Profile) (*aiv1.Profile, error) {
	resp, err := call(s.ctx, api.profiles.CreateProfile, &aiv1.CreateProfileRequest{Profile: in})

	return resp.GetProfile(), err
}

func (s profileSetup) mustCreate(t *testing.T, in *aiv1.Profile) *aiv1.Profile {
	t.Helper()

	created, err := s.create(in)
	if err != nil {
		t.Fatalf("create %s: %s", in.GetName(), errors.Details(err))
	}

	return created
}

func (s profileSetup) update(id string, in *aiv1.Profile, mask ...string) (*aiv1.Profile, error) {
	resp, err := call(s.ctx, api.profiles.UpdateProfile,
		&aiv1.UpdateProfileRequest{Id: id, Profile: in, XJsonMask: mask})

	return resp.GetProfile(), err
}

func (s profileSetup) get(t *testing.T, id string, fields ...string) *aiv1.Profile {
	t.Helper()

	return mustCall(t, s.ctx, api.profiles.GetProfile, &aiv1.GetProfileRequest{Id: id, Fields: fields}).GetProfile()
}

func (s profileSetup) disable(id string) error {
	_, err := call(s.ctx, api.profiles.DisableProfile, &aiv1.DisableProfileRequest{Id: id})

	return err
}

func (s profileSetup) enable(id string) error {
	_, err := call(s.ctx, api.profiles.EnableProfile, &aiv1.EnableProfileRequest{Id: id})

	return err
}

func (s profileSetup) archive(id string) error {
	_, err := call(s.ctx, api.profiles.ArchiveProfile, &aiv1.ArchiveProfileRequest{Id: id})

	return err
}

func object(t *testing.T, fields map[string]any) *structpb.Struct {
	t.Helper()

	s, err := structpb.NewStruct(fields)
	if err != nil {
		t.Fatal(err)
	}

	return s
}

func capture(mode aiv1.ContentCaptureMode, days int32) *aiv1.DataPolicy {
	return &aiv1.DataPolicy{ContentCapture: &aiv1.ContentCapture{Mode: mode, TtlDays: days}}
}

func TestCreateProfile(t *testing.T) {
	s := newProfileSetup(t)
	fallback := s.mustCreate(t, s.profile("reserve", llm))

	in := s.profile("chat", llm)
	in.Default = true
	in.FallbackProfile = &general.UUIDLookup{Id: fallback.GetId()}
	in.Params = object(t, map[string]any{"temperature": 0.5, "max_output_tokens": 100})
	in.Limits = &aiv1.ProfileLimits{MaxSessionMin: 15}
	in.ProviderOptions = object(t, map[string]any{"gemini": map[string]any{"topK": 40}})
	in.DataPolicy = capture(aiv1.ContentCaptureMode_CONTENT_CAPTURE_MODE_ERRORS, 7)

	created := s.mustCreate(t, in)

	want := proto.Clone(in).(*aiv1.Profile)
	want.Id = created.GetId()
	want.DomainId = created.GetDomainId()
	want.State = aiv1.ProfileState_PROFILE_STATE_ACTIVE
	want.Connection.Name = "main"
	want.Model.Name = created.GetModel().GetName()
	want.FallbackProfile.Name = "reserve"
	want.CreatedAt, want.UpdatedAt = created.GetCreatedAt(), created.GetUpdatedAt()
	want.CreatedBy, want.UpdatedBy = &general.Lookup{Id: userID}, &general.Lookup{Id: userID}

	if !proto.Equal(created, want) || created.GetCreatedAt() == 0 || created.GetModel().GetName() == "" {
		t.Errorf("created = %v\nwant %v", created, want)
	}

	_, err := s.create(s.profile("chat", tts))
	wantError(t, err, codes.AlreadyExists, "ai_hub.profile.name_taken")
}

func TestCreateProfileWithoutOptionalFields(t *testing.T) {
	s := newProfileSetup(t)
	created := s.mustCreate(t, s.profile("chat", llm))

	if created.GetParams() != nil || created.GetLimits() != nil || created.GetProviderOptions() != nil ||
		created.GetFallbackProfile() != nil || created.GetDataPolicy().GetContentCapture() != nil {
		t.Errorf("unset fields came back set: %v", created)
	}

	var options, config *string
	if err := api.db.QueryRow("SELECT provider_options::text, config::text FROM ai.profile WHERE id = $1",
		created.GetId()).Scan(&options, &config); err != nil {
		t.Fatal(err)
	}

	if options != nil || config != nil {
		t.Errorf("unset fields are stored as %v and %v, want NULL", options, config)
	}
}

func TestCreateProfileRejects(t *testing.T) {
	s := newProfileSetup(t)
	foreign := newProfileSetup(t)
	foreignProfile := foreign.mustCreate(t, foreign.profile("foreign", llm))

	disabled := createConnection(t, s.ctx, geminiConnection("disabled"))
	mustCall(t, s.ctx, api.connections.DisableConnection, &aiv1.DisableConnectionRequest{Id: disabled.GetId()})

	const (
		invalid = codes.InvalidArgument
		failed  = codes.FailedPrecondition
	)

	tests := []struct {
		name     string
		typ      aiv1.CapabilityType
		change   func(*aiv1.Profile)
		wantCode codes.Code
		wantID   string
	}{
		{"connection of another domain", llm, func(p *aiv1.Profile) {
			p.Connection = foreign.connection
		}, failed, "ai_hub.profile.connection_missing"},
		{"disabled connection", llm, func(p *aiv1.Profile) {
			p.Connection = &general.UUIDLookup{Id: disabled.GetId()}
		}, failed, "ai_hub.profile.connection_disabled"},
		{"connection id is not a uuid", llm, func(p *aiv1.Profile) {
			p.Connection = &general.UUIDLookup{Id: "main"}
		}, invalid, "ai_hub.profile.reference_invalid"},
		{"model id is not a uuid", llm, func(p *aiv1.Profile) {
			p.Model = &general.UUIDLookup{Id: "gemini-pro"}
		}, invalid, "ai_hub.profile.reference_invalid"},
		{"fallback id is not a uuid", llm, func(p *aiv1.Profile) {
			p.FallbackProfile = &general.UUIDLookup{Id: "reserve"}
		}, invalid, "ai_hub.profile.reference_invalid"},
		{"missing model", llm, func(p *aiv1.Profile) {
			p.Model = &general.UUIDLookup{Id: s.connection.GetId()}
		}, failed, "ai_hub.profile.model_missing"},
		{"model of another type", llm, func(p *aiv1.Profile) {
			p.Model = &general.UUIDLookup{Id: s.models[tts]}
		}, failed, "ai_hub.profile.model_mismatch"},
		{"model of another provider", llm, func(p *aiv1.Profile) {
			p.Model = &general.UUIDLookup{Id: createModel(t, "cohere", 1, llm)}
		}, failed, "ai_hub.profile.model_mismatch"},
		{"model of another tier", llm, func(p *aiv1.Profile) {
			p.Model = &general.UUIDLookup{Id: createModel(t, "gemini", 2, llm)}
		}, failed, "ai_hub.profile.model_mismatch"},
		{"unknown parameter", llm, func(p *aiv1.Profile) {
			p.Params = object(t, map[string]any{"voice": "Kore"})
		}, invalid, "ai_hub.profile.param_unknown"},
		{"wrong parameter value", llm, func(p *aiv1.Profile) {
			p.Params = object(t, map[string]any{"max_output_tokens": 1.5})
		}, invalid, "ai_hub.profile.param_invalid"},
		{"options of another vendor", llm, func(p *aiv1.Profile) {
			p.ProviderOptions = object(t, map[string]any{"cohere": map[string]any{}})
		}, invalid, "ai_hub.profile.provider_options_unknown"},
		{"options are not an object", llm, func(p *aiv1.Profile) {
			p.ProviderOptions = object(t, map[string]any{"gemini": 1})
		}, invalid, "ai_hub.profile.provider_options_invalid"},
		{"dimensions of a text profile", llm, func(p *aiv1.Profile) {
			p.EmbeddingDimensions = 768
		}, invalid, "ai_hub.profile.embedding_dimensions_unsupported"},
		{"fallback of another domain", llm, func(p *aiv1.Profile) {
			p.FallbackProfile = &general.UUIDLookup{Id: foreignProfile.GetId()}
		}, failed, "ai_hub.profile.fallback_invalid"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			in := s.profile(tt.name, tt.typ)
			tt.change(in)

			_, err := s.create(in)
			wantError(t, err, tt.wantCode, tt.wantID)
		})
	}
}

func TestUpdateProfile(t *testing.T) {
	s := newProfileSetup(t)

	in := s.profile("chat", llm)
	in.Params = object(t, map[string]any{"temperature": 0.5})
	in.Limits = &aiv1.ProfileLimits{MaxSessionMin: 15}
	id := s.mustCreate(t, in).GetId()

	updated, err := s.update(id, &aiv1.Profile{
		Name: "renamed", Type: llm, Connection: s.connection, State: 3,
		Params:     object(t, map[string]any{"max_output_tokens": 5}),
		DataPolicy: &aiv1.DataPolicy{ProviderStorageDisabled: true},
	}, "name", "type", "connection.id", "state", "params.max_output_tokens", "dataPolicy")
	if err != nil {
		t.Fatal(err)
	}

	params := updated.GetParams().AsMap()
	if updated.GetName() != "renamed" || updated.GetState() != aiv1.ProfileState_PROFILE_STATE_ACTIVE ||
		len(params) != 1 || params["max_output_tokens"] != 5.0 ||
		updated.GetLimits().GetMaxSessionMin() != 15 || !updated.GetDataPolicy().GetProviderStorageDisabled() {
		t.Errorf("updated = %v", updated)
	}
}

func TestUpdateProfileModelSettings(t *testing.T) {
	s := newProfileSetup(t)

	in := s.profile("chat", llm)
	in.Params = object(t, map[string]any{"temperature": 0.5})
	in.ProviderOptions = object(t, map[string]any{"gemini": map[string]any{"topK": 40}})
	id := s.mustCreate(t, in).GetId()

	change := &aiv1.Profile{
		Model:           &general.UUIDLookup{Id: createModel(t, "gemini", aiv1.Tier_TIER_CONSUMER, llm)},
		Limits:          &aiv1.ProfileLimits{MaxSessionMin: 30},
		ProviderOptions: object(t, map[string]any{"gemini": map[string]any{"topP": 0.9}}),
	}

	updated, err := s.update(id, change, "model", "limits", "provider_options")
	if err != nil {
		t.Fatal(err)
	}

	if updated.GetModel().GetId() != change.GetModel().GetId() || !proto.Equal(updated.GetLimits(), change.GetLimits()) ||
		!proto.Equal(updated.GetProviderOptions(), change.GetProviderOptions()) ||
		!proto.Equal(updated.GetParams(), in.GetParams()) {
		t.Errorf("updated = %v", updated)
	}

	_, err = s.update(id, &aiv1.Profile{ProviderOptions: object(t, map[string]any{"cohere": map[string]any{}})},
		"provider_options")
	wantError(t, err, codes.InvalidArgument, "ai_hub.profile.provider_options_unknown")

	updated, err = s.update(id, &aiv1.Profile{}, "provider_options")
	if err != nil || updated.GetProviderOptions() != nil {
		t.Errorf("provider options = %v, %v, want none", updated.GetProviderOptions(), err)
	}
}

func TestUpdateProfileRejects(t *testing.T) {
	s := newProfileSetup(t)
	other := createConnection(t, s.ctx, geminiConnection("other"))
	chat := s.mustCreate(t, s.profile("chat", llm))

	vector := s.profile("vector", embedding)
	vector.EmbeddingDimensions = 768
	vectors := s.mustCreate(t, vector)

	tests := []struct {
		name   string
		id     string
		in     *aiv1.Profile
		mask   string
		code   codes.Code
		wantID string
	}{
		{"empty name", chat.GetId(), &aiv1.Profile{}, "name", codes.InvalidArgument, "ai_hub.profile.name_required"},
		{"empty model", chat.GetId(), &aiv1.Profile{}, "model", codes.InvalidArgument, "ai_hub.profile.model_required"},
		{"type change", chat.GetId(), &aiv1.Profile{Type: tts}, "type", codes.InvalidArgument, "ai_hub.profile.immutable_field"},
		{
			"connection change", chat.GetId(), &aiv1.Profile{Connection: &general.UUIDLookup{Id: other.GetId()}},
			"connection", codes.InvalidArgument, "ai_hub.profile.immutable_field",
		},
		{
			"model of another type", chat.GetId(), &aiv1.Profile{Model: &general.UUIDLookup{Id: s.models[tts]}},
			"model", codes.FailedPrecondition, "ai_hub.profile.model_mismatch",
		},
		{
			"cleared dimensions", vectors.GetId(), &aiv1.Profile{}, "embedding_dimensions",
			codes.InvalidArgument, "ai_hub.profile.embedding_dimensions_required",
		},
		{
			"own fallback", chat.GetId(), &aiv1.Profile{FallbackProfile: &general.UUIDLookup{Id: chat.GetId()}},
			"fallback_profile", codes.FailedPrecondition, "ai_hub.profile.fallback_invalid",
		},
		{"unknown profile", other.GetId(), &aiv1.Profile{Name: "x"}, "name", codes.NotFound, "ai_hub.profile.not_found"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := s.update(tt.id, tt.in, tt.mask)
			wantError(t, err, tt.code, tt.wantID)
		})
	}
}

func TestFallbackRules(t *testing.T) {
	const (
		all        = aiv1.ContentCaptureMode_CONTENT_CAPTURE_MODE_ALL
		failedOnly = aiv1.ContentCaptureMode_CONTENT_CAPTURE_MODE_ERRORS
	)

	noStorage := &aiv1.DataPolicy{ProviderStorageDisabled: true}

	tests := []struct {
		name            string
		typ             aiv1.CapabilityType
		policy, reserve *aiv1.DataPolicy
		wantProblem     string
	}{
		{name: "same policy", typ: llm, policy: capture(all, 7), reserve: capture(all, 7)},
		{name: "stricter fallback", typ: llm, policy: capture(all, 7), reserve: capture(failedOnly, 3)},
		{name: "fallback captures nothing", typ: llm, policy: capture(failedOnly, 7)},
		{name: "provider storage allowed", typ: llm, policy: noStorage, wantProblem: "weaker data policy"},
		{name: "captures more calls", typ: llm, policy: capture(failedOnly, 7), reserve: capture(all, 7), wantProblem: "weaker data policy"},
		{name: "keeps longer", typ: llm, policy: capture(all, 7), reserve: capture(all, 8), wantProblem: "weaker data policy"},
		{name: "captures at all", typ: llm, reserve: capture(failedOnly, 1), wantProblem: "weaker data policy"},
		{name: "another type", typ: tts, wantProblem: "another type"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := newProfileSetup(t)

			reserve := s.profile("reserve", llm)
			reserve.DataPolicy = tt.reserve

			in := s.profile("main", tt.typ)
			in.DataPolicy = tt.policy
			in.FallbackProfile = &general.UUIDLookup{Id: s.mustCreate(t, reserve).GetId()}

			_, err := s.create(in)
			if tt.wantProblem == "" {
				if err != nil {
					t.Fatal(err)
				}

				return
			}

			wantError(t, err, codes.FailedPrecondition, "ai_hub.profile.fallback_invalid")

			if !strings.Contains(err.Error(), tt.wantProblem) {
				t.Errorf("error = %q, want it to name %q", err, tt.wantProblem)
			}
		})
	}
}

func TestFallbackInUse(t *testing.T) {
	s := newProfileSetup(t)
	reserve := s.mustCreate(t, s.profile("reserve", llm))
	spare := s.mustCreate(t, s.profile("spare", llm))

	in := s.profile("main", llm)
	in.FallbackProfile = &general.UUIDLookup{Id: reserve.GetId()}
	main := s.mustCreate(t, in)

	toReserve := &aiv1.Profile{FallbackProfile: &general.UUIDLookup{Id: reserve.GetId()}}
	toSpare := &aiv1.Profile{FallbackProfile: &general.UUIDLookup{Id: spare.GetId()}}
	toMain := &aiv1.Profile{FallbackProfile: &general.UUIDLookup{Id: main.GetId()}}

	const inUse = "ai_hub.profile.fallback_in_use"

	wantError(t, s.disable(reserve.GetId()), codes.FailedPrecondition, inUse)
	wantError(t, s.archive(reserve.GetId()), codes.FailedPrecondition, inUse)

	_, err := s.update(reserve.GetId(), toSpare, "fallback_profile")
	wantError(t, err, codes.FailedPrecondition, inUse)

	_, err = s.update(reserve.GetId(),
		&aiv1.Profile{DataPolicy: capture(aiv1.ContentCaptureMode_CONTENT_CAPTURE_MODE_ERRORS, 1)}, "data_policy")
	wantError(t, err, codes.FailedPrecondition, inUse)

	if !strings.Contains(err.Error(), "main") {
		t.Errorf("error = %q, want it to name the dependent profile", err)
	}

	_, err = s.update(spare.GetId(), toMain, "fallback_profile")
	wantError(t, err, codes.FailedPrecondition, "ai_hub.profile.fallback_invalid")

	// A stricter policy of the main profile is checked against its stored fallback.
	_, err = s.update(main.GetId(), &aiv1.Profile{DataPolicy: &aiv1.DataPolicy{ProviderStorageDisabled: true}}, "data_policy")
	wantError(t, err, codes.FailedPrecondition, "ai_hub.profile.fallback_invalid")

	// An archived profile no longer holds its fallback.
	if err := s.archive(main.GetId()); err != nil {
		t.Fatal(err)
	}

	if err := s.disable(reserve.GetId()); err != nil {
		t.Fatal(err)
	}

	_, err = s.update(spare.GetId(), toReserve, "fallback_profile")
	wantError(t, err, codes.FailedPrecondition, "ai_hub.profile.fallback_invalid")
}

// A disabled profile does not hold its fallback, but it cannot be enabled again
// until the fallback suits it.
func TestFallbackOfDisabledProfile(t *testing.T) {
	s := newProfileSetup(t)
	reserve := s.mustCreate(t, s.profile("reserve", llm)).GetId()

	in := s.profile("main", llm)
	in.FallbackProfile = &general.UUIDLookup{Id: reserve}
	main := s.mustCreate(t, in).GetId()

	err := s.disable(reserve)
	wantError(t, err, codes.FailedPrecondition, "ai_hub.profile.fallback_in_use")

	if !strings.Contains(err.Error(), `"main" (the fallback is not active)`) {
		t.Errorf("error = %q, want it to say that the fallback is not active", err)
	}

	for _, id := range []string{main, reserve} {
		if err := s.disable(id); err != nil {
			t.Fatal(err)
		}
	}

	wantError(t, s.enable(main), codes.FailedPrecondition, "ai_hub.profile.fallback_invalid")

	for _, id := range []string{reserve, main} {
		if err := s.enable(id); err != nil {
			t.Fatal(err)
		}
	}
}

func TestFallbackCanBeCleared(t *testing.T) {
	s := newProfileSetup(t)

	in := s.profile("main", llm)
	in.FallbackProfile = &general.UUIDLookup{Id: s.mustCreate(t, s.profile("reserve", llm)).GetId()}
	id := s.mustCreate(t, in).GetId()

	updated, err := s.update(id, &aiv1.Profile{}, "fallback_profile")
	if err != nil || updated.GetFallbackProfile() != nil {
		t.Fatalf("fallback = %v, %v, want none", updated.GetFallbackProfile(), err)
	}
}

func TestProfileOfAnotherDomain(t *testing.T) {
	s, stranger := newProfileSetup(t), newProfileSetup(t)
	id := s.mustCreate(t, s.profile("chat", llm)).GetId()

	_, err := call(stranger.ctx, api.profiles.GetProfile, &aiv1.GetProfileRequest{Id: id})
	wantError(t, err, codes.NotFound, "ai_hub.profile.not_found")

	_, err = stranger.update(id, &aiv1.Profile{Name: "x"}, "name")
	wantError(t, err, codes.NotFound, "ai_hub.profile.not_found")

	wantError(t, stranger.archive(id), codes.NotFound, "ai_hub.profile.not_found")
}

func TestDefaultProfile(t *testing.T) {
	s := newProfileSetup(t)

	other := newProfileSetup(t)
	foreign := other.profile("foreign", llm)
	foreign.Default = true
	foreignID := other.mustCreate(t, foreign).GetId()

	first := s.profile("first", llm)
	first.Default = true
	firstID := s.mustCreate(t, first).GetId()

	speech := s.profile("speech", tts)
	speech.Default = true
	speechID := s.mustCreate(t, speech).GetId()

	secondID := s.mustCreate(t, s.profile("second", llm)).GetId()
	if _, err := s.update(secondID, &aiv1.Profile{Default: true}, "default"); err != nil {
		t.Fatal(err)
	}

	if s.get(t, firstID).GetDefault() || !s.get(t, secondID).GetDefault() || !s.get(t, speechID).GetDefault() {
		t.Error("only the previous default of the same type must be cleared")
	}

	if !other.get(t, foreignID).GetDefault() {
		t.Error("the default of another domain was cleared")
	}

	// A disabled profile stops being the default and cannot become one.
	if err := s.disable(secondID); err != nil {
		t.Fatal(err)
	}

	if s.get(t, secondID).GetDefault() {
		t.Error("a disabled profile is still the default")
	}

	_, err := s.update(secondID, &aiv1.Profile{Default: true}, "default")
	wantError(t, err, codes.FailedPrecondition, "ai_hub.profile.default_not_active")
}

func TestProfileStates(t *testing.T) {
	s := newProfileSetup(t)
	id := s.mustCreate(t, s.profile("chat", llm)).GetId()

	steps := []struct {
		name  string
		run   func(string) error
		want  aiv1.ProfileState
		fails bool
	}{
		{"enable an active one", s.enable, aiv1.ProfileState_PROFILE_STATE_ACTIVE, false},
		{"disable", s.disable, aiv1.ProfileState_PROFILE_STATE_DISABLED, false},
		{"enable", s.enable, aiv1.ProfileState_PROFILE_STATE_ACTIVE, false},
		{"archive", s.archive, aiv1.ProfileState_PROFILE_STATE_ARCHIVED, false},
		{"archive again", s.archive, aiv1.ProfileState_PROFILE_STATE_ARCHIVED, false},
		{"enable an archived one", s.enable, aiv1.ProfileState_PROFILE_STATE_ARCHIVED, true},
		{"disable an archived one", s.disable, aiv1.ProfileState_PROFILE_STATE_ARCHIVED, true},
	}

	for _, step := range steps {
		err := step.run(id)
		if step.fails {
			wantError(t, err, codes.FailedPrecondition, "ai_hub.profile.archived")
		} else if err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}

		if got := s.get(t, id).GetState(); got != step.want {
			t.Fatalf("%s: state = %v, want %v", step.name, got, step.want)
		}
	}
}

func TestListProfiles(t *testing.T) {
	s := newProfileSetup(t)
	second := createConnection(t, s.ctx, geminiConnection("second"))

	chat := s.profile("chat", llm)
	chat.Default = true
	s.mustCreate(t, chat)

	voice := s.profile("voice", tts)
	voice.Connection = &general.UUIDLookup{Id: second.GetId()}
	voiceID := s.mustCreate(t, voice).GetId()

	old := s.mustCreate(t, s.profile("old", llm)).GetId()
	if err := s.archive(old); err != nil {
		t.Fatal(err)
	}

	tests := []struct {
		name string
		req  *aiv1.ListProfilesRequest
		want string
	}{
		{"archived are hidden", &aiv1.ListProfilesRequest{}, "chat,voice"},
		{"archived on request", &aiv1.ListProfilesRequest{States: []aiv1.ProfileState{1, 3}}, "chat,old,voice"},
		{"types", &aiv1.ListProfilesRequest{Types: []aiv1.CapabilityType{tts, embedding}}, "voice"},
		{"connections", &aiv1.ListProfilesRequest{ConnectionIds: []string{second.GetId()}}, "voice"},
		{"default", &aiv1.ListProfilesRequest{Default: proto.Bool(true)}, "chat"},
		{"search", &aiv1.ListProfilesRequest{Q: "vo*"}, "voice"},
		{"sort", &aiv1.ListProfilesRequest{Sort: "-type"}, "voice,chat"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var names []string

			for _, item := range mustCall(t, s.ctx, api.profiles.ListProfiles, tt.req).GetItems() {
				names = append(names, item.GetName())

				if item.GetConnection().GetName() == "" || item.GetModel().GetName() == "" || item.GetDataPolicy() != nil {
					t.Errorf("item = %v, want the default fields with names", item)
				}
			}

			if got := strings.Join(names, ","); got != tt.want {
				t.Errorf("list = %q, want %q", got, tt.want)
			}
		})
	}

	if got := s.get(t, voiceID, "name"); got.GetName() != "voice" || got.GetConnection() != nil {
		t.Errorf("profile = %v, want only the requested fields", got)
	}
}

// TestConcurrentFallbacks links two profiles to each other at the same time:
// both requests are valid alone, but together they would make a loop.
func TestConcurrentFallbacks(t *testing.T) {
	s := newProfileSetup(t)

	for range 10 {
		a := s.mustCreate(t, s.profile("a", llm)).GetId()
		b := s.mustCreate(t, s.profile("b", llm)).GetId()

		link := func(from, to string) error {
			_, err := s.update(from, &aiv1.Profile{FallbackProfile: &general.UUIDLookup{Id: to}}, "fallback_profile")

			return err
		}

		errs := concurrently(func() error { return link(a, b) }, func() error { return link(b, a) })
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("errors = %v, want exactly one", errs)
		}

		if _, err := api.db.Exec("DELETE FROM ai.profile WHERE id = ANY ($1::uuid[])", []string{a, b}); err != nil {
			t.Fatal(err)
		}
	}
}

// TestConcurrentEnableAndDisable enables a profile while its fallback is being
// disabled: only one of the two may succeed.
func TestConcurrentEnableAndDisable(t *testing.T) {
	s := newProfileSetup(t)
	reserve := s.mustCreate(t, s.profile("reserve", llm)).GetId()

	in := s.profile("main", llm)
	in.FallbackProfile = &general.UUIDLookup{Id: reserve}
	main := s.mustCreate(t, in).GetId()

	for range 20 {
		if err := s.disable(main); err != nil {
			t.Fatal(err)
		}

		if err := s.enable(reserve); err != nil {
			t.Fatal(err)
		}

		errs := concurrently(func() error { return s.enable(main) }, func() error { return s.disable(reserve) })
		if (errs[0] == nil) == (errs[1] == nil) {
			t.Fatalf("errors = %v, want exactly one", errs)
		}
	}
}

func TestConcurrentDefaults(t *testing.T) {
	s := newProfileSetup(t)
	a := s.mustCreate(t, s.profile("a", llm)).GetId()
	b := s.mustCreate(t, s.profile("b", llm)).GetId()

	makeDefault := func(id string) error {
		_, err := s.update(id, &aiv1.Profile{Default: true}, "default")

		return err
	}

	for range 10 {
		errs := concurrently(func() error { return makeDefault(a) }, func() error { return makeDefault(b) })
		for _, err := range errs {
			if err != nil && errors.Code(err) != codes.Aborted {
				t.Fatalf("error = %v, want ABORTED for the loser", err)
			}
		}

		items := mustCall(t, s.ctx, api.profiles.ListProfiles,
			&aiv1.ListProfilesRequest{Default: proto.Bool(true)}).GetItems()
		if len(items) != 1 {
			t.Fatalf("%d default profiles, want 1", len(items))
		}

		if _, err := api.db.Exec("UPDATE ai.profile SET is_default = false WHERE domain_id = $1",
			items[0].GetDomainId()); err != nil {
			t.Fatal(err)
		}
	}
}

func concurrently(calls ...func() error) []error {
	var wg sync.WaitGroup

	errs := make([]error, len(calls))
	for i, run := range calls {
		wg.Go(func() { errs[i] = run() })
	}

	wg.Wait()

	return errs
}

func TestProfileModelIsCheckedWithProvider(t *testing.T) {
	setup := newProfileSetup(t)

	connect := func(key string) *general.UUIDLookup {
		conn := geminiConnection(key)
		conn.Credentials = &aiv1.Connection_ApiKey{ApiKey: &aiv1.ApiKey{Value: key}}

		return &general.UUIDLookup{Id: createConnection(t, setup.ctx, conn).GetId()}
	}

	limited := setup.profile("limited", llm)
	limited.Connection = connect(keyLimited)

	_, err := setup.create(limited)
	wantError(t, err, codes.FailedPrecondition, "ai_hub.profile.model_unavailable")

	unreachable := setup.profile("unreachable", llm)
	unreachable.Connection = connect(keyDown)
	setup.mustCreate(t, unreachable)

	created := setup.mustCreate(t, setup.profile("main", llm))

	_, err = updateConnection(setup.ctx, created.GetConnection().GetId(), &aiv1.Connection{
		Credentials: &aiv1.Connection_ApiKey{ApiKey: &aiv1.ApiKey{Value: keyLimited}},
	}, "api_key")
	if err != nil {
		t.Fatal(err)
	}

	// The current model is not asked about again, a new one is.
	if _, err := setup.update(created.GetId(), &aiv1.Profile{Model: created.GetModel()}, "model"); err != nil {
		t.Errorf("the same model: %v", err)
	}

	another := &general.UUIDLookup{Id: createModel(t, "gemini", aiv1.Tier_TIER_CONSUMER, llm)}
	_, err = setup.update(created.GetId(), &aiv1.Profile{Model: another}, "model")
	wantError(t, err, codes.FailedPrecondition, "ai_hub.profile.model_unavailable")
}

// Such a profile would fail only when a call comes.
func TestProfileSettingsSuitTheModel(t *testing.T) {
	setup := newProfileSetup(t)

	const (
		realtime = aiv1.CapabilityType_CAPABILITY_TYPE_REALTIME
		id       = "ai_hub.profile.settings_invalid"
	)

	setup.models[realtime] = createModel(t, "gemini", aiv1.Tier_TIER_CONSUMER, realtime)

	options := func(values map[string]any) *structpb.Struct {
		return object(t, map[string]any{"gemini": values})
	}
	thinking := func(level string) *structpb.Struct {
		return options(map[string]any{"thinkingConfig": map[string]any{"thinkingLevel": level}})
	}

	for typ, wrong := range map[aiv1.CapabilityType]*structpb.Struct{
		llm:       options(map[string]any{"temprature": 1}),
		tts:       options(map[string]any{"topK": 1}),
		embedding: options(map[string]any{"autoTruncate": false}),
		realtime:  thinking("HIGH"),
	} {
		p := setup.profile("wrong", typ)
		p.ProviderOptions = wrong

		if typ == embedding {
			p.EmbeddingDimensions = 8
		}

		_, err := setup.create(p)
		wantError(t, err, codes.InvalidArgument, id)
	}

	p := setup.profile("voice", realtime)
	p.ProviderOptions = thinking("MINIMAL")
	created := setup.mustCreate(t, p)

	_, err := setup.update(created.GetId(), &aiv1.Profile{ProviderOptions: thinking("LOW")}, "provider_options")
	wantError(t, err, codes.InvalidArgument, id)
}

// A rule can appear after a profile was saved, and a new model can bring its own.
func TestProfileWithOldSettingsStaysManageable(t *testing.T) {
	setup := newProfileSetup(t)
	id := setup.mustCreate(t, setup.profile("old", llm)).GetId()

	if _, err := api.db.Exec(`UPDATE ai.profile SET provider_options = '{"gemini": {"gone": 1}}' WHERE id = $1`, id); err != nil {
		t.Fatal(err)
	}

	if _, err := setup.update(id, &aiv1.Profile{Name: "renamed"}, "name"); err != nil {
		t.Errorf("rename: %v", err)
	}

	if err := setup.disable(id); err != nil {
		t.Errorf("disable: %v", err)
	}

	params := object(t, map[string]any{"temperature": 0.5})

	_, err := setup.update(id, &aiv1.Profile{Params: params}, "params")
	wantError(t, err, codes.InvalidArgument, "ai_hub.profile.settings_invalid")

	if _, err := setup.update(id, &aiv1.Profile{Params: params}, "params", "provider_options"); err != nil {
		t.Errorf("params with the old options removed: %v", err)
	}
}
