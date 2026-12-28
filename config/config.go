// Package config loads process settings from flags, the environment and an optional file.
package config

import (
	"time"

	"github.com/spf13/pflag"

	"github.com/webitel/webitel-go-kit/appconfig"
	"github.com/webitel/webitel-go-kit/pkg/errors"
)

const (
	defaultHealthStartTimeoutSec = 60
	// defaultHealthStopTimeoutSec gives the calls in progress five minutes to end
	// by themselves; see stopReserve.
	defaultHealthStopTimeoutSec = 330
	// stopReserve is the part of the shutdown that is not for the calls: 15
	// seconds of the readiness drain and the last writes of the ledger.
	stopReserve = 30 * time.Second
	// minCallDrain is what the calls have when the whole budget is small.
	minCallDrain = 10 * time.Second

	defaultVoiceMaxSessions = 100
	// defaultProviderResponseTimeoutSec covers a long answer of a reasoning
	// model: a provider sends no headers until a whole answer is ready.
	defaultProviderResponseTimeoutSec = 300
)

// Config is the subset of process settings this binary reads.
type Config struct {
	Service  ServiceConfig      `mapstructure:"service"`
	Log      appconfig.Log      `mapstructure:"log"`
	Postgres appconfig.Postgres `mapstructure:"postgres"`
	Consul   appconfig.Consul   `mapstructure:"consul"`
	Health   HealthConfig       `mapstructure:"health"`
	Provider ProviderConfig     `mapstructure:"provider"`
	Voice    VoiceConfig        `mapstructure:"voice"`
}

// ServiceConfig holds the gRPC listen address and connection TLS settings.
type ServiceConfig struct {
	Addr       string             `mapstructure:"addr"`
	Connection appconfig.GRPCConn `mapstructure:"conn"`
}

// ProviderConfig holds the settings of the calls to AI providers.
type ProviderConfig struct {
	// ResponseTimeout is seconds to wait for the response headers of a provider.
	ResponseTimeout int `mapstructure:"response_timeout"`
	// EgressAllow lists the private addresses a connection may call, separated
	// by whitespace, in the format of egress.Policy.Allow. Empty allows only
	// public addresses.
	EgressAllow string `mapstructure:"egress_allow"`
}

func (p ProviderConfig) ResponseTimeoutDuration() time.Duration {
	return time.Duration(p.ResponseTimeout) * time.Second
}

// VoiceConfig holds the settings of the voice sessions.
type VoiceConfig struct {
	// Addr is the listen address of the audio streams of FreeSWITCH. They have
	// neither TLS nor a token, so keep it inside the internal network.
	Addr string `mapstructure:"addr"`
	// Advertise is the host:port FreeSWITCH nodes reach Addr at. Empty means
	// Addr, with an unspecified host replaced by the private IPv4 of the node.
	Advertise string `mapstructure:"advertise"`
	// MaxSessions is how many voice sessions the instance holds at once.
	MaxSessions int `mapstructure:"max_sessions"`
}

// HealthConfig exposes the health probes and sd_notify timings.
type HealthConfig struct {
	// Address is the listen address of /livez, /readyz and /healthz. Empty disables them.
	Address string `mapstructure:"address"`
	// StartTimeout is seconds before sd_notify reports READY=1 anyway.
	StartTimeout int `mapstructure:"start_timeout"`
	// StopTimeout is seconds the whole shutdown may take: the readiness drain,
	// the calls and conversations in progress, and the last writes.
	StopTimeout int `mapstructure:"stop_timeout"`
}

func (h HealthConfig) StartTimeoutDuration() time.Duration {
	return time.Duration(h.StartTimeout) * time.Second
}

func (h HealthConfig) StopTimeoutDuration() time.Duration {
	return time.Duration(h.StopTimeout) * time.Second
}

// CallDrainDuration is how long the calls in progress may run on after the
// server has stopped taking new ones.
func (h HealthConfig) CallDrainDuration() time.Duration {
	return max(h.StopTimeoutDuration()-stopReserve, minCallDrain)
}

