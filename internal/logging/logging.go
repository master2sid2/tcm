// Package logging builds the application and access loggers.
//
// Both streams are independent: each one can be written to stdout, to a file, or to both
// ("combined"). Files are reopened on Reopen (wired to SIGHUP) to cooperate with logrotate.
package logging

import (
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/master2sid2/tcm/internal/config"
)

// reopenableFile is an io.Writer over a file that can be reopened in place.
type reopenableFile struct {
	mu   sync.Mutex
	path string
	f    *os.File
}

func openReopenable(path string) (*reopenableFile, error) {
	r := &reopenableFile{path: path}
	if err := r.Reopen(); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *reopenableFile) Write(p []byte) (int, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.f.Write(p)
}

// Reopen closes and reopens the file, so a rotated file is replaced by a fresh one.
func (r *reopenableFile) Reopen() error {
	if err := os.MkdirAll(filepath.Dir(r.path), 0o750); err != nil {
		return fmt.Errorf("create log dir: %w", err)
	}
	f, err := os.OpenFile(r.path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o640)
	if err != nil {
		return fmt.Errorf("open log file: %w", err)
	}
	r.mu.Lock()
	old := r.f
	r.f = f
	r.mu.Unlock()
	if old != nil {
		_ = old.Close()
	}
	return nil
}

func (r *reopenableFile) Close() error {
	r.mu.Lock()
	defer r.mu.Unlock()
	if r.f == nil {
		return nil
	}
	return r.f.Close()
}

// Loggers holds both log streams and the files behind them.
type Loggers struct {
	App    *slog.Logger
	Access *slog.Logger
	files  []*reopenableFile
}

// New creates the application and access loggers from configuration.
func New(cfg *config.Config) (*Loggers, error) {
	l := &Loggers{}

	appW, err := l.writer(cfg.AppLog)
	if err != nil {
		return nil, fmt.Errorf("application log: %w", err)
	}
	accW, err := l.writer(cfg.AccessLog)
	if err != nil {
		return nil, fmt.Errorf("access log: %w", err)
	}

	l.App = slog.New(handler(appW, cfg.AppLog.Format, parseLevel(cfg.AppLog.Level)))
	l.Access = slog.New(handler(accW, cfg.AccessLog.Format, slog.LevelInfo))
	return l, nil
}

func (l *Loggers) writer(c config.LogConfig) (io.Writer, error) {
	switch c.Output {
	case config.OutputNone:
		return io.Discard, nil
	case config.OutputStdout:
		return os.Stdout, nil
	case config.OutputFile, config.OutputCombined:
		f, err := openReopenable(c.File)
		if err != nil {
			return nil, err
		}
		l.files = append(l.files, f)
		if c.Output == config.OutputCombined {
			return io.MultiWriter(os.Stdout, f), nil
		}
		return f, nil
	}
	return nil, fmt.Errorf("unknown output %q", c.Output)
}

// Reopen reopens all log files (used after log rotation).
func (l *Loggers) Reopen() error {
	var firstErr error
	for _, f := range l.files {
		if err := f.Reopen(); err != nil && firstErr == nil {
			firstErr = err
		}
	}
	return firstErr
}

// Close closes all log files.
func (l *Loggers) Close() {
	for _, f := range l.files {
		_ = f.Close()
	}
}

func handler(w io.Writer, format string, level slog.Level) slog.Handler {
	opts := &slog.HandlerOptions{Level: level}
	if format == "json" {
		return slog.NewJSONHandler(w, opts)
	}
	return slog.NewTextHandler(w, opts)
}

func parseLevel(s string) slog.Level {
	switch strings.ToLower(s) {
	case "debug":
		return slog.LevelDebug
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		return slog.LevelInfo
	}
}
