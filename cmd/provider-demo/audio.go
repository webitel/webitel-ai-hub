package main

import (
	"encoding/binary"
	"fmt"
	"io"
	"mime"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

const pcmChunkBytes = 3200 // 100 ms of s16le mono @ 16 kHz

func writeWAV(path string, pcm []byte, sampleRate uint32) error {
	if path == "" {
		return nil
	}

	f, err := os.Create(path)
	if err != nil {
		return err
	}
	defer f.Close()

	const (
		channels   = 1
		bits       = 16
		headerSize = 44
	)

	byteRate := sampleRate * uint32(channels) * bits / 8
	blockAlign := uint16(channels * int(bits) / 8)
	dataLen := uint32(len(pcm))

	header := make([]byte, headerSize)
	copy(header[0:4], "RIFF")
	binary.LittleEndian.PutUint32(header[4:8], 36+dataLen)
	copy(header[8:12], "WAVE")
	copy(header[12:16], "fmt ")
	binary.LittleEndian.PutUint32(header[16:20], 16)
	binary.LittleEndian.PutUint16(header[20:22], 1)
	binary.LittleEndian.PutUint16(header[22:24], uint16(channels))
	binary.LittleEndian.PutUint32(header[24:28], sampleRate)
	binary.LittleEndian.PutUint32(header[28:32], byteRate)
	binary.LittleEndian.PutUint16(header[32:34], blockAlign)
	binary.LittleEndian.PutUint16(header[34:36], uint16(bits))
	copy(header[36:40], "data")
	binary.LittleEndian.PutUint32(header[40:44], dataLen)

	if _, err := f.Write(header); err != nil {
		return err
	}

	_, err = f.Write(pcm)

	return err
}

func streamPCMFile(path string, send func([]byte) error) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	buf := make([]byte, pcmChunkBytes)
	for {
		n, readErr := f.Read(buf)
		if n > 0 {
			chunk := make([]byte, n)
			copy(chunk, buf[:n])

			if err := send(chunk); err != nil {
				return err
			}
		}

		if readErr == io.EOF {
			return nil
		}

		if readErr != nil {
			return readErr
		}
	}
}

func playWAV(path string) error {
	if path == "" {
		return nil
	}

	if _, err := os.Stat(path); err != nil {
		return err
	}

	if bin, err := exec.LookPath("afplay"); err == nil {
		cmd := exec.Command(bin, path)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr

		return cmd.Run()
	}

	if bin, err := exec.LookPath("ffplay"); err == nil {
		cmd := exec.Command(bin, "-nodisp", "-autoexit", path)
		cmd.Stdout = os.Stdout
		cmd.Stderr = os.Stderr

		return cmd.Run()
	}

	return fmt.Errorf("neither afplay nor ffplay found to play %s", filepath.Base(path))
}

// audioExtMIME covers the formats people upload; the system MIME table is not
// reliable for audio and differs per OS.
var audioExtMIME = map[string]string{
	".wav": "audio/wav", ".mp3": "audio/mpeg", ".m4a": "audio/mp4", ".aac": "audio/aac",
	".flac": "audio/flac", ".ogg": "audio/ogg", ".oga": "audio/ogg", ".opus": "audio/ogg",
	".webm": "audio/webm",
}

// bareAudioMIME returns a bare audio/* type for an upload: the declared type
// without parameters (browsers add codecs=...) when it is audio, otherwise the
// type implied by the file extension, otherwise whatever was declared so the
// port reports it.
func bareAudioMIME(declared, filename string) string {
	bare, _, _ := mime.ParseMediaType(declared)
	if strings.HasPrefix(bare, "audio/") {
		return bare
	}

	if byExt, ok := audioExtMIME[strings.ToLower(filepath.Ext(filename))]; ok {
		return byExt
	}

	return bare
}
