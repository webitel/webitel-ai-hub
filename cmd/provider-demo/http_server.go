package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"net"
	"net/http"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/urfave/cli/v2"
	sdktrace "go.opentelemetry.io/otel/sdk/trace"
	"go.opentelemetry.io/otel/trace"
)

type demoServer struct {
	keys map[string]string // API key by provider name; absent or empty is missing
	d    *demoHub
	mux  *http.ServeMux

	// traceURL is where a trace is read: the tracing backend's address of a
	// trace, to which the trace ID is appended. Empty when nothing is traced.
	traceURL string
}

func uiCommand() *cli.Command {
	return &cli.Command{
		Name:  "ui",
		Usage: "local browser UI for all Gemini/Cohere demo cases (mic for live)",
		Flags: append([]cli.Flag{
			&cli.StringFlag{Name: "listen", Value: "127.0.0.1:8099", Usage: "HTTP listen address (localhost only)"},
			&cli.StringFlag{
				Name:    "trace-url",
				EnvVars: []string{"PROVIDER_DEMO_TRACE_URL"},
				Usage:   "where the UI opens a trace; the trace ID is appended (default: local Aspire dashboard)",
			},
		}, keyFlags()...),
		Action: runUI,
	}
}

func runUI(c *cli.Context) error {
	listen := strings.TrimSpace(c.String("listen"))
	if !isLocalHost(listen) {
		return fmt.Errorf("listen must be localhost/127.0.0.1, got %q", listen)
	}

	ctx, stop := signal.NotifyContext(c.Context, os.Interrupt, syscall.SIGTERM)
	defer stop()

	// A nil provider traces nothing; keep it an untyped nil so the hub sees none.
	var tracer trace.TracerProvider

	tp, endpoint, err := tracingFromEnv(ctx)
	if err != nil {
		return err
	}

	if tp != nil {
		tracer = tp

		defer shutdownTracing(tp)

		fmt.Fprintf(c.App.Writer, "tracing to %s (Aspire UI: http://localhost:18888)\n", endpoint)
	} else {
		fmt.Fprintln(c.App.Writer, "tracing off (OTEL_SDK_DISABLED)")
	}

	srv, err := newDemoServer(tracer, keysFromFlags(c))
	if err != nil {
		return err
	}

	srv.traceURL = traceViewURL(tp != nil, c.String("trace-url"))

	fmt.Fprintf(c.App.Writer, "provider-demo UI on http://%s\n", listen)
	for _, p := range demoProviderTable() {
		fmt.Fprintf(c.App.Writer, "%s key: %s\n", p.name, present(srv.keys[p.name]))
	}

	httpSrv := &http.Server{
		Addr:              listen,
		Handler:           srv.mux,
		ReadHeaderTimeout: 10 * time.Second,
	}

	ln, err := net.Listen("tcp", listen)
	if err != nil {
		return err
	}

	go func() {
		<-ctx.Done()

		down, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
		defer cancel()

		_ = httpSrv.Shutdown(down)
	}()

	if err := httpSrv.Serve(ln); !errors.Is(err, http.ErrServerClosed) {
		return err
	}

	return nil
}

// shutdownTimeout bounds how long the demo waits to stop its server and to flush
// spans; a dead collector must not hold the exit.
const shutdownTimeout = 5 * time.Second

func shutdownTracing(tp *sdktrace.TracerProvider) {
	ctx, cancel := context.WithTimeout(context.Background(), shutdownTimeout)
	defer cancel()

	_ = tp.Shutdown(ctx)
}

// keyFlags are the API key flag of every provider, named after it and read from
// the variables the table lists.
func keyFlags() []cli.Flag {
	var flags []cli.Flag

	for _, p := range demoProviderTable() {
		flags = append(flags, &cli.StringFlag{
			Name: p.name + "-key", EnvVars: p.keyEnv, Usage: p.label() + " API key",
		})
	}

	return flags
}

// keysFromFlags reads the key of every provider from the command line.
func keysFromFlags(c *cli.Context) map[string]string {
	keys := make(map[string]string)

	for _, p := range demoProviderTable() {
		keys[p.name] = c.String(p.name + "-key")
	}

	return keys
}

func newDemoServer(tp trace.TracerProvider, keys map[string]string) (*demoServer, error) {
	d, err := newDemoHub(tp)
	if err != nil {
		return nil, err
	}

	return newDemoServerFor(d, keys), nil
}

