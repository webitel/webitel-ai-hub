package main

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/signal"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/urfave/cli/v2"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

func geminiLive(c *cli.Context) error {
	cfg, err := callConfigFromCLI(c)
	if err != nil {
		return err
	}

	d, err := newDemoHub(nil)
	if err != nil {
		return err
	}

	ctx, stop := signal.NotifyContext(c.Context, os.Interrupt, syscall.SIGTERM)
	defer stop()

	tools := !c.Bool("no-tools")

	inner, err := d.openGeminiLive(
		ctx,
		cfg,
		c.String("instructions"),
		c.String("start"),
		c.String("modality"),
		uint32(c.Uint("in-rate")),
		uint32(c.Uint("out-rate")),
		tools,
	)
	if err != nil {
		return err
	}

	var session aiprovider.RealtimeSession = inner
	if tools {
		session = d.attachLive(ctx, inner, func(name, detail string) {
			if detail == "" {
				fmt.Fprintf(os.Stdout, "[tool_pending] %s\n", name)

				return
			}

			fmt.Fprintf(os.Stdout, "[tool_pending] %s — %s\n", name, detail)
		})
	}

	defer func() {
		_ = session.Close()
	}()

	return runLiveSession(ctx, c, session)
}

func runLiveSession(ctx context.Context, c *cli.Context, session aiprovider.RealtimeSession) error {
	var pcmOut *os.File

	if path := c.String("pcm-out"); path != "" {
		var err error

		pcmOut, err = os.Create(path)
		if err != nil {
			return err
		}

		defer pcmOut.Close()
	}

	var (
		audioMu    sync.Mutex
		audioBuf   []byte
		sessionErr error
		usage      aiprovider.RealtimeUsage // written by the event goroutine, read after wg.Wait
		errOnce    sync.Once
		turnDone   = make(chan struct{}, 1)
	)

	setErr := func(e error) {
		if e == nil {
			return
		}

		errOnce.Do(func() { sessionErr = e })
	}

	signalTurn := func() {
		select {
		case turnDone <- struct{}{}:
		default:
		}
	}

	var wg sync.WaitGroup

	wg.Add(1)

	go func() {
		defer wg.Done()

		for {
			ev, err := session.Recv(ctx)
			if errors.Is(err, io.EOF) {
				return
			}

			if err != nil {
				fmt.Fprintf(os.Stderr, "[error] %v\n", err)
				setErr(fmt.Errorf("realtime: %s", formatDemoErr(err)))
				signalTurn()

				return
			}

			switch ev.Type {
			case aiprovider.EventAudioOut:
				fmt.Fprintf(os.Stderr, "<%s %d bytes>\n", eventLabel(ev.Type), len(ev.Audio))

				if pcmOut != nil && len(ev.Audio) > 0 {
					if _, err := pcmOut.Write(ev.Audio); err != nil {
						setErr(err)
					}
				}

				audioMu.Lock()

				audioBuf = append(audioBuf, ev.Audio...)

				audioMu.Unlock()
			case aiprovider.EventTranscriptPartial, aiprovider.EventTranscriptFinal:
				fmt.Fprintf(os.Stdout, "[%s %s] %s\n", eventLabel(ev.Type), ev.Role, ev.Text)
			case aiprovider.EventToolCall:
				if ev.ToolCall != nil {
					fmt.Fprintf(os.Stdout, "[%s] id=%s name=%s args=%s\n",
						eventLabel(ev.Type), ev.ToolCall.ID, ev.ToolCall.Name, string(ev.ToolCall.Args))
				}
			case aiprovider.EventTurnComplete:
				fmt.Fprintf(os.Stderr, "<%s>\n", eventLabel(ev.Type))
				signalTurn()
			case aiprovider.EventInterrupted:
				fmt.Fprintf(os.Stderr, "<%s>\n", eventLabel(ev.Type))
			case aiprovider.EventUsage:
				if u, ok := realtimeUsageOf(ev); ok {
					usage = addRealtimeUsage(usage, u)

					fmt.Fprintf(os.Stdout, "[usage] %s\n", formatUsageLine(u, usage))
				}
			case aiprovider.EventUnspecified:
				fmt.Fprintf(os.Stderr, "<%s>\n", eventLabel(ev.Type))
			}
		}
	}()

	if pcmIn := c.String("pcm-in"); pcmIn != "" {
		fmt.Fprintf(os.Stderr, "streaming pcm-in %s …\n", pcmIn)

		if err := streamPCMFile(pcmIn, func(frame []byte) error {
			return session.SendAudio(ctx, frame)
		}); err != nil {
			setErr(err)
		}
	}

	useREPL := !c.Bool("no-repl") && !stdinIsPipe()
	switch {
	case useREPL:
		fmt.Fprintln(os.Stderr, "live REPL: type a line and Enter; empty line or Ctrl-C to hang up")

		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			line := strings.TrimSpace(scanner.Text())
			if line == "" {
				break
			}

			if err := session.SendText(ctx, line); err != nil {
				setErr(err)

				break
			}

			waitTurn(ctx, turnDone, 45*time.Second)
		}

		if err := scanner.Err(); err != nil {
			setErr(err)
		}
	case c.String("start") == "" && c.String("pcm-in") == "":
		if err := session.SendText(ctx, "Say hello in one short sentence."); err != nil {
			setErr(err)
		} else {
			waitTurn(ctx, turnDone, 45*time.Second)
		}
	default:
		waitTurn(ctx, turnDone, 45*time.Second)
	}

	_ = session.Close()

	wg.Wait()

	audioMu.Lock()

	outAudio := audioBuf

	audioMu.Unlock()

	wavPath := c.String("wav-out")
	if wavPath == "" && c.Bool("play") {
		tmp, err := os.CreateTemp("", "provider-demo-*.wav")
		if err != nil {
			return err
		}

		wavPath = tmp.Name()
		_ = tmp.Close()

		defer os.Remove(wavPath)
	}

	if err := writeWAV(wavPath, outAudio, uint32(c.Uint("out-rate"))); err != nil {
		return err
	}

	if c.Bool("play") {
		if err := playWAV(wavPath); err != nil {
			fmt.Fprintf(os.Stderr, "play: %v\n", err)
		}
	}

	printRealtimeUsage(os.Stdout, usage)

	return sessionErr
}

