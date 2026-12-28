// Package config holds the settings the user may change: the server's display
// name and its two ports, stored in config.json in the server folder's
// settings.
package config

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"unicode/utf8"

	"github.com/FLighter7/workspace-server/internal/fsutil"
)

// Default ports, used when config.json is first created.
const (
	DefaultUDPPort  = 47801
	DefaultHTTPPort = 47800
)

const maxNameRunes = 64

// Config is the content of config.json.
type Config struct {
	Name     string `json:"name"`
	UDPPort  int    `json:"udpPort"`
	HTTPPort int    `json:"httpPort"`
	// Dev marks a server that a development build made, the only kind one
	// opens: it never touches the user's own.
	Dev bool `json:"dev,omitempty"`
}

// Load reads the config at path. When the file does not exist it is created
// with defaultName and the default ports. The name is stored trimmed. An
// invalid file is left untouched and reported with its path.
func Load(path, defaultName string) (*Config, error) {
	c, err := Read(path)
	if errors.Is(err, os.ErrNotExist) {
		c := &Config{Name: defaultName, UDPPort: DefaultUDPPort, HTTPPort: DefaultHTTPPort}
		if err := c.Save(path); err != nil {
			return nil, err
		}
		c.Name = strings.TrimSpace(c.Name)
		return c, nil
	}
	return c, err
}

// Read is Load that creates nothing: the error of a missing file matches
// os.ErrNotExist.
func Read(path string) (*Config, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", path, err)
	}

	var c Config
	if err := json.Unmarshal(data, &c); err != nil {
		return nil, fmt.Errorf("parse %s: %w", path, err)
	}
	if err := c.Validate(); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	c.Name = strings.TrimSpace(c.Name)
	return &c, nil
}

// Save validates the config and writes it atomically to path. The name is
// written trimmed; c itself is not modified.
func (c *Config) Save(path string) error {
	if err := c.Validate(); err != nil {
		return err
	}
	out := *c
	out.Name = strings.TrimSpace(out.Name)
	data, err := json.MarshalIndent(out, "", "  ")
	if err != nil {
		return err
	}
	return fsutil.WriteFileAtomic(path, append(data, '\n'), 0o644)
}

// Validate checks that the name is 1-64 characters after trimming, that both
// ports are in 1-65535, and that the two ports differ. It does not modify c.
func (c *Config) Validate() error {
	n := utf8.RuneCountInString(strings.TrimSpace(c.Name))
	if n < 1 || n > maxNameRunes {
		return fmt.Errorf("name must be 1-%d characters, got %d", maxNameRunes, n)
	}
	if c.UDPPort < 1 || c.UDPPort > 65535 {
		return fmt.Errorf("udpPort %d is out of range 1-65535", c.UDPPort)
	}
	if c.HTTPPort < 1 || c.HTTPPort > 65535 {
		return fmt.Errorf("httpPort %d is out of range 1-65535", c.HTTPPort)
	}
	if c.UDPPort == c.HTTPPort {
		return fmt.Errorf("udpPort and httpPort must differ, both are %d", c.UDPPort)
	}
	return nil
}

// WithOverrides returns a copy with the UDP and HTTP ports replaced by the
// non-zero arguments (0 means no override). The result is never saved.
func (c *Config) WithOverrides(udp, http int) Config {
	out := *c
	if udp != 0 {
		out.UDPPort = udp
	}
	if http != 0 {
		out.HTTPPort = http
	}
	return out
}
