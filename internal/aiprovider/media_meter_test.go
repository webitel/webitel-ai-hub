package aiprovider_test

import (
	"testing"
	"time"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestPCMDuration(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		byteLen int64
		rateHz  uint32
		want    time.Duration
	}{
		{name: "one_second_16k", byteLen: 16000 * 2, rateHz: 16000, want: time.Second},
		{name: "half_second_24k", byteLen: 24000, rateHz: 24000, want: 500 * time.Millisecond},
		{name: "zero_rate", byteLen: 100, rateHz: 0, want: 0},
		{name: "zero_bytes", byteLen: 0, rateHz: 16000, want: 0},
		{name: "negative_bytes", byteLen: -2, rateHz: 16000, want: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := aiprovider.PCMDuration(tt.byteLen, tt.rateHz); got != tt.want {
				t.Fatalf("PCMDuration(%d, %d) = %v, want %v", tt.byteLen, tt.rateHz, got, tt.want)
			}
		})
	}
}

func TestMediaMeter_accumulatesAndSession(t *testing.T) {
	t.Parallel()

	m := aiprovider.NewMediaMeter(16000, 24000)
	m.AddIn(make([]byte, 32000))  // 1s @ 16 kHz
	m.AddOut(make([]byte, 48000)) // 1s @ 24 kHz
	time.Sleep(20 * time.Millisecond)

	in, out, session := m.Snapshot()
	if in != time.Second {
		t.Fatalf("AudioIn = %v, want 1s", in)
	}

	if out != time.Second {
		t.Fatalf("AudioOut = %v, want 1s", out)
	}

	if session < 15*time.Millisecond {
		t.Fatalf("Session = %v, want >= 15ms", session)
	}
}
