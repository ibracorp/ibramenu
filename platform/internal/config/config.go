// Package config reads the settings that are needed before the database opens.
package config

import (
	"fmt"
	"net"
	"path/filepath"
	"strconv"
	"time"
)

// Config holds the start-up settings.
type Config struct {
	// Listen is the address and port of the web interface.
	Listen string
	// DataDir is the folder that holds everything IBRAMENU saves.
	DataDir string
	// KeyFile holds the key that encrypts saved secrets, such as API tokens.
	KeyFile string
	// BackupDir is the folder that scheduled backups of IBRAMENU itself go
	// to. Empty means the folder "backups" in the data folder.
	BackupDir string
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
	// HTTPSAlways tells browsers to use HTTPS for this name from then on
	// (HSTS). It needs the owner's own certificate.
	HTTPSAlways bool
	// UpdateCheck is false when the owner turned off the daily look at
	// GitHub for a newer version of IBRAMENU.
	UpdateCheck bool
	// KeepHistory is how long finished jobs and runs are kept, and
	// KeepAudit how long the audit log is. Zero keeps them forever.
	KeepHistory, KeepAudit time.Duration
	// SignOutAfter is after how long without the person doing anything
	// they are signed out. Zero: only after the seven days of a sign-in.
	SignOutAfter time.Duration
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
		BackupDir:   getenv("IBRAMENU_BACKUP_DIR"),
		HTTPS:       true,
		HTTPSCert:   getenv("IBRAMENU_HTTPS_CERT"),
		HTTPSKey:    getenv("IBRAMENU_HTTPS_KEY"),
		HTTPSNames:  getenv("IBRAMENU_HTTPS_NAMES"),
		UpdateCheck: true,
	}
	switch v := getenv("IBRAMENU_UPDATE_CHECK"); v {
	case "", "on":
	case "off":
		cfg.UpdateCheck = false
	default:
		return Config{}, fmt.Errorf("IBRAMENU_UPDATE_CHECK must be on or off, not %q", v)
	}
	switch v := getenv("IBRAMENU_HTTPS"); v {
	case "", "on":
	case "off":
		cfg.HTTPS = false
	default:
		return Config{}, fmt.Errorf("IBRAMENU_HTTPS must be on or off, not %q", v)
	}
	switch v := getenv("IBRAMENU_HTTPS_ALWAYS"); v {
	case "", "off":
	case "on":
		// A browser doesn't remember this for a certificate it warned about,
		// so it would promise something that doesn't happen.
		if !cfg.HTTPS || cfg.HTTPSCert == "" {
			return Config{}, fmt.Errorf("IBRAMENU_HTTPS_ALWAYS=on needs your own certificate: set IBRAMENU_HTTPS_CERT and IBRAMENU_HTTPS_KEY, and leave IBRAMENU_HTTPS on")
		}
		cfg.HTTPSAlways = true
	default:
		return Config{}, fmt.Errorf("IBRAMENU_HTTPS_ALWAYS must be on or off, not %q", v)
	}
	var err error
	if cfg.KeepHistory, err = days(getenv, "IBRAMENU_KEEP_HISTORY_DAYS", 90); err != nil {
		return Config{}, err
	}
	if cfg.KeepAudit, err = days(getenv, "IBRAMENU_KEEP_AUDIT_DAYS", 365); err != nil {
		return Config{}, err
	}
	if v := getenv("IBRAMENU_SIGN_OUT_AFTER_MINUTES"); v != "" {
		// A sign-in ends after seven days anyway, which is 10080 minutes.
		n, err := strconv.Atoi(v)
		if err != nil || n != 0 && (n < 5 || n > 10080) {
			return Config{}, fmt.Errorf("IBRAMENU_SIGN_OUT_AFTER_MINUTES must be a number of minutes from 5 to 10080, or 0 to turn it off, not %q", v)
		}
		cfg.SignOutAfter = time.Duration(n) * time.Minute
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

// days reads a setting that is a number of days. 0 means forever.
func days(getenv func(string) string, name string, usual int) (time.Duration, error) {
	n := usual
	if v := getenv(name); v != "" {
		var err error
		if n, err = strconv.Atoi(v); err != nil || n < 0 || n > 36500 {
			return 0, fmt.Errorf("%s must be a number of days, or 0 to keep everything, not %q", name, v)
		}
	}
	return time.Duration(n) * 24 * time.Hour, nil
}
