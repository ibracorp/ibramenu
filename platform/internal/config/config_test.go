package config

import "testing"

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    Config
		wantErr bool
	}{
		{"only this computer can connect by default", nil, Config{"127.0.0.1:8090", "data", "data/secret.key", "0.0.0.0:8443", ""}, false},
		{"settings are used", map[string]string{"IBRAMENU_LISTEN": ":9000", "IBRAMENU_DATA_DIR": "/srv/x"}, Config{":9000", "/srv/x", "/srv/x/secret.key", "0.0.0.0:8443", ""}, false},
		{"the key can be kept elsewhere", map[string]string{"IBRAMENU_KEY_FILE": "/etc/ibramenu/key"}, Config{"127.0.0.1:8090", "data", "/etc/ibramenu/key", "0.0.0.0:8443", ""}, false},
		{"the agent port can be moved, and its programs kept elsewhere", map[string]string{"IBRAMENU_AGENT_LISTEN": "127.0.0.1:9443", "IBRAMENU_AGENT_DIR": "/opt/agents"},
			Config{"127.0.0.1:8090", "data", "data/secret.key", "127.0.0.1:9443", "/opt/agents"}, false},
		{"the agent port can be turned off", map[string]string{"IBRAMENU_AGENT_LISTEN": "off"}, Config{"127.0.0.1:8090", "data", "data/secret.key", "", ""}, false},
		{"an agent port without a port is refused", map[string]string{"IBRAMENU_AGENT_LISTEN": "on"}, Config{}, true},
		{"an address without a port is refused", map[string]string{"IBRAMENU_LISTEN": "localhost"}, Config{}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, err := Load(func(key string) string { return tt.env[key] })
			if (err != nil) != tt.wantErr {
				t.Fatalf("error = %v, want error: %v", err, tt.wantErr)
			}
			if got != tt.want {
				t.Errorf("got %+v, want %+v", got, tt.want)
			}
		})
	}
}