func newDemoServerFor(d *demoHub, keys map[string]string) *demoServer {
	s := &demoServer{keys: make(map[string]string), d: d, mux: http.NewServeMux()}

	for name, key := range keys {
		s.keys[name] = strings.TrimSpace(key)
	}

	s.mux.HandleFunc("GET /api/status", s.handleStatus)
	s.mux.HandleFunc("GET /api/cases", s.handleCases)
	s.mux.HandleFunc("GET /api/hub/registry", s.localJSON(func() any {
		return map[string]any{"providers": describeRegistry(s.d.reg, s.d.providers)}
	}))
	s.mux.HandleFunc("GET /api/hub/sessions", s.localJSON(func() any {
		return map[string]any{"sessions": viewSessions(s.d.hub.Sessions())}
	}))
	s.mux.HandleFunc("GET /api/hub/ledger", s.localJSON(func() any {
		return map[string]any{"records": viewRecords(s.d.ledger.List())}
	}))
	s.mux.HandleFunc("POST /api/session/{id}/send", s.handleSessionSend)
	s.mux.HandleFunc("POST /api/session/{id}/tool-results", s.handleSessionToolResults)
	s.mux.HandleFunc("POST /api/session/{id}/close", s.handleSessionClose)
	s.mux.HandleFunc("POST /api/demo/tools", s.handleDemoTools)
	s.routeProviders()
	s.mux.HandleFunc("GET /api/gemini/live", s.handleGeminiLiveWS)
	s.mux.HandleFunc("POST /api/cohere/rerank", s.handleCohereRerank)
	s.mux.HandleFunc("POST /api/cohere/transcribe", s.handleCohereTranscribe)

	root, err := fs.Sub(uiFS, "ui")
	if err != nil {
		panic(err)
	}

	s.mux.HandleFunc("GET /{$}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		http.ServeFileFS(w, r, root, "index.html")
	})
	s.mux.Handle("GET /assets/", noStore(http.FileServer(http.FS(root))))

	return s
}

// localJSON serves what fn returns, to a local caller only.
func (s *demoServer) localJSON(fn func() any) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !allowLocalOrigin(r) {
			http.Error(w, "forbidden", http.StatusForbidden)

			return
		}

		writeJSON(w, http.StatusOK, fn())
	}
}

func noStore(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		next.ServeHTTP(w, r)
	})
}

func present(key string) string {
	if key == "" {
		return "missing"
	}

	return "set"
}

func (s *demoServer) handleStatus(w http.ResponseWriter, r *http.Request) {
	if !allowLocalOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)

		return
	}

	status := make(map[string]any)
	for _, p := range demoProviderTable() {
		status[p.name+"_key"] = s.keys[p.name] != ""
	}

	if s.traceURL != "" {
		status["trace_url"] = s.traceURL
	}

	writeJSON(w, http.StatusOK, status)
}

func (s *demoServer) handleCases(w http.ResponseWriter, r *http.Request) {
	if !allowLocalOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)

		return
	}

	writeJSON(w, http.StatusOK, map[string]any{"cases": demoCases()})
}

type chatBody struct {
	Model        string `json:"model"`
	BaseURL      string `json:"base_url"`
	Options      string `json:"options"`
	Instructions string `json:"instructions"`
	Prompt       string `json:"prompt"`
	// Tools defaults to true when omitted (JSON null/absent).
	Tools *bool `json:"tools"`
	// Stream uses LLMClient.Stream; the result reports the delta count.
	Stream bool `json:"stream"`
}

func chatToolsEnabled(body chatBody) bool {
	if body.Tools == nil {
		return true
	}

	return *body.Tools
}

type embedBody struct {
	Model     string   `json:"model"`
	BaseURL   string   `json:"base_url"`
	Options   string   `json:"options"`
	Inputs    []string `json:"inputs"`
	InputType string   `json:"input_type"`
}

type rerankBody struct {
	Model     string   `json:"model"`
	BaseURL   string   `json:"base_url"`
	Options   string   `json:"options"`
	Query     string   `json:"query"`
	Documents []string `json:"documents"`
}

// routeProviders serves chat, embed and sessions of every provider that has them.
func (s *demoServer) routeProviders() {
	for _, p := range demoProviderTable() {
		if p.chatModel != "" {
			s.mux.HandleFunc("POST /api/"+p.name+"/session", s.handleSessionOpen(p.name, s.keys[p.name], p.chatModel))
			s.mux.HandleFunc("POST /api/"+p.name+"/chat", s.handleChat(p))
		}

		if p.embedModel != "" {
			s.mux.HandleFunc("POST /api/"+p.name+"/embed", s.handleEmbed(p))
		}
	}
}

func (s *demoServer) handleChat(p demoProvider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		withJSON(w, r, s.keys[p.name], func(cfg callConfig, body chatBody) (any, error) {
			if cfg.Model == "" {
				cfg.Model = p.chatModel
			}

			return s.d.runChat(r.Context(), p.name, chatInput{
				Config:       cfg,
				Instructions: body.Instructions,
				Prompt:       body.Prompt,
				Tools:        chatToolsEnabled(body),
				Stream:       body.Stream,
			})
		})
	}
}

