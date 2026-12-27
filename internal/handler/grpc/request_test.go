package grpc

import (
	"slices"
	"testing"

	"google.golang.org/grpc/codes"
	"google.golang.org/protobuf/proto"

	"github.com/webitel/webitel-go-kit/pkg/errors"

	aiv1 "github.com/webitel/webitel-ai-hub/api/ai/v1"
	"github.com/webitel/webitel-ai-hub/internal/store"
)

func TestPageFromProto(t *testing.T) {
	tests := []struct {
		name string
		req  *aiv1.ListConnectionsRequest
		want store.Page
	}{
		{"empty request", &aiv1.ListConnectionsRequest{}, store.Page{Number: 1, Size: 20}},
		{
			"all set",
			&aiv1.ListConnectionsRequest{Page: 3, Size: 100, Sort: "-name"},
			store.Page{Number: 3, Size: 100, Sort: "-name"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := pageFromProto(tt.req); got != tt.want {
				t.Errorf("pageFromProto() = %+v, want %+v", got, tt.want)
			}
		})
	}
}

func TestProjection(t *testing.T) {
	full := &aiv1.Connection{
		Id: "1", Name: "main", Provider: "gemini", Enabled: true,
		Credentials: &aiv1.Connection_ApiKey{ApiKey: &aiv1.ApiKey{ValueSet: true}},
	}

	tests := []struct {
		name     string
		fields   []string
		want     *aiv1.Connection
		wantCode codes.Code
	}{
		{name: "default fields", want: &aiv1.Connection{Id: "1", Name: "main"}},
		{name: "id is always returned", fields: []string{"provider"}, want: &aiv1.Connection{Id: "1", Provider: "gemini"}},
		{name: "credentials", fields: []string{"api_key"}, want: &aiv1.Connection{Id: "1", Credentials: full.GetCredentials()}},
		{name: "other credentials", fields: []string{"azure_ad"}, want: &aiv1.Connection{Id: "1"}},
		{name: "unknown field", fields: []string{"name", "secret"}, wantCode: codes.InvalidArgument},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			fields, err := newProjection(&aiv1.Connection{}, tt.fields, projection{"id", "name"})
			if tt.wantCode != codes.OK {
				if err == nil || errors.Code(err) != tt.wantCode {
					t.Fatalf("newProjection(%q) error = %v, want %v", tt.fields, err, tt.wantCode)
				}

				return
			}

			if err != nil {
				t.Fatal(err)
			}

			got := proto.CloneOf(full)
			fields.apply(got)

			if !proto.Equal(got, tt.want) {
				t.Errorf("apply(%q) = %v, want %v", tt.fields, got, tt.want)
			}
		})
	}
}

func TestUpdateMask(t *testing.T) {
	outputOnly := []string{"id", "enabled"}

	tests := []struct {
		name   string
		paths  []string
		want   []string
		wantID string
	}{
		{name: "contract names", paths: []string{"name", "base_url"}, want: []string{"name", "base_url"}},
		{name: "json names", paths: []string{"baseUrl"}, want: []string{"base_url"}},
		{
			name:  "nested paths select the root once",
			paths: []string{"gcpServiceAccount.projectId", "gcp_service_account.private_key"},
			want:  []string{"gcp_service_account"},
		},
		{name: "output only ignored", paths: []string{"id", "name", "enabled"}, want: []string{"name"}},
		{name: "only output only", paths: []string{"id"}},
		{name: "no paths", wantID: "ai_hub.update.mask_required"},
		{name: "unknown field", paths: []string{"name", "title"}, wantID: "ai_hub.update.field_unknown"},
		{name: "empty path", paths: []string{""}, wantID: "ai_hub.update.field_unknown"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := updateMask(&aiv1.Connection{}, tt.paths, outputOnly)
			if id := errors.ID(err); id != tt.wantID {
				t.Fatalf("updateMask(%q) error = %v, want id %q", tt.paths, err, tt.wantID)
			}

			if err != nil && errors.Code(err) != codes.InvalidArgument {
				t.Errorf("updateMask(%q) code = %v, want %v", tt.paths, errors.Code(err), codes.InvalidArgument)
			}

			if !slices.Equal(got, tt.want) {
				t.Errorf("updateMask(%q) = %q, want %q", tt.paths, got, tt.want)
			}
		})
	}
}
