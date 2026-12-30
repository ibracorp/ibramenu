package updates

import (
	"context"
	"net/http"
	"net/http/httptest"
	"testing"
)

func TestNewest(t *testing.T) {
	list := []entry{
		{Tag: "v3.0.0-preview.2", Prerelease: true},
		{Tag: "v3.0.0-preview.10", Prerelease: true},
		{Tag: "v3.0.0-preview.3", Prerelease: true},
		{Tag: "v3.0.0-preview.11", Prerelease: true, Draft: true},
		{Tag: "v2.5.0"},
		{Tag: "2.5"},
		{Tag: "v3.0.0-preview.1", Prerelease: true},
		{Tag: "v3.0.0-rc<script>", Prerelease: true},
		{Tag: "latest"},
	}
	full := append([]entry{{Tag: "v3.0.1"}, {Tag: "v3.1.0-preview.1", Prerelease: true}, {Tag: "v3.0.0"}}, list...)
	for _, tt := range []struct {
		what    string
		current string
		list    []entry
		want    string
	}{
		{"a preview is told about the newest preview", "3.0.0-preview.1", list, "3.0.0-preview.10"},
		{"the newest preview is told nothing", "3.0.0-preview.10", list, ""},
		{"a build of the code counts as its plain version", "3.0.0-dev", list, ""},
		{"a preview is told about a newer preview before the full release", "3.0.0-preview.10", full, "3.1.0-preview.1"},
		{"a full release is not told about previews", "3.0.0", full, "3.0.1"},
		{"a full release that is the newest is told nothing", "3.0.1", full, ""},
		{"a tag marked as a preview only by its name doesn't reach a full release", "3.0.1", []entry{{Tag: "v3.1.0-preview.1"}}, ""},
		{"IBRAMENU 2 is another program", "3.0.0", []entry{{Tag: "v2.5.0"}, {Tag: "v2.9.9"}}, ""},
		{"a version far ahead", "3.0.1", []entry{{Tag: "v10.0.0"}, {Tag: "v4.2.0"}}, "10.0.0"},
		{"nothing published", "3.0.0", nil, ""},
		{"a version of its own that is no version", "local", full, ""},
	} {
		if got := newest(tt.current, tt.list); got != tt.want {
			t.Errorf("%s: got %q, want %q", tt.what, got, tt.want)
		}
	}
}

func TestCheck(t *testing.T) {
	answer := `[{"tag_name":"v3.0.0-preview.2","prerelease":true,"html_url":"https://example.com/elsewhere","body":"notes"},{"tag_name":"v2.5.0"}]`
	code := http.StatusOK
	var asked *http.Request
	github := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		asked = r
		w.WriteHeader(code)
		w.Write([]byte(answer))
	}))
	defer github.Close()

	c := NewFrom("3.0.0-preview.1", github.URL)
	if _, ok := c.Newer(); ok {
		t.Fatal("a newer version before the first check")
	}
	if err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	got, ok := c.Newer()
	// The address is put together here, never taken from the answer.
	if want := (Release{Version: "3.0.0-preview.2", URL: "https://github.com/ibracorp/ibramenu/releases/tag/v3.0.0-preview.2"}); !ok || got != want {
		t.Fatalf("got %+v %v, want %+v", got, ok, want)
	}
	// Nothing about this installation goes out.
	if agent := asked.Header.Get("User-Agent"); agent != "IBRAMENU" {
		t.Errorf("User-Agent %q says more than the name", agent)
	}
	if asked.URL.RawQuery != "" || asked.Header.Get("Cookie") != "" || asked.Header.Get("Authorization") != "" {
		t.Errorf("the request carries more than it should: %v %v", asked.URL, asked.Header)
	}

	// A failed check keeps what was known.
	code = http.StatusForbidden
	if err := c.Check(context.Background()); err == nil {
		t.Fatal("no error for an answer that is refused")
	}
	if _, ok := c.Newer(); !ok {
		t.Error("a failed check forgot the newer version")
	}
	code, answer = http.StatusOK, "<html>"
	if err := c.Check(context.Background()); err == nil {
		t.Fatal("no error for an answer that is no list")
	}

	// A release that was taken back is no longer on offer.
	answer = `[{"tag_name":"v3.0.0-preview.1","prerelease":true}]`
	if err := c.Check(context.Background()); err != nil {
		t.Fatal(err)
	}
	if got, ok := c.Newer(); ok {
		t.Errorf("still offers %+v", got)
	}

	// No checker: the check is turned off.
	var off *Checker
	if _, ok := off.Newer(); ok {
		t.Error("a check that is off found something")
	}
}
