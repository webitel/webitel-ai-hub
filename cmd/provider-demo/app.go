package main

import (
	"github.com/urfave/cli/v2"
)

func run(args []string) error {
	app := &cli.App{
		Name:  "provider-demo",
		Usage: "smoke-test Gemini and Cohere through internal/aiprovider",
		Commands: []*cli.Command{
			uiCommand(),
			geminiCommand(),
			cohereCommand(),
		},
	}

	return app.Run(args)
}

func geminiCommand() *cli.Command {
	return &cli.Command{
		Name:  "gemini",
		Usage: "Gemini: chat, embed, live (consumer or enterprise/Vertex tier)",
		Subcommands: []*cli.Command{
			{
				Name:      "chat",
				Usage:     "LLM Generate (or Stream with --stream)",
				ArgsUsage: "[prompt]",
				Flags: withTier([]cli.Flag{
					&cli.StringFlag{Name: "key", EnvVars: []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}, Usage: "API key"},
					&cli.StringFlag{Name: "model", Value: "gemini-2.5-flash", Usage: "effective model id"},
					&cli.StringFlag{Name: "base-url", Usage: "optional HTTPS origin override"},
					&cli.StringFlag{Name: "instructions", Usage: "system instruction (default: weather assistant when tools on)"},
					&cli.StringFlag{Name: "options", Usage: "raw JSON for Endpoint.ProviderOptions"},
					&cli.BoolFlag{Name: "no-tools", Usage: "disable host demo tools (get_weather, end_call)"},
					&cli.BoolFlag{Name: "stream", Usage: "use LLMClient.Stream and print deltas as they arrive"},
				}),
				Action: chatAction("gemini"),
			},
			{
				Name:      "embed",
				Usage:     "unary Embed",
				ArgsUsage: "[text...]",
				Flags: withTier([]cli.Flag{
					&cli.StringFlag{Name: "key", EnvVars: []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}, Usage: "API key"},
					&cli.StringFlag{Name: "model", Value: "gemini-embedding-001", Usage: "effective model id"},
					&cli.StringFlag{Name: "base-url", Usage: "optional HTTPS origin override"},
					&cli.StringFlag{Name: "input-type", Value: "document", Usage: "query|document|classification|clustering"},
					&cli.StringFlag{Name: "options", Usage: "raw JSON for Endpoint.ProviderOptions"},
				}),
				Action: embedAction("gemini"),
			},
			{
				Name:  "live",
				Usage: "RealtimeClient.Open — text REPL and/or PCM in/out (no browser)",
				Flags: withTier([]cli.Flag{
					&cli.StringFlag{Name: "key", EnvVars: []string{"GEMINI_API_KEY", "GOOGLE_API_KEY"}, Usage: "API key"},
					&cli.StringFlag{
						Name:  "model",
						Value: "gemini-2.5-flash-native-audio-preview-12-2025",
						Usage: "Live API model id",
					},
					&cli.StringFlag{Name: "base-url", Usage: "optional HTTPS origin override (wss derived)"},
					&cli.StringFlag{Name: "instructions", Usage: "system instruction (default: weather assistant when tools on)"},
					&cli.StringFlag{Name: "start", Usage: "optional StartMessage sent after handshake"},
					&cli.UintFlag{Name: "in-rate", Value: 16000, Usage: "input PCM sample rate Hz"},
					&cli.UintFlag{Name: "out-rate", Value: 24000, Usage: "expected output PCM sample rate Hz (for WAV)"},
					&cli.StringFlag{Name: "pcm-in", Usage: "raw s16le mono PCM file to stream as audio input"},
					&cli.StringFlag{Name: "pcm-out", Usage: "write raw s16le mono PCM from EventAudioOut"},
					&cli.StringFlag{Name: "wav-out", Usage: "write WAV (s16le mono) from EventAudioOut"},
					&cli.BoolFlag{Name: "play", Usage: "after Close, play --wav-out with afplay/ffplay if present"},
					&cli.StringFlag{
						Name:  "modality",
						Value: "AUDIO",
						Usage: "response modality AUDIO or TEXT (sets gemini.responseModalities)",
					},
					&cli.StringFlag{Name: "options", Usage: "raw JSON for Endpoint.ProviderOptions (merged after modality)"},
					&cli.BoolFlag{Name: "no-repl", Usage: "do not read stdin lines as SendText"},
					&cli.BoolFlag{Name: "no-tools", Usage: "disable host demo tools (get_weather, end_call)"},
				}),
				Action: geminiLive,
			},
		},
	}
}

