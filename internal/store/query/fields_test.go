package query

import (
	"slices"
	"testing"

	"google.golang.org/grpc/codes"

	"github.com/webitel/webitel-go-kit/pkg/errors"
)

func TestSelectFields(t *testing.T) {
	allow := map[string]struct{}{"id": {}, "name": {}, "created_at": {}}

	tests := []struct {
		name      string
		requested []string
		identity  []string
		want      []string
		wantCode  codes.Code
	}{
		{name: "empty request leaves defaults to the caller"},
		{name: "blanks are empty", requested: []string{"", "  "}},
		{name: "one per element", requested: []string{"id", "name"}, want: []string{"id", "name"}},
		{name: "comma and space packed", requested: []string{"id, name created_at"}, want: []string{"id", "name", "created_at"}},
		{name: "lowercased", requested: []string{"ID", "Name"}, want: []string{"id", "name"}},
		{name: "duplicates dropped", requested: []string{"name", "name", "id"}, want: []string{"name", "id"}},
		{name: "identity appended", requested: []string{"name"}, identity: []string{"id"}, want: []string{"name", "id"}},
		{name: "identity already selected", requested: []string{"id", "name"}, identity: []string{"id"}, want: []string{"id", "name"}},
		{name: "unknown rejected", requested: []string{"name,title"}, wantCode: codes.InvalidArgument},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := SelectFields(tt.requested, allow, tt.identity)
			if code := errors.Code(err); code != tt.wantCode {
				t.Fatalf("SelectFields() code = %v, want %v (%v)", code, tt.wantCode, err)
			}

			if !slices.Equal(got, tt.want) {
				t.Fatalf("SelectFields() = %#v, want %#v", got, tt.want)
			}
		})
	}
}
