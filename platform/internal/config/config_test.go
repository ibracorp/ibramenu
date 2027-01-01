package config

import (
	"testing"
	"time"
)

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    Config
		wantErr bool
	}{
		{"only this computer can connect by default", nil, Config{Listen: "127.0.0.1:8090", DataDir: "data", KeyFile: "data/secret.key", AgentListen: "0.0.0.0:8443", AgentDir: "", HTTPS: true}, false},
		{"settings are used", map[string]string{"IBRAMENU_LISTEN": ":9000", "IBRAMENU_DATA_DIR": "/srv/x"}, Config{Listen: ":9000", DataDir: "/srv/x", KeyFile: "/srv/x/secret.key", AgentListen: "0.0.0.0:8443", AgentDir: "", HTTPS: true}, false},
		{"the key can be kept elsewhere", map[string]string{"IBRAMENU_KEY_FILE": "/etc/ibramenu/key"}, Config{Listen: "127.0.0.1:8090", DataDir: "data", KeyFile: "/etc/ibramenu/key", AgentListen: "0.0.0.0:8443", AgentDir: "", HTTPS: true}, false},
		{"the agent port can be moved, and its programs kept elsewhere", map[string]string{"IBRAMENU_AGENT_LISTEN": "127.0.0.1:9443", "IBRAMENU_AGENT_DIR": "/opt/agents"},
			Config{Listen: "127.0.0.1:8090", DataDir: "data", KeyFile: "data/secret.key", AgentListen: "127.0.0.1:9443", AgentDir: "/opt/agents", HTTPS: true}, false},
		{"the agent port can be turned off", map[string]string{"IBRAMENU_AGENT_LISTEN": "off"}, Config{Listen: "127.0.0.1:8090", DataDir: "data", KeyFile: "data/secret.key", AgentListen: "", AgentDir: "", HTTPS: true}, false},
		{"HTTPS can be turned off", map[string]string{"IBRAMENU_HTTPS": "off"},
			Config{Listen: "127.0.0.1:8090", DataDir: "data", KeyFile: "data/secret.key", AgentListen: "0.0.0.0:8443"}, false},
		{"your own certificate is used", map[string]string{"IBRAMENU_HTTPS_CERT": "/c/fullchain.pem", "IBRAMENU_HTTPS_KEY": "/c/privkey.pem", "IBRAMENU_HTTPS_NAMES": "ibramenu.lan"},
			Config{Listen: "127.0.0.1:8090", DataDir: "data", KeyFile: "data/secret.key", AgentListen: "0.0.0.0:8443", HTTPS: true,
				HTTPSCert: "/c/fullchain.pem", HTTPSKey: "/c/privkey.pem", HTTPSNames: "ibramenu.lan"}, false},
		{"browsers can be told to always use HTTPS", map[string]string{"IBRAMENU_HTTPS_CERT": "/c/fullchain.pem", "IBRAMENU_HTTPS_KEY": "/c/privkey.pem", "IBRAMENU_HTTPS_ALWAYS": "on"},
			Config{Listen: "127.0.0.1:8090", DataDir: "data", KeyFile: "data/secret.key", AgentListen: "0.0.0.0:8443", HTTPS: true,
				HTTPSCert: "/c/fullchain.pem", HTTPSKey: "/c/privkey.pem", HTTPSAlways: true}, false},
		{"always HTTPS without your own certificate is refused", map[string]string{"IBRAMENU_HTTPS_ALWAYS": "on"}, Config{}, true},
		{"always HTTPS with HTTPS turned off is refused", map[string]string{"IBRAMENU_HTTPS": "off", "IBRAMENU_HTTPS_CERT": "/c/fullchain.pem", "IBRAMENU_HTTPS_KEY": "/c/privkey.pem", "IBRAMENU_HTTPS_ALWAYS": "on"}, Config{}, true},
		{"a misspelt always HTTPS setting is refused", map[string]string{"IBRAMENU_HTTPS_ALWAYS": "yes"}, Config{}, true},
		{"a certificate without its key is refused", map[string]string{"IBRAMENU_HTTPS_CERT": "/c/fullchain.pem"}, Config{}, true},
		{"the daily check for a new version can be turned off", map[string]string{"IBRAMENU_UPDATE_CHECK": "off"},
			Config{Listen: "127.0.0.1:8090", DataDir: "data", KeyFile: "data/secret.key", AgentListen: "0.0.0.0:8443", HTTPS: true}, false},
		{"a misspelt check for a new version is refused", map[string]string{"IBRAMENU_UPDATE_CHECK": "no"}, Config{}, true},
		{"a misspelt HTTPS setting is refused", map[string]string{"IBRAMENU_HTTPS": "no"}, Config{}, true},
		{"an agent port without a port is refused", map[string]string{"IBRAMENU_AGENT_LISTEN": "on"}, Config{}, true},
		{"history can be kept for another time, or forever", map[string]string{"IBRAMENU_KEEP_HISTORY_DAYS": "30", "IBRAMENU_KEEP_AUDIT_DAYS": "0"},
			Config{Listen: "127.0.0.1:8090", DataDir: "data", KeyFile: "data/secret.key", AgentListen: "0.0.0.0:8443", HTTPS: true, KeepHistory: 30 * day}, false},
		{"a time to keep history that is no number is refused", map[string]string{"IBRAMENU_KEEP_HISTORY_DAYS": "a month"}, Config{}, true},
		{"a negative time to keep the audit log is refused", map[string]string{"IBRAMENU_KEEP_AUDIT_DAYS": "-1"}, Config{}, true},
		{"signing out after a quiet period can be turned on", map[string]string{"IBRAMENU_SIGN_OUT_AFTER_MINUTES": "30"},
			Config{Listen: "127.0.0.1:8090", DataDir: "data", KeyFile: "data/secret.key", AgentListen: "0.0.0.0:8443", HTTPS: true, SignOutAfter: 30 * time.Minute}, false},
		{"signing out after a quiet period can be named as off", map[string]string{"IBRAMENU_SIGN_OUT_AFTER_MINUTES": "0"},
			Config{Listen: "127.0.0.1:8090", DataDir: "data", KeyFile: "data/secret.key", AgentListen: "0.0.0.0:8443", HTTPS: true}, false},
		{"a quiet period too short to work in is refused", map[string]string{"IBRAMENU_SIGN_OUT_AFTER_MINUTES": "1"}, Config{}, true},
		{"a quiet period that is no number is refused", map[string]string{"IBRAMENU_SIGN_OUT_AFTER_MINUTES": "half an hour"}, Config{}, true},
		{"an address without a port is refused", map[string]string{"IBRAMENU_LISTEN": "localhost"}, Config{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(func(key string) string { return tt.env[key] })
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error: %v", err, tt.wantErr)
			}
			// The check for a new version is on unless it is turned off.
			tt.want.UpdateCheck = !tt.wantErr && tt.env["IBRAMENU_UPDATE_CHECK"] != "off"
			// Unless a test sets them: 90 days of history, a year of audit log.
			if _, set := tt.env["IBRAMENU_KEEP_HISTORY_DAYS"]; !set && !tt.wantErr {
				tt.want.KeepHistory, tt.want.KeepAudit = 90*day, 365*day
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}

const day = 24 * time.Hour