func cohereCommand() *cli.Command {
	return &cli.Command{
		Name:  "cohere",
		Usage: "Cohere: chat, embed, rerank, transcribe",
		Subcommands: []*cli.Command{
			{
				Name:      "chat",
				Usage:     "LLM Generate (or Stream with --stream)",
				ArgsUsage: "[prompt]",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "key", EnvVars: []string{"COHERE_API_KEY"}, Usage: "API key"},
					&cli.StringFlag{Name: "model", Value: "command-a-03-2025", Usage: "effective model id"},
					&cli.StringFlag{Name: "base-url", Usage: "optional HTTPS origin override"},
					&cli.StringFlag{Name: "instructions", Usage: "system / preamble (default: weather assistant when tools on)"},
					&cli.StringFlag{Name: "options", Usage: "raw JSON for Endpoint.ProviderOptions"},
					&cli.BoolFlag{Name: "no-tools", Usage: "disable host demo tools (get_weather, end_call)"},
					&cli.BoolFlag{Name: "stream", Usage: "use LLMClient.Stream and print deltas as they arrive"},
				},
				Action: chatAction("cohere"),
			},
			{
				Name:      "embed",
				Usage:     "unary Embed",
				ArgsUsage: "[text...]",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "key", EnvVars: []string{"COHERE_API_KEY"}, Usage: "API key"},
					&cli.StringFlag{Name: "model", Value: "embed-v4.0", Usage: "effective model id"},
					&cli.StringFlag{Name: "base-url", Usage: "optional HTTPS origin override"},
					&cli.StringFlag{Name: "input-type", Value: "document", Usage: "query|document|classification|clustering"},
					&cli.StringFlag{Name: "options", Usage: "raw JSON for Endpoint.ProviderOptions"},
				},
				Action: embedAction("cohere"),
			},
			{
				Name:  "rerank",
				Usage: "unary Rerank",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "key", EnvVars: []string{"COHERE_API_KEY"}, Usage: "API key"},
					&cli.StringFlag{Name: "model", Value: "rerank-v4.0-pro", Usage: "effective model id"},
					&cli.StringFlag{Name: "base-url", Usage: "optional HTTPS origin override"},
					&cli.StringFlag{Name: "query", Required: true, Usage: "rerank query"},
					&cli.StringSliceFlag{Name: "doc", Required: true, Usage: "document text (repeatable)"},
					&cli.StringFlag{Name: "options", Usage: "raw JSON for Endpoint.ProviderOptions"},
				},
				Action: cohereRerank,
			},
			{
				Name:  "transcribe",
				Usage: "unary Transcribe (audio file upload)",
				Flags: []cli.Flag{
					&cli.StringFlag{Name: "key", EnvVars: []string{"COHERE_API_KEY"}, Usage: "API key"},
					&cli.StringFlag{Name: "model", Value: "cohere-transcribe-03-2026", Usage: "effective model id"},
					&cli.StringFlag{Name: "base-url", Usage: "optional HTTPS origin override"},
					&cli.StringFlag{Name: "file", Required: true, Usage: "audio file to transcribe"},
					&cli.StringFlag{Name: "mime", Usage: "audio MIME type (default: from the file extension)"},
					&cli.StringFlag{Name: "language", Required: true, Usage: "language code (required; Cohere cannot detect it): en, fr, de, es, pt, it, nl, pl, el, ar, ko, ja, vi, zh"},
					&cli.StringFlag{Name: "options", Usage: "raw JSON for Endpoint.ProviderOptions"},
				},
				Action: cohereTranscribe,
			},
		},
	}
}

// withTier adds the enterprise-tier flags. Enterprise sends --key as a bearer
// token, for example: --key "$(gcloud auth print-access-token)".
func withTier(flags []cli.Flag) []cli.Flag {
	return append(flags,
		&cli.StringFlag{Name: "tier", Value: "consumer", Usage: "consumer|enterprise (enterprise = Vertex AI, key is a bearer token)"},
		&cli.StringFlag{Name: "region", Usage: "Vertex region, enterprise only (for example europe-west4)"},
		&cli.StringFlag{Name: "project", Usage: "Vertex project id, enterprise only"},
	)
}
