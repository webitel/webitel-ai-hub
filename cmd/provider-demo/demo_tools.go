package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/google/uuid"
	"go.opentelemetry.io/contrib/instrumentation/net/http/otelhttp"
	"go.opentelemetry.io/otel/attribute"
	"go.opentelemetry.io/otel/codes"
	"go.opentelemetry.io/otel/trace"
	"go.opentelemetry.io/otel/trace/noop"

	"github.com/webitel/webitel-ai-hub/internal/aiprovider"
)

const (
	weatherInstructions = "You are a concise voice assistant. Keep replies short. " +
		"When the user asks about the weather, you MUST call get_weather with the city " +
		"and answer only from that tool result. Never invent the temperature or conditions. " +
		"When the user is done (goodbye, thanks, nothing else), say a short goodbye first, " +
		"then call end_call. Do not call end_call for any other reason."

	liveWeatherStart = "Привітай абонента одним коротким реченням і запроси запитати про погоду в місті."

	scheduleSilent = "SILENT"

	maxChatToolTurns = 4
)

// weatherHTTP is the default client of the weather tool, used when a tool host
// brings none. It talks to Open-Meteo (geocode + forecast). No secrets.
var weatherHTTP = &http.Client{Timeout: 8 * time.Second}

const (
	geocodeEndpoint  = "https://geocoding-api.open-meteo.com/v1/search"
	forecastEndpoint = "https://api.open-meteo.com/v1/forecast"
)

// toolEnv is what a tool needs from outside: the HTTP client it calls out with
// (so a service can trace and limit it) and where the weather API lives. The
// zero value is the real Open-Meteo through weatherHTTP.
type toolEnv struct {
	HTTP        *http.Client
	GeocodeURL  string
	ForecastURL string
}

func (e toolEnv) client() *http.Client {
	if e.HTTP != nil {
		return e.HTTP
	}

	return weatherHTTP
}

func (e toolEnv) geocode() string {
	if e.GeocodeURL != "" {
		return e.GeocodeURL
	}

	return geocodeEndpoint
}

func (e toolEnv) forecast() string {
	if e.ForecastURL != "" {
		return e.ForecastURL
	}

	return forecastEndpoint
}

// tracedClient is the HTTP client tools call out with: weatherHTTP's timeout,
// over base, with a client span per request. The span is a child of the span in
// the request's context, which is the tool's.
func tracedClient(tp trace.TracerProvider, base http.RoundTripper) *http.Client {
	return &http.Client{
		Timeout:   weatherHTTP.Timeout,
		Transport: otelhttp.NewTransport(base, otelhttp.WithTracerProvider(tp)),
	}
}

// toolHost runs the demo tools for a client of the hub. It owns what the tools
// reach out with (env) and the tracer of their spans. The zero value runs the
// tools untraced, against the real Open-Meteo.
type toolHost struct {
	env    toolEnv
	tracer trace.Tracer
}

func newToolHost(tp trace.TracerProvider, env toolEnv) toolHost {
	if tp == nil {
		tp = noop.NewTracerProvider()
	}

	return toolHost{env: env, tracer: tp.Tracer("github.com/webitel/webitel-ai-hub/cmd/provider-demo/tools")}
}

func (h toolHost) tracerOrNoop() trace.Tracer {
	if h.tracer != nil {
		return h.tracer
	}

	return noop.NewTracerProvider().Tracer("")
}

// demoCall is one host tool invocation. Live hooks are nil on unary chat.
type demoCall struct {
	ID   string
	Name string
	Args json.RawMessage

	Say          func(text string) error
	EndAfterTurn func() error

	// Env is what the tool reaches out with; the zero value is the real world.
	Env toolEnv
}

type demoTool struct {
	Schema  aiprovider.Tool
	Execute func(context.Context, demoCall) (json.RawMessage, error)
}

func demoTools() []demoTool {
	return []demoTool{
		{
			Schema: aiprovider.Tool{
				Name:        "get_weather",
				Description: "Current weather for a city. Use when the user asks about weather or temperature.",
				Parameters: json.RawMessage(`{
				"type": "object",
				"properties": {
					"city": {"type": "string", "description": "City name, for example Kyiv"}
				},
				"required": ["city"]
			}`),
			},
			Execute: executeGetWeather,
		},
		{
			Schema: aiprovider.Tool{
				Name:        "end_call",
				Description: "End the live call after you have already said goodbye. Only when the user is finished.",
				Parameters:  json.RawMessage(`{"type":"object","properties":{}}`),
			},
			Execute: executeEndCall,
		},
	}
}

func demoToolSchemas() []aiprovider.Tool {
	list := demoTools()

	out := make([]aiprovider.Tool, 0, len(list))
	for _, t := range list {
		out = append(out, t.Schema)
	}

	return out
}

func demoToolNames() []string {
	list := demoTools()

	out := make([]string, 0, len(list))
	for _, t := range list {
		out = append(out, t.Schema.Name)
	}

	return out
}

