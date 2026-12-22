package aiprovider

import (
	"sync"
	"time"
)

// PCMDuration is the duration of 16-bit mono little-endian PCM. Zero rateHz or
// non-positive byteLen yields 0.
func PCMDuration(byteLen int64, rateHz uint32) time.Duration {
	if byteLen <= 0 || rateHz == 0 {
		return 0
	}

	perSecond := 2 * int64(rateHz)

	// Whole seconds apart from the rest, so a long session cannot overflow.
	return time.Duration(byteLen/perSecond)*time.Second +
		time.Duration(byteLen%perSecond)*time.Second/time.Duration(perSecond)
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

// NewMediaMeter starts the session clock. Zero rates make that side always 0.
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

// Snapshot returns the audio durations and the session time since NewMediaMeter.
func (m *MediaMeter) Snapshot() (audioIn, audioOut, session time.Duration) {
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

	return PCMDuration(inBytes, inRate),
		PCMDuration(outBytes, outRate),
		time.Since(opened)
}
