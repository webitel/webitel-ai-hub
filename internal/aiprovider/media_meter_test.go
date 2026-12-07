package aiprovider_test

import (
	"testing"
	"time"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func TestPCMDurationMs(t *testing.T) {
	t.Parallel()

	tests := []struct {
		name    string
		byteLen int64
		rateHz  uint32
		want    int64
	}{
		{name: "one_second_16k", byteLen: 16000 * 2, rateHz: 16000, want: 1000},
		{name: "half_second_24k", byteLen: 24000, rateHz: 24000, want: 500},
		{name: "zero_rate", byteLen: 100, rateHz: 0, want: 0},
		{name: "zero_bytes", byteLen: 0, rateHz: 16000, want: 0},
		{name: "negative_bytes", byteLen: -2, rateHz: 16000, want: 0},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			t.Parallel()

			if got := aiprovider.PCMDurationMs(tt.byteLen, tt.rateHz); got != tt.want {
				t.Fatalf("PCMDurationMs(%d, %d) = %d, want %d", tt.byteLen, tt.rateHz, got, tt.want)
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

	inMs, outMs, sessionMs := m.Snapshot()
	if inMs != 1000 {
		t.Fatalf("AudioInMs = %d, want 1000", inMs)
	}

	if outMs != 1000 {
		t.Fatalf("AudioOutMs = %d, want 1000", outMs)
	}

	if sessionMs < 15 {
		t.Fatalf("SessionMs = %d, want >= 15", sessionMs)
	}
}
