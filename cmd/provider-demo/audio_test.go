package main

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWriteWAV(t *testing.T) {
	t.Parallel()

	dir := t.TempDir()
	path := filepath.Join(dir, "out.wav")
	pcm := []byte{0x00, 0x01, 0x02, 0x03}

	if err := writeWAV(path, pcm, 24000); err != nil {
		t.Fatal(err)
	}

	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}

	if len(raw) != 44+len(pcm) {
		t.Fatalf("len=%d", len(raw))
	}

	if string(raw[0:4]) != "RIFF" || string(raw[8:12]) != "WAVE" {
		t.Fatalf("bad header %q", raw[:12])
	}
}
