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
	// AgentListen is the address and port that the agents of Linux servers
	// call. Empty means that the agent port is turned off.
	AgentListen string
	// AgentDir holds the agent programs that new Linux servers download.
	// Empty means the folder "agents" beside the IBRAMENU program.
	AgentDir string
	// HTTPS is false when the owner turned IBRAMENU's own HTTPS off.
	HTTPS bool
	// HTTPSCert and HTTPSKey name the owner's own certificate and its key.
	// Both empty: IBRAMENU makes a certificate for itself.
	HTTPSCert, HTTPSKey string
	// HTTPSNames are more names and addresses for the certificate that
	// IBRAMENU makes, separated by commas.
	HTTPSNames string
}

// Load reads the settings with getenv, normally os.Getenv.
func Load(getenv func(string) string) (Config, error) {
	cfg := Config{
		// Only this computer can connect by default. The ways to install
		// IBRAMENU open it to the network.
		Listen:  "127.0.0.1:8090",
		DataDir: "data",
		// Agents are on other computers, and the port does its own
		// encryption, so it is open to the network.
		AgentListen: "0.0.0.0:8443",
		AgentDir:    getenv("IBRAMENU_AGENT_DIR"),
		HTTPS:       true,
		HTTPSCert:   getenv("IBRAMENU_HTTPS_CERT"),
		HTTPSKey:    getenv("IBRAMENU_HTTPS_KEY"),
		HTTPSNames:  getenv("IBRAMENU_HTTPS_NAMES"),
	}
	switch v := getenv("IBRAMENU_HTTPS"); v {
	case "", "on":
	case "off":
		cfg.HTTPS = false
	default:
		return Config{}, fmt.Errorf("IBRAMENU_HTTPS must be on or off, not %q", v)
	}
	if (cfg.HTTPSCert == "") != (cfg.HTTPSKey == "") {
		return Config{}, fmt.Errorf("IBRAMENU_HTTPS_CERT and IBRAMENU_HTTPS_KEY belong together: set both, or neither")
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
	switch v := getenv("IBRAMENU_AGENT_LISTEN"); v {
	case "":
	case "off":
		cfg.AgentListen = ""
	default:
		if _, _, err := net.SplitHostPort(v); err != nil {
			return Config{}, fmt.Errorf("IBRAMENU_AGENT_LISTEN must be off or look like 0.0.0.0:8443: %w", err)
		}
		cfg.AgentListen = v
	}
	return cfg, nil
}
