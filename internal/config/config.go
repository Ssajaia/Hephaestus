// Package config resolves Heph's runtime configuration from flags and
// environment variables.
package config

import (
	"errors"
	"flag"
	"fmt"
	"net"
	"os"
	"path/filepath"
	"strconv"
)

// Config holds runtime settings.
type Config struct {
	Host   string
	Port   int
	DBPath string
}

// Addr returns the host:port listen address.
func (c Config) Addr() string {
	return net.JoinHostPort(c.Host, strconv.Itoa(c.Port))
}

// IsLoopback reports whether the configured host only accepts local connections.
func (c Config) IsLoopback() bool {
	if c.Host == "localhost" {
		return true
	}
	ip := net.ParseIP(c.Host)
	return ip != nil && ip.IsLoopback()
}

// DefaultDBPath returns <user config dir>/heph/heph.db, falling back to ./heph.db.
func DefaultDBPath() string {
	dir, err := os.UserConfigDir()
	if err != nil {
		return "heph.db"
	}
	return filepath.Join(dir, "heph", "heph.db")
}

// Load parses args (without the program name). Environment variables
// HEPH_HOST, HEPH_PORT and HEPH_DB provide defaults; flags override them.
func Load(args []string, getenv func(string) string) (Config, error) {
	cfg := Config{Host: "127.0.0.1", Port: 8080, DBPath: DefaultDBPath()}

	if v := getenv("HEPH_HOST"); v != "" {
		cfg.Host = v
	}
	if v := getenv("HEPH_PORT"); v != "" {
		p, err := strconv.Atoi(v)
		if err != nil {
			return Config{}, fmt.Errorf("invalid HEPH_PORT %q: must be a number", v)
		}
		cfg.Port = p
	}
	if v := getenv("HEPH_DB"); v != "" {
		cfg.DBPath = v
	}

	fs := flag.NewFlagSet("heph", flag.ContinueOnError)
	fs.StringVar(&cfg.Host, "host", cfg.Host, "host/IP to bind (env HEPH_HOST)")
	fs.IntVar(&cfg.Port, "port", cfg.Port, "port to listen on (env HEPH_PORT)")
	fs.StringVar(&cfg.DBPath, "db", cfg.DBPath, "path to the SQLite database file (env HEPH_DB)")
	fs.Bool("version", false, "print the version and exit") // handled before flag parsing in main; listed here for -h
	if err := fs.Parse(args); err != nil {
		return Config{}, err
	}
	if fs.NArg() > 0 {
		return Config{}, fmt.Errorf("unexpected arguments: %v", fs.Args())
	}

	if cfg.Port < 1 || cfg.Port > 65535 {
		return Config{}, fmt.Errorf("invalid port %d: must be between 1 and 65535", cfg.Port)
	}
	if cfg.Host == "" {
		return Config{}, errors.New("host must not be empty")
	}
	if cfg.DBPath == "" {
		return Config{}, errors.New("database path must not be empty")
	}
	return cfg, nil
}