func (s *demoServer) handleEmbed(p demoProvider) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		withJSON(w, r, s.keys[p.name], func(cfg callConfig, body embedBody) (any, error) {
			if cfg.Model == "" {
				cfg.Model = p.embedModel
			}

			return s.d.runEmbed(r.Context(), p.name, embedInput{
				Config:    cfg,
				Inputs:    body.Inputs,
				InputType: body.InputType,
			})
		})
	}
}

func (s *demoServer) handleCohereRerank(w http.ResponseWriter, r *http.Request) {
	withJSON(w, r, s.keys["cohere"], func(cfg callConfig, body rerankBody) (any, error) {
		if cfg.Model == "" {
			cfg.Model = "rerank-v4.0-pro"
		}

		return s.d.runRerank(r.Context(), rerankInput{
			Config:    cfg,
			Query:     body.Query,
			Documents: body.Documents,
		})
	})
}

// maxUploadBytes bounds a demo transcription upload held in memory.
const maxUploadBytes = 32 << 20

func (s *demoServer) handleCohereTranscribe(w http.ResponseWriter, r *http.Request) {
	if !allowLocalOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)

		return
	}

	if s.keys["cohere"] == "" {
		http.Error(w, "api key missing on server", http.StatusServiceUnavailable)

		return
	}

	in, err := transcribeFromRequest(w, r, s.keys["cohere"])
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	out, err := s.d.runTranscribe(r.Context(), in)
	if err != nil {
		http.Error(w, formatDemoErr(err), statusOf(err))

		return
	}

	writeJSON(w, http.StatusOK, out)
}

// transcribeFromRequest reads the multipart form: file, model, language, base_url, options.
func transcribeFromRequest(w http.ResponseWriter, r *http.Request, key string) (transcribeInput, error) {
	r.Body = http.MaxBytesReader(w, r.Body, maxUploadBytes)

	file, header, err := r.FormFile("file")
	if err != nil {
		return transcribeInput{}, errors.New("file is required (multipart field \"file\")")
	}

	cfg := callConfig{
		Key:     key,
		Model:   strings.TrimSpace(r.FormValue("model")),
		BaseURL: strings.TrimSpace(r.FormValue("base_url")),
	}
	if cfg.Model == "" {
		cfg.Model = "cohere-transcribe-03-2026"
	}

	if err := setOptions(&cfg, r.FormValue("options")); err != nil {
		return transcribeInput{}, err
	}

	audioMIME := bareAudioMIME(header.Header.Get("Content-Type"), header.Filename)

	return transcribeInput{
		Config:   cfg,
		Audio:    file,
		MIME:     audioMIME,
		Language: strings.TrimSpace(r.FormValue("language")),
	}, nil
}

func withJSON[T any](w http.ResponseWriter, r *http.Request, key string, fn func(callConfig, T) (any, error)) {
	if !allowLocalOrigin(r) {
		http.Error(w, "forbidden", http.StatusForbidden)

		return
	}

	if key == "" {
		http.Error(w, "api key missing on server", http.StatusServiceUnavailable)

		return
	}

	raw, err := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	if err != nil {
		http.Error(w, "read body", http.StatusBadRequest)

		return
	}

	var body T
	if len(raw) > 0 {
		if err := json.Unmarshal(raw, &body); err != nil {
			http.Error(w, "invalid json", http.StatusBadRequest)

			return
		}
	}

	cfg, err := configFromBody(key, body)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)

		return
	}

	out, err := fn(cfg, body)
	if err != nil {
		writeFailure(w, err)

		return
	}

	writeJSON(w, http.StatusOK, out)
}

// writeFailure answers with the failure; the trace it happened in, when known, is
// in a header so the message stays what it was.
func writeFailure(w http.ResponseWriter, err error) {
	if id := traceIDOf(err); id != "" {
		w.Header().Set(traceHeader, id)
	}

	http.Error(w, formatDemoErr(err), statusOf(err))
}

func configFromBody(key string, body any) (callConfig, error) {
	cfg := callConfig{Key: key}

	switch b := body.(type) {
	case chatBody:
		cfg.Model, cfg.BaseURL = b.Model, b.BaseURL
		if err := setOptions(&cfg, b.Options); err != nil {
			return callConfig{}, err
		}
	case embedBody:
		cfg.Model, cfg.BaseURL = b.Model, b.BaseURL
		if err := setOptions(&cfg, b.Options); err != nil {
			return callConfig{}, err
		}
	case rerankBody:
		cfg.Model, cfg.BaseURL = b.Model, b.BaseURL
		if err := setOptions(&cfg, b.Options); err != nil {
			return callConfig{}, err
		}
	default:
		return callConfig{}, errors.New("unsupported body")
	}

	return cfg, nil
}

func setOptions(cfg *callConfig, raw string) error {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return nil
	}

	if !json.Valid([]byte(raw)) {
		return errors.New("options must be valid JSON")
	}

	cfg.Options = json.RawMessage(raw)

	return nil
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}
