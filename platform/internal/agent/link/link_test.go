package link

import "testing"

func TestCheckServer(t *testing.T) {
	for text, want := range map[string]string{
		"https://ibramenu.example:8443": "https://ibramenu.example:8443",
		"https://192.0.2.10:8443/":      "https://192.0.2.10:8443",
		"https://[2001:db8::1]:8443":    "https://[2001:db8::1]:8443",
		"http://ibramenu.example:8443":  "",
		"ibramenu.example:8443":         "",
		"https://user:pw@host:8443":     "",
		"https://host:8443/other/path":  "",
		"https://host:8443?x=1":         "",
		"https://":                      "",
		"":                              "",
	} {
		got, err := CheckServer(text)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("%q: got %q %v", text, got, err)
		}
	}
}
