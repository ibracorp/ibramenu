package config

import "testing"

func TestLoad(t *testing.T) {
	tests := []struct {
		name    string
		env     map[string]string
		want    Config
		wantErr bool
	}{
		{"only this computer can connect by default", nil, Config{"127.0.0.1:8090", "data", "data/secret.key"}, false},
		{"settings are used", map[string]string{"IBRAMENU_LISTEN": ":9000", "IBRAMENU_DATA_DIR": "/srv/x"}, Config{":9000", "/srv/x", "/srv/x/secret.key"}, false},
		{"the key can be kept elsewhere", map[string]string{"IBRAMENU_KEY_FILE": "/etc/ibramenu/key"}, Config{"127.0.0.1:8090", "data", "/etc/ibramenu/key"}, false},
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
