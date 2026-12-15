package aiprovider

import (
	"sync"
	"time"
)

// PCMDurationMs is the duration of 16-bit mono little-endian PCM in milliseconds.
// Zero rateHz or non-positive byteLen yields 0.
func PCMDurationMs(byteLen int64, rateHz uint32) int64 {
	if byteLen <= 0 || rateHz == 0 {
		return 0
	}

	return byteLen * 1000 / (2 * int64(rateHz))
}

// MediaMeter accumulates adapter-measured realtime/TTS/STT audio durations and
// session wall time. Vendors that omit seconds (Gemini Live, OpenAI Realtime)
// share this; each adapter calls AddIn/AddOut and reads Snapshot into Usage.
type MediaMeter struct {
	mu       sync.Mutex
	inRate   uint32
	outRate  uint32
	inBytes  int64
	outBytes int64
	opened   time.Time
}

// NewMediaMeter starts the session clock. Zero rates make that side always 0 ms.
func NewMediaMeter(inRateHz, outRateHz uint32) *MediaMeter {
	return &MediaMeter{
		inRate:  inRateHz,
		outRate: outRateHz,
		opened:  time.Now(),
	}
}

// AddIn counts a successfully sent input PCM frame.
func (m *MediaMeter) AddIn(pcm []byte) {
	if m == nil || len(pcm) == 0 {
		return
	}

	m.mu.Lock()
	m.inBytes += int64(len(pcm))
	m.mu.Unlock()
}

// AddOut counts a received output PCM frame.
func (m *MediaMeter) AddOut(pcm []byte) {
	if m == nil || len(pcm) == 0 {
		return
	}

	m.mu.Lock()
	m.outBytes += int64(len(pcm))
	m.mu.Unlock()
}

// Snapshot returns AudioInMs, AudioOutMs, and SessionMs since NewMediaMeter.
func (m *MediaMeter) Snapshot() (audioInMs, audioOutMs, sessionMs int64) {
	if m == nil {
		return 0, 0, 0
	}

	m.mu.Lock()
	inBytes := m.inBytes
	outBytes := m.outBytes
	inRate := m.inRate
	outRate := m.outRate
	opened := m.opened
	m.mu.Unlock()

	return PCMDurationMs(inBytes, inRate),
		PCMDurationMs(outBytes, outRate),
		time.Since(opened).Milliseconds()
}
