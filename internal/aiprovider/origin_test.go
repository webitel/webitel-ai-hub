package aiprovider_test

import (
	"testing"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestParseHTTPSOrigin(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		raw     string
		want    string
		wantErr bool
	}{
		{name: "host", raw: "https://api.example.com", want: "https://api.example.com"},
		{name: "path slash trimmed", raw: "https://api.example.com/v1/", want: "https://api.example.com/v1"},
		{name: "empty", raw: "  ", wantErr: true},
		{name: "http", raw: "http://api.example.com", wantErr: true},
		{name: "userinfo", raw: "https://user:pass@api.example.com", wantErr: true},
		{name: "query", raw: "https://api.example.com?key=secret", wantErr: true},
		{name: "fragment", raw: "https://api.example.com#x", wantErr: true},
		{name: "no host", raw: "https://", wantErr: true},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			got, err := aiprovider.ParseHTTPSOrigin(tt.raw)
			if tt.wantErr {
				if err == nil {
					t.Errorf("ParseHTTPSOrigin(%q) err = nil, want error", tt.raw)
				}

				return
			}

			if err != nil {
				t.Errorf("ParseHTTPSOrigin(%q) err = %v", tt.raw, err)
			}

			if got != tt.want {
				t.Errorf("ParseHTTPSOrigin(%q) = %q, want %q", tt.raw, got, tt.want)
			}
		})
	}
}
