// Package config loads the process configuration from flags and environment variables.
//
// Every flag has an environment variable counterpart (TCM_<FLAG>, upper-cased, dashes and
// dots replaced by underscores). Explicit flags take precedence over environment variables.
package config

import (
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// LogOutput selects where a log stream is written.
type LogOutput string

const (
	OutputStdout   LogOutput = "stdout"
	OutputFile     LogOutput = "file"
	OutputCombined LogOutput = "combined" // stdout and file at the same time
	OutputNone     LogOutput = "none"
)

// LogConfig describes a single log stream (application or access).
type LogConfig struct {
	Output LogOutput
	File   string
	Format string // "text" or "json"
	Level  string // debug, info, warn, error (application log only)
}

// Config is the full process configuration.
type Config struct {
	Listen        string
	DataDir       string
	DBPath        string
	BaseURL       string
	SecureCookies bool
	SessionTTL    time.Duration
	SetupToken    string
	// ProviderToken fixes the token the LB Traefik must present; random and stored in the DB when empty.
	ProviderToken string
	PollInterval  time.Duration
	PollTimeout   time.Duration
	// TraefikStaticConfig optionally points to the static configuration file of the
	// central (LB) Traefik. It is used to discover entry points and certificate resolvers.
	TraefikStaticConfig string
	TrustProxyHeaders   bool

	AppLog    LogConfig
	AccessLog LogConfig

	// Args are the positional arguments left after the flags (used by subcommands).
	Args []string
}

// Load parses command-line flags (args excludes the program name) and environment variables.
func Load(args []string) (*Config, error) {
	cfg := &Config{}
	fs := flag.NewFlagSet("tcm", flag.ContinueOnError)

	fs.StringVar(&cfg.Listen, "listen", ":8080", "HTTP listen address")
	fs.StringVar(&cfg.DataDir, "data-dir", "./data", "directory for the database and generated files")
	fs.StringVar(&cfg.DBPath, "db", "", "SQLite database path (default <data-dir>/tcm.db)")
	fs.StringVar(&cfg.BaseURL, "base-url", "", "public URL of the UI, used in generated snippets (optional)")
	fs.BoolVar(&cfg.SecureCookies, "secure-cookies", false, "mark session cookies as Secure (enable when served over HTTPS)")
	fs.DurationVar(&cfg.SessionTTL, "session-ttl", 7*24*time.Hour, "session lifetime")
	fs.StringVar(&cfg.SetupToken, "setup-token", "", "fixed setup token for the initial admin (random when empty)")
	fs.StringVar(&cfg.ProviderToken, "provider-token", "", "fixed token for the HTTP provider endpoint (random when empty)")
	fs.DurationVar(&cfg.PollInterval, "poll-interval", 30*time.Second, "how often app servers are polled")
	fs.DurationVar(&cfg.PollTimeout, "poll-timeout", 10*time.Second, "timeout of a single Traefik API request")
	fs.StringVar(&cfg.TraefikStaticConfig, "traefik-static-config", "", "path to the LB Traefik static config (YAML) to detect resolvers and entry points")
	fs.BoolVar(&cfg.TrustProxyHeaders, "trust-proxy-headers", true, "use X-Forwarded-For / X-Real-Ip for client addresses")

	var appOut, accOut string
	fs.StringVar(&appOut, "log-app-output", "stdout", "application log output: stdout, file, combined, none")
	fs.StringVar(&cfg.AppLog.File, "log-app-file", "", "application log file (default <data-dir>/logs/app.log)")
	fs.StringVar(&cfg.AppLog.Format, "log-app-format", "text", "application log format: text, json")
	fs.StringVar(&cfg.AppLog.Level, "log-app-level", "info", "application log level: debug, info, warn, error")
	fs.StringVar(&accOut, "log-access-output", "stdout", "access log output: stdout, file, combined, none")
	fs.StringVar(&cfg.AccessLog.File, "log-access-file", "", "access log file (default <data-dir>/logs/access.log)")
	fs.StringVar(&cfg.AccessLog.Format, "log-access-format", "text", "access log format: text, json")

	if err := applyEnv(fs); err != nil {
		return nil, err
	}
	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	cfg.Args = fs.Args()
	cfg.AppLog.Output = LogOutput(strings.ToLower(appOut))
	cfg.AccessLog.Output = LogOutput(strings.ToLower(accOut))

	if cfg.DBPath == "" {
		cfg.DBPath = filepath.Join(cfg.DataDir, "tcm.db")
	}
	if cfg.AppLog.File == "" {
		cfg.AppLog.File = filepath.Join(cfg.DataDir, "logs", "app.log")
	}
	if cfg.AccessLog.File == "" {
		cfg.AccessLog.File = filepath.Join(cfg.DataDir, "logs", "access.log")
	}
	cfg.BaseURL = strings.TrimRight(cfg.BaseURL, "/")

	return cfg, cfg.validate()
}

func (c *Config) validate() error {
	var errs []error
	for name, l := range map[string]LogConfig{"app": c.AppLog, "access": c.AccessLog} {
		switch l.Output {
		case OutputStdout, OutputFile, OutputCombined, OutputNone:
		default:
			errs = append(errs, fmt.Errorf("log-%s-output: unknown value %q", name, l.Output))
		}
		switch l.Format {
		case "text", "json":
		default:
			errs = append(errs, fmt.Errorf("log-%s-format: unknown value %q", name, l.Format))
		}
	}
	if c.PollInterval < 2*time.Second {
		errs = append(errs, errors.New("poll-interval must be at least 2s"))
	}
	return errors.Join(errs...)
}

// applyEnv sets flag values from TCM_* environment variables before command-line parsing.
func applyEnv(fs *flag.FlagSet) error {
	var errs []error
	fs.VisitAll(func(f *flag.Flag) {
		key := "TCM_" + strings.ToUpper(strings.NewReplacer("-", "_", ".", "_").Replace(f.Name))
		v, ok := os.LookupEnv(key)
		if !ok {
			return
		}
		if err := f.Value.Set(v); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", key, err))
		}
	})
	return errors.Join(errs...)
}