func waitTurn(ctx context.Context, turnDone <-chan struct{}, timeout time.Duration) {
	timer := time.NewTimer(timeout)
	defer timer.Stop()

	select {
	case <-turnDone:
	case <-ctx.Done():
	case <-timer.C:
		fmt.Fprintln(os.Stderr, "turn wait timed out")
	}
}

func stdinIsPipe() bool {
	info, err := os.Stdin.Stat()
	if err != nil {
		return true
	}

	return info.Mode()&os.ModeCharDevice == 0
}

func mergeOptionsJSON(base []byte, raw string) ([]byte, error) {
	root := make(map[string]any)
	if len(base) > 0 {
		if err := json.Unmarshal(base, &root); err != nil {
			return nil, err
		}
	}

	extra := make(map[string]any)
	if err := json.Unmarshal([]byte(raw), &extra); err != nil {
		return nil, fmt.Errorf("options: %w", err)
	}

	for k, v := range extra {
		if k != "gemini" {
			root[k] = v

			continue
		}

		baseSec, baseOK := root["gemini"].(map[string]any)

		extraSec, extraOK := v.(map[string]any)
		if !baseOK || !extraOK || baseSec == nil || extraSec == nil {
			root["gemini"] = v

			continue
		}

		for sk, sv := range extraSec {
			baseSec[sk] = sv
		}

		root["gemini"] = baseSec
	}

	return json.Marshal(root)
}
