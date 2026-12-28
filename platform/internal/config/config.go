// Package config reads the settings that are needed before the database opens.
package config

import (
	"fmt"
	"net"
	"path/filepath"
)

// Config holds the start-up settings.
type Config struct {
	// Listen is the address and port of the web interface.
	Listen string
	// DataDir is the folder that holds everything IBRAMENU saves.
	DataDir string
	// KeyFile holds the key that encrypts saved secrets, such as API tokens.
	KeyFile string
}

// Load reads the settings with getenv, normally os.Getenv.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		// Only this computer can connect by default, because IBRAMENU
		// has no HTTPS of its own to protect passwords on the network.
		Listen:  "127.0.0.1:8090",
		DataDir: "data",
	}
	if v := getenv("IBRAMENU_LISTEN"); v != "" {
		cfg.Listen = v
	}
	if v := getenv("IBRAMENU_DATA_DIR"); v != "" {
		cfg.DataDir = v
	}
	if cfg.KeyFile = getenv("IBRAMENU_KEY_FILE"); cfg.KeyFile == "" {
		cfg.KeyFile = filepath.Join(cfg.DataDir, "secret.key")
	}
	if _, _, err := net.SplitHostPort(cfg.Listen); err != nil {
		return Config{}, fmt.Errorf("IBRAMENU_LISTEN must look like 127.0.0.1:8090: %w", err)
	}
	return cfg, nil
}
