package service

import (
	"github.com/WncFht/imagebudget/internal/gateway"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
)

const fixture = `model_provider = "test"
[model_providers.before]
base_url = "https://another.example/v1"
[model_providers."test"]
# base_url = "unrelated"
base_url = 'https://example.org/v1' # keep
wire_api = "responses"
[model_providers.test.http_headers]
Example = "keep"
`

func setup(t *testing.T) (string, State) {
	t.Helper()
	h := t.TempDir()
	t.Setenv("HOME", h)
	t.Setenv("CODEX_HOME", h)
	file := filepath.Join(h, "config.toml")
	if err := os.WriteFile(file, []byte(fixture), 0600); err != nil {
		t.Fatal(err)
	}
	return file, State{Manager: "external", Budget: 12, Cache: 32, Port: 19187, Provider: "test", Config: file, Upstream: "https://example.org/v1", Original: "'https://example.org/v1'"}
}
func expect(t *testing.T, f, want string) {
	t.Helper()
	b, e := os.ReadFile(f)
	if e != nil || string(b) != want {
		t.Fatal("config not restored", e)
	}
}
func TestSwitch(t *testing.T) {
	f, s := setup(t)
	if e := s.switchURL(true); e != nil {
		t.Fatal(e)
	}
	local := strings.Replace(fixture, s.Original, `"`+s.Local()+`"`, 1)
	expect(t, f, local)
	if e := s.switchURL(true); e != nil {
		t.Fatal(e)
	}
	edited := local + "# important\n"
	os.WriteFile(f, []byte(edited), 0600)
	if e := s.switchURL(false); e != nil {
		t.Fatal(e)
	}
	expect(t, f, fixture+"# important\n")
	conflict := strings.Replace(edited, s.Local(), "https://different.example/v1", 1)
	os.WriteFile(f, []byte(conflict), 0600)
	if e := s.switchURL(false); e == nil {
		t.Fatal("must preserve edits")
	}
	expect(t, f, conflict)
}
func TestRefuseUnsupported(t *testing.T) {
	for _, src := range []string{"invalid [", "model_provider='unknown'", strings.Replace(fixture, "# keep", "\nsupports_websockets=true", 1), strings.Replace(fixture, "responses", "chat", 1)} {
		if _, e := inspect([]byte(src), ""); e == nil {
			t.Fatalf("unexpected acceptance %s", src)
		}
	}
}
func TestInstallHealthAndRollback(t *testing.T) {
	f, s := setup(t)
	h, e := gateway.New(s.options())
	if e != nil {
		t.Fatal(e)
	}
	server := httptest.NewServer(h)
	defer server.Close()
	u, _ := url.Parse(server.URL)
	s.Port, _ = strconv.Atoi(u.Port())
	wrong := s
	wrong.Budget++
	if e = Run("install", wrong, false); e == nil {
		t.Fatal("different proxy policy")
	}
	expect(t, f, fixture)
	for _, op := range []string{"install", "doctor", "disable", "enable", "uninstall"} {
		if e = Run(op, s, false); e != nil {
			t.Fatal(op, e)
		}
	}
	expect(t, f, fixture)
}