func demoToolByName(name string) (demoTool, bool) {
	for _, t := range demoTools() {
		if t.Schema.Name == name {
			return t, true
		}
	}

	return demoTool{}, false
}

func executeGetWeather(ctx context.Context, c demoCall) (json.RawMessage, error) {
	// No c.Say on Live with native-audio 2.5+: even with behavior=BLOCKING,
	// any realtimeInput (including SendText filler) cancels the pending
	// toolCall. Old gemini-2.0-flash-live tolerated Say; this model does not.
	var in struct {
		City string `json:"city"`
	}
	if err := json.Unmarshal(c.Args, &in); err != nil {
		return nil, errors.New("get_weather: bad arguments")
	}

	return lookupWeather(ctx, c.Env, in.City)
}

func executeEndCall(_ context.Context, c demoCall) (json.RawMessage, error) {
	if c.EndAfterTurn == nil {
		return json.RawMessage(`{"ok":true}`), nil
	}

	// Goodbye audio is already streaming. Close only after turnComplete.
	if err := c.EndAfterTurn(); err != nil {
		return nil, err
	}

	return json.RawMessage(`{"ok":true}`), nil
}

func lookupWeather(ctx context.Context, env toolEnv, city string) (json.RawMessage, error) {
	city = strings.TrimSpace(city)
	if city == "" {
		return nil, errors.New("get_weather: city is required")
	}

	if len(city) > 80 {
		return nil, errors.New("get_weather: city is too long")
	}

	place, err := geocodeCity(ctx, env, city)
	if err != nil {
		return nil, err
	}

	current, err := currentWeather(ctx, env, place.Latitude, place.Longitude)
	if err != nil {
		return nil, err
	}

	return json.Marshal(map[string]any{
		"city":          place.Name,
		"country":       place.Country,
		"temperature_c": current.Temperature,
		"wind_kmh":      current.Wind,
		"conditions":    weatherPhrase(current.Code),
		"observed_at":   current.Time,
		"timezone":      place.Timezone,
	})
}

type geoPlace struct {
	Name      string
	Country   string
	Timezone  string
	Latitude  float64
	Longitude float64
}

func geocodeCity(ctx context.Context, env toolEnv, city string) (geoPlace, error) {
	// Open-Meteo matches the query script to `language`. Latin "Lviv" needs
	// language=en; Cyrillic "Львів"/"Київ" returns nothing with language=en
	// (Live Ukrainian prompts hit this every time).
	var lastErr error

	for _, lang := range []string{"en", "uk", "ru"} {
		place, err := geocodeCityLang(ctx, env, city, lang)
		if err == nil {
			return place, nil
		}

		lastErr = err
		if !errors.Is(err, errGeocodeNotFound) {
			return geoPlace{}, err
		}
	}

	if lastErr == nil {
		lastErr = errGeocodeNotFound
	}

	return geoPlace{}, lastErr
}

var errGeocodeNotFound = errors.New("get_weather: no location found")

func geocodeCityLang(ctx context.Context, env toolEnv, city, lang string) (geoPlace, error) {
	q := url.Values{}
	q.Set("name", city)
	q.Set("count", "1")
	q.Set("language", lang)
	q.Set("format", "json")

	var body struct {
		Results []struct {
			Name      string  `json:"name"`
			Country   string  `json:"country"`
			Timezone  string  `json:"timezone"`
			Latitude  float64 `json:"latitude"`
			Longitude float64 `json:"longitude"`
		} `json:"results"`
	}

	endpoint := env.geocode() + "?" + q.Encode()
	if err := getJSON(ctx, env, endpoint, &body); err != nil {
		return geoPlace{}, err
	}

	if len(body.Results) == 0 {
		return geoPlace{}, errGeocodeNotFound
	}

	hit := body.Results[0]

	return geoPlace{
		Name:      hit.Name,
		Country:   hit.Country,
		Timezone:  hit.Timezone,
		Latitude:  hit.Latitude,
		Longitude: hit.Longitude,
	}, nil
}

type weatherNow struct {
	Time        string
	Temperature float64
	Wind        float64
	Code        int
}

func currentWeather(ctx context.Context, env toolEnv, lat, lon float64) (weatherNow, error) {
	q := url.Values{}
	q.Set("latitude", strconv.FormatFloat(lat, 'f', 4, 64))
	q.Set("longitude", strconv.FormatFloat(lon, 'f', 4, 64))
	q.Set("current", "temperature_2m,weather_code,wind_speed_10m")
	q.Set("timezone", "auto")

	var body struct {
		Current struct {
			Time        string  `json:"time"`
			Temperature float64 `json:"temperature_2m"`
			Wind        float64 `json:"wind_speed_10m"`
			Code        int     `json:"weather_code"`
		} `json:"current"`
	}

	endpoint := env.forecast() + "?" + q.Encode()
	if err := getJSON(ctx, env, endpoint, &body); err != nil {
		return weatherNow{}, err
	}

	return weatherNow{
		Time:        body.Current.Time,
		Temperature: body.Current.Temperature,
		Wind:        body.Current.Wind,
		Code:        body.Current.Code,
	}, nil
}

