package gcp

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestCredentialRejectsAccount(t *testing.T) {
	t.Parallel()

	tests := map[string]func(*ServiceAccount){
		"no email": func(s *ServiceAccount) { s.ClientEmail = "" },
		"no key":   func(s *ServiceAccount) { s.PrivateKey = "" },
		"bad key":  func(s *ServiceAccount) { s.PrivateKey = "not-a-key" },
	}

	for name, change := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			g := &google{}

			_, _, err := New(WithTransport(g)).Credential(context.Background(), uuid.New(), version, account(t, change))
			if !errors.Is(err, aiprovider.ErrAuthFailed) {
				t.Fatalf("error = %v, want ErrAuthFailed", err)
			}

			if g.calls() != 0 {
				t.Errorf("token requests = %d, want 0", g.calls())
			}

			if strings.Contains(fmt.Sprintf("%+v %v", err, errors.Unwrap(err)), "PRIVATE KEY") {
				t.Error("error quotes the private key")
			}
		})
	}
}

func TestServiceAccountHidesPrivateKey(t *testing.T) {
	t.Parallel()

	sa := account(t, nil)

	for _, verb := range []string{"%v", "%+v", "%#v", "%s"} {
		if strings.Contains(fmt.Sprintf(verb, sa), "PRIVATE KEY") {
			t.Errorf("%s prints the private key", verb)
		}
	}

	raw, err := json.Marshal(sa)
	if err != nil {
		t.Fatalf("Marshal: %v", err)
	}

	if strings.Contains(string(raw), "PRIVATE KEY") {
		t.Error("JSON holds the private key")
	}

	var buf strings.Builder

	slog.New(slog.NewTextHandler(&buf, nil)).Info("account", "key", sa.PrivateKey)

	if strings.Contains(buf.String(), "PRIVATE KEY") {
		t.Error("log line holds the private key")
	}
}

func TestCredentialMapsTokenFailures(t *testing.T) {
	t.Parallel()

	tests := map[string]struct {
		g    *google
		want error
	}{
		"invalid grant": {&google{status: http.StatusBadRequest}, aiprovider.ErrAuthFailed},
		"forbidden":     {&google{status: http.StatusForbidden}, aiprovider.ErrAuthFailed},
		"throttled":     {&google{status: http.StatusTooManyRequests}, aiprovider.ErrQuotaExceeded},
		"server error":  {&google{status: http.StatusInternalServerError}, aiprovider.ErrFailed},
		"redirect":      {&google{status: http.StatusTemporaryRedirect}, aiprovider.ErrFailed},
		"timeout":       {&google{err: context.DeadlineExceeded}, aiprovider.ErrTimeout},
	}

	for name, tt := range tests {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			s := New(WithTransport(tt.g))

			_, _, err := s.Credential(context.Background(), uuid.New(), version, account(t, nil))
			if !errors.Is(err, tt.want) {
				t.Errorf("error = %v, want %v", err, tt.want)
			}
		})
	}
}

func TestFailedRequestIsShared(t *testing.T) {
	t.Parallel()

	g := &google{status: http.StatusBadRequest, delay: 50 * time.Millisecond}
	s := New(WithTransport(g))
	id, sa := uuid.New(), account(t, nil)

	var wg sync.WaitGroup

	for range 50 {
		wg.Go(func() {
			_, _, err := s.Credential(context.Background(), id, version, sa)
			if !errors.Is(err, aiprovider.ErrAuthFailed) {
				t.Errorf("error = %v, want ErrAuthFailed", err)
			}
		})
	}

	wg.Wait()

	if g.calls() != 1 {
		t.Errorf("token requests = %d, want 1", g.calls())
	}
}

func TestFailedRequestExpires(t *testing.T) {
	t.Parallel()

	g := &google{status: http.StatusInternalServerError}
	s := New(WithTransport(g))
	now := version
	s.now = func() time.Time { return now }

	id, sa := uuid.New(), account(t, nil)
	get := func() error {
		_, _, err := s.Credential(context.Background(), id, version, sa)

		return err
	}

	if get() == nil {
		t.Fatal("Credential succeeded on a server error")
	}

	g.status = http.StatusOK
	now = now.Add(errorTTL - time.Second)

	if !errors.Is(get(), aiprovider.ErrFailed) || g.calls() != 1 {
		t.Errorf("failure was not remembered, requests = %d", g.calls())
	}

	now = now.Add(2 * time.Second)

	if err := get(); err != nil || g.calls() != 2 {
		t.Errorf("after errorTTL: error = %v, requests = %d", err, g.calls())
	}
}

func TestCancelledRequestIsNotRemembered(t *testing.T) {
	t.Parallel()

	g := &google{}
	s := New(WithTransport(g))
	id, sa := uuid.New(), account(t, nil)

	ctx, cancel := context.WithCancel(context.Background())
	cancel()

	if _, _, err := s.Credential(ctx, id, version, sa); err == nil {
		t.Fatal("Credential succeeded on a canceled context")
	}

	if _, _, err := s.Credential(context.Background(), id, version, sa); err != nil {
		t.Errorf("Credential after a canceled call: %v", err)
	}
}