// LoadServerConfig loads logging, Postgres, Consul, service and the health settings.
func LoadServerConfig() (*Config, error) {
	cfg, err := load(
		appconfig.Sections{Log: true, Postgres: true, Consul: true},
		registerServerFlags,
		appconfig.GRPCConnSecretPaths("service.conn")...,
	)
	if err != nil {
		return nil, err
	}

	if err := cfg.validateServer(); err != nil {
		return nil, err
	}

	return cfg, nil
}

// LoadMigrateConfig loads the logging and Postgres settings the migrate command needs.
func LoadMigrateConfig() (*Config, error) {
	cfg, err := load(appconfig.Sections{Log: true, Postgres: true}, nil)
	if err != nil {
		return nil, err
	}

	if err := cfg.requireDSN(); err != nil {
		return nil, err
	}

	return cfg, nil
}

func load(sections appconfig.Sections, extra func(*pflag.FlagSet), secretPaths ...string) (*Config, error) {
	loader := appconfig.NewLoader(sections)
	loader.RegisterFlags(pflag.CommandLine)

	if len(secretPaths) > 0 {
		loader.MarkSecretPath(secretPaths...)
	}

	if extra != nil {
		extra(pflag.CommandLine)
	}

	pflag.Parse()

	cfg := &Config{}
	if err := loader.Load(pflag.CommandLine, cfg); err != nil {
		return nil, err
	}

	return cfg, nil
}

func registerServerFlags(fs *pflag.FlagSet) {
	fs.String("service.addr", "localhost:8080", "gRPC listen address")
	appconfig.RegisterGRPCConnFlags(fs, "service.conn", false)
	registerHealthFlags(fs)
	fs.Int("provider.response_timeout", defaultProviderResponseTimeoutSec,
		"seconds to wait for the response headers of an AI provider")
	fs.String("provider.egress_allow", "",
		"private addresses AI connections may call, separated by spaces, for example 10.0.0.5:8000")
	fs.String("voice.addr", "localhost:8082",
		"listen address of the audio streams of FreeSWITCH; without TLS and tokens, keep it internal")
	fs.String("voice.advertise", "", "host:port FreeSWITCH reaches voice.addr at (default: voice.addr)")
	fs.Int("voice.max_sessions", defaultVoiceMaxSessions, "voice sessions the instance holds at once")
}

func registerHealthFlags(fs *pflag.FlagSet) {
	fs.String("health.address", "", "listen address of the health probes (empty disables them)")
	fs.Int("health.start_timeout", defaultHealthStartTimeoutSec,
		"seconds before sd_notify reports READY=1 anyway; must stay under TimeoutStartSec")
	fs.Int("health.stop_timeout", defaultHealthStopTimeoutSec,
		"seconds budget for the whole shutdown with the conversations in progress; must stay under TimeoutStopSec")
}

func (c *Config) validateServer() error {
	if err := appconfig.ValidateGRPCConn("service.conn", c.Service.Connection); err != nil {
		return err
	}

	if c.Log.Level == "" {
		c.Log.Level = "info"
	}

	if c.Health.StartTimeout <= 0 {
		c.Health.StartTimeout = defaultHealthStartTimeoutSec
	}

	if c.Health.StopTimeout <= 0 {
		c.Health.StopTimeout = defaultHealthStopTimeoutSec
	}

	if c.Provider.ResponseTimeout <= 0 {
		c.Provider.ResponseTimeout = defaultProviderResponseTimeoutSec
	}

	if c.Voice.MaxSessions <= 0 {
		c.Voice.MaxSessions = defaultVoiceMaxSessions
	}

	return c.requireDSN()
}

func (c *Config) requireDSN() error {
	if c.Postgres.DSN == "" {
		return errors.New("config: postgres.dsn is required (use --postgres.dsn or POSTGRES_DSN env)")
	}

	return nil
}