func getJSON(ctx context.Context, env toolEnv, endpoint string, dest any) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, endpoint, nil)
	if err != nil {
		return fmt.Errorf("get_weather: %w", err)
	}

	req.Header.Set("User-Agent", "webitel-ai-hub-provider-demo")

	resp, err := env.client().Do(req)
	if err != nil {
		return fmt.Errorf("get_weather: %w", err)
	}
	defer resp.Body.Close()

	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("get_weather: status %d", resp.StatusCode)
	}

	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(dest); err != nil {
		return fmt.Errorf("get_weather: %w", err)
	}

	return nil
}

func weatherPhrase(code int) string {
	switch code {
	case 0:
		return "clear"
	case 1:
		return "mainly clear"
	case 2:
		return "partly cloudy"
	case 3:
		return "overcast"
	case 45, 48:
		return "fog"
	case 51, 53, 55, 56, 57:
		return "drizzle"
	case 61, 63, 65, 66, 67, 80, 81, 82:
		return "rain"
	case 71, 73, 75, 77, 85, 86:
		return "snow"
	case 95, 96, 99:
		return "thunderstorm"
	default:
		return "unknown"
	}
}

func resolveInstructions(raw string, tools bool) string {
	raw = strings.TrimSpace(raw)
	if raw != "" {
		return raw
	}

	if tools {
		return weatherInstructions
	}

	return "be brief"
}

func toolErrorOutput(err error) json.RawMessage {
	if err == nil {
		return json.RawMessage(`{}`)
	}

	raw, marshalErr := json.Marshal(map[string]string{"error": err.Error()})
	if marshalErr != nil {
		return json.RawMessage(`{"error":"tool failed"}`)
	}

	return raw
}

// executeDemoTool runs a tool untraced, against the real world. A client of the
// hub runs tools through its toolHost instead.
func executeDemoTool(ctx context.Context, call aiprovider.ToolCall, live *liveToolHooks) aiprovider.ToolResult {
	return toolHost{}.run(ctx, call, live)
}

// callIDShape is what the ID of a tool call looks like: providers hand out short
// opaque tokens.
var callIDShape = regexp.MustCompile(`^[A-Za-z0-9_.:-]{1,64}$`)

type conversationKey struct{}

// withConversation says which conversation (session) the tools run in ctx belong
// to; the tool span carries it.
func withConversation(ctx context.Context, id uuid.UUID) context.Context {
	return context.WithValue(ctx, conversationKey{}, id)
}

func conversationOf(ctx context.Context) (uuid.UUID, bool) {
	id, ok := ctx.Value(conversationKey{}).(uuid.UUID)

	return id, ok
}

// run executes the tool the model asked for, in a span of its own named
// "execute_tool <name>", as the GenAI conventions name it. The span is a child of whatever ctx carries: a client that runs the
// tool for a session passes the session's TraceContext, so the tool lands under
// the session, and what the tool calls out to (HTTP) lands under the tool.
//
// The span says which tool ran, in which conversation, and whether it failed. It does not carry the
// arguments or the output, and not the error text: they hold what the user said.
func (h toolHost) run(ctx context.Context, call aiprovider.ToolCall, live *liveToolHooks) aiprovider.ToolResult {
	fn, known := demoToolByName(call.Name)

	// The name comes from the model; only a name we know becomes a span name.
	name := "unknown"
	if known {
		name = call.Name
	}

	attrs := []attribute.KeyValue{
		attribute.String("gen_ai.operation.name", "execute_tool"),
		attribute.String("gen_ai.tool.name", name),
	}

	// The ID of a call may come from a client; only an ID that looks like one is
	// worth a span attribute.
	if callIDShape.MatchString(call.ID) {
		attrs = append(attrs, attribute.String("gen_ai.tool.call.id", call.ID))
	}

	if id, ok := conversationOf(ctx); ok {
		attrs = append(attrs, attribute.String("gen_ai.conversation.id", id.String()))
	}

	ctx, span := h.tracerOrNoop().Start(ctx, "execute_tool "+name, trace.WithAttributes(attrs...))
	defer span.End()

	res := aiprovider.ToolResult{ID: call.ID, Name: call.Name}
	if !known {
		span.SetStatus(codes.Error, "unknown_tool")

		res.Output = toolErrorOutput(fmt.Errorf("unknown tool %q", call.Name))

		return res
	}

	c := demoCall{ID: call.ID, Name: call.Name, Args: call.Args, Env: h.env}
	if live != nil {
		c.Say = live.Say
		c.EndAfterTurn = live.EndAfterTurn
	}

	out, err := fn.Execute(ctx, c)
	if err != nil {
		span.SetStatus(codes.Error, "error")

		res.Output = toolErrorOutput(err)

		return res
	}

	res.Output = out
	if live != nil && live.TakeSilent != nil && live.TakeSilent(call.ID) {
		res.Scheduling = scheduleSilent
	}

	return res
}
