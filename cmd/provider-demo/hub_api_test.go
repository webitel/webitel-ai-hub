package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/hub"
	"github.com/webitel/webitel-ai-hub/cmd/provider-demo/internal/static"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/fake"
	"github.com/webitel/webitel-ai-hub/internal/aiprovider/registry"
)

// fakeDemoHub is a demoHub over the fake provider, so the API can be exercised
// without a vendor.
func fakeDemoHub(t *testing.T) *demoHub {
	t.Helper()

	reg, err := registry.New(&fake.LLM{Provider: "fake"})
	if err != nil {
		t.Fatal(err)
	}

	led := static.NewMemLedger(10)
	profiles := static.NewProfiles(map[string]hub.Target{"fake.chat": {
		Descriptor: aiprovider.Descriptor{Provider: "fake", Tier: aiprovider.TierConsumer},
		Endpoint:   aiprovider.Endpoint{EffectiveModel: "m"},
	}})

	return &demoHub{hub: hub.New(reg, profiles, led), ledger: led, reg: reg, providers: []string{"fake"}}
}

func getHubAPI(t *testing.T, s *demoServer, path string, into any) int {
	t.Helper()

	req := httptest.NewRequest(http.MethodGet, path, nil)
	req.Host = "127.0.0.1:8099"

	rec := httptest.NewRecorder()
	s.mux.ServeHTTP(rec, req)

	if into != nil && rec.Code == http.StatusOK {
		if err := json.Unmarshal(rec.Body.Bytes(), into); err != nil {
			t.Fatalf("%s: %v: %s", path, err, rec.Body.String())
		}
	}

	return rec.Code
}

func TestHubAPI_ledgerListsCallsNewestFirst(t *testing.T) {
	d := fakeDemoHub(t)
	s := newDemoServerFor(d, nil)

	for range 2 {
		if _, err := d.hub.Chat(context.Background(), "fake.chat", aiprovider.LLMRequest{}); err != nil {
			t.Fatal(err)
		}
	}

	var out struct {
		Records []recordView `json:"records"`
	}

	if code := getHubAPI(t, s, "/api/hub/ledger", &out); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}

	if len(out.Records) != 2 {
		t.Fatalf("records = %+v", out.Records)
	}

	r := out.Records[0]
	if r.ID == "" || r.Profile != "fake.chat" || r.Kind != "chat" || r.Outcome != "ok" ||
		r.Usage != "prompt=1 response=0" || r.Streamed {
		t.Fatalf("record = %+v", r)
	}

	if out.Records[0].ID == out.Records[1].ID || !out.Records[0].At.After(out.Records[1].At) && !out.Records[0].At.Equal(out.Records[1].At) {
		t.Fatalf("records must be distinct and newest first: %+v", out.Records)
	}
}

func TestHubAPI_sessionsListsOpenSessionsOnly(t *testing.T) {
	d := fakeDemoHub(t)
	s := newDemoServerFor(d, nil)

	var empty struct {
		Sessions []sessionView `json:"sessions"`
	}

	getHubAPI(t, s, "/api/hub/sessions", &empty)

	if empty.Sessions == nil || len(empty.Sessions) != 0 {
		t.Fatalf("no sessions must be [] not null: %+v", empty.Sessions)
	}

	sess, err := d.hub.OpenChat(context.Background(), "fake.chat", hub.ChatOptions{})
	if err != nil {
		t.Fatal(err)
	}

	var open struct {
		Sessions []sessionView `json:"sessions"`
	}

	getHubAPI(t, s, "/api/hub/sessions", &open)

	if len(open.Sessions) != 1 || open.Sessions[0].ID != sess.ID().String() || open.Sessions[0].State != "idle" ||
		open.Sessions[0].Kind != "chat" || open.Sessions[0].Profile != "fake.chat" {
		t.Fatalf("sessions = %+v", open.Sessions)
	}

	_ = sess.Close()

	var closed struct {
		Sessions []sessionView `json:"sessions"`
	}

	getHubAPI(t, s, "/api/hub/sessions", &closed)

	if len(closed.Sessions) != 0 {
		t.Fatalf("a closed session must leave the list: %+v", closed.Sessions)
	}
}

func TestHubAPI_registryListsProvidersWithTheirCapabilities(t *testing.T) {
	s := newDemoServerFor(fakeDemoHub(t), nil)

	var out struct {
		Providers []providerView `json:"providers"`
	}

	if code := getHubAPI(t, s, "/api/hub/registry", &out); code != http.StatusOK {
		t.Fatalf("status = %d", code)
	}

	if len(out.Providers) != 1 || out.Providers[0].Name != "fake" || len(out.Providers[0].Tiers) != 1 ||
		out.Providers[0].Tiers[0].Capabilities[0] != "llm" {
		t.Fatalf("providers = %+v", out.Providers)
	}
}

func TestHubAPI_refusesANonLocalCaller(t *testing.T) {
	s := newDemoServerFor(fakeDemoHub(t), nil)

	for _, path := range []string{"/api/hub/ledger", "/api/hub/sessions", "/api/hub/registry"} {
		req := httptest.NewRequest(http.MethodGet, path, nil)
		req.Host = "evil.example"

		rec := httptest.NewRecorder()
		s.mux.ServeHTTP(rec, req)

		if rec.Code != http.StatusForbidden {
			t.Errorf("%s from a foreign host: status = %d, want 403", path, rec.Code)
		}
	}
}
