package onboard

import (
	"crypto/rand"
	"crypto/rsa"
	"crypto/x509"
	"encoding/json"
	"encoding/pem"
	"html"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/golang-jwt/jwt/v5"
)

const setupGH = `#!/bin/sh
case "$*" in
 *contents*) [ -f definition ] || { echo "gh: Not Found (HTTP 404)" >&2; exit 1; }; echo .kfactory/factory.yaml ;;
 "api repos/example-org/orders "*) echo Organization ;;
 *) exit 1 ;;
esac
`

// The fake cluster keeps each created object as a file.
const setupKubectl = `#!/bin/sh
[ "$1 $2 $3 $4" = "--context kind-demo --namespace kfactory" ] || exit 1
shift 4
case "$*" in
 "get namespace"*) echo namespace/kfactory ;;
 "auth can-i"*) [ ! -f denied ] || { echo no; exit 1; } ;;
 "create -f -") [ ! -f broken ] || { echo "cluster unavailable" >&2; exit 1; }
   cat > new; name=$(sed 's/.*"name":"\([^"]*\)".*/\1/' new); [ ! -f "$name" ] || exit 1; mv new "$name" ;;
 "get secret "*) [ ! -f "$3" ] || cat "$3" ;;
 "get deployment/"*) [ ! -f deployed ] || printf 1 ;;
 *) exit 1 ;;
esac
`

type setupFixture struct {
	t    *testing.T
	root string
	page *httptest.Server
	s    *setup
}

func newSetupFixture(t *testing.T, github http.Handler) setupFixture {
	root := t.TempDir()
	t.Setenv("PATH", root+":"+os.Getenv("PATH"))
	for name, script := range map[string]string{"gh": setupGH, "kubectl": setupKubectl} {
		if err := os.WriteFile(filepath.Join(root, name), []byte(script), 0755); err != nil {
			t.Fatal(err)
		}
	}
	gh := httptest.NewServer(github)
	t.Cleanup(gh.Close)
	page := httptest.NewUnstartedServer(nil)
	s := newSetup(options{root: root, repo: "example-org/orders", namespace: "kfactory", context: "kind-demo", out: io.Discard},
		"http://"+page.Listener.Addr().String())
	s.github, s.api = gh.URL, gh.URL
	page.Config.Handler = s
	page.Start()
	t.Cleanup(page.Close)
	return setupFixture{t, root, page, s}
}

func (f setupFixture) get(path string, code int) string {
	f.t.Helper()
	resp, err := http.Get(f.page.URL + path)
	if err != nil {
		f.t.Fatal(err)
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(resp.Body)
	if err != nil {
		f.t.Fatal(err)
	}
	if resp.StatusCode != code {
		f.t.Fatalf("%s: HTTP %d: %s", path, resp.StatusCode, body)
	}
	return html.UnescapeString(string(body))
}

func (f setupFixture) touch(name, content string) {
	f.t.Helper()
	if err := os.WriteFile(filepath.Join(f.root, name), []byte(content), 0644); err != nil {
		f.t.Fatal(err)
	}
}

func (f setupFixture) has(page string, parts ...string) {
	f.t.Helper()
	for _, part := range parts {
		if !strings.Contains(page, part) {
			f.t.Fatalf("missing %q in %s", part, page)
		}
	}
}

func TestSetup(t *testing.T) {
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	pemKey := string(pem.EncodeToMemory(&pem.Block{Type: "RSA PRIVATE KEY", Bytes: x509.MarshalPKCS1PrivateKey(key)}))
	installed := map[string]bool{}
	f := newSetupFixture(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if role, ok := strings.CutPrefix(r.URL.Path, "/app-manifests/"); ok && r.Method == "POST" {
			role = strings.TrimSuffix(role, "/conversions")
			w.WriteHeader(http.StatusCreated)
			_ = json.NewEncoder(w).Encode(map[string]any{"id": 100 + strings.Index("gate author reviewer merger", role), "slug": "orders-" + role, "pem": pemKey})
			return
		}
		if r.URL.Path != "/repos/example-org/orders/installation" {
			http.NotFound(w, r)
			return
		}
		var claims jwt.RegisteredClaims
		if _, err := jwt.ParseWithClaims(strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer "), &claims,
			func(*jwt.Token) (any, error) { return &key.PublicKey, nil }); err != nil {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		if !installed[claims.Issuer] {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte("{}"))
	}))

	form := regexp.MustCompile(`action="([^"]+)"><input type="hidden" name="manifest" value="(.*)"><button>`)
	for i, a := range setupApps {
		page := f.get("/", 200)
		m := form.FindStringSubmatch(page)
		if m == nil {
			t.Fatalf("no form for %s: %s", a.role, page)
		}
		var manifest struct {
			Name        string            `json:"name"`
			Public      bool              `json:"public"`
			Redirect    string            `json:"redirect_url"`
			Permissions map[string]string `json:"default_permissions"`
		}
		if err := json.Unmarshal([]byte(m[2]), &manifest); err != nil {
			t.Fatal(err)
		}
		if manifest.Name != "example-org-kfactory-"+a.role || manifest.Public || len(manifest.Permissions) != len(a.permissions) ||
			!strings.HasPrefix(manifest.Redirect, "http://127.0.0.1:") || strings.Contains(manifest.Redirect, "?") {
			t.Fatalf("%+v", manifest)
		}
		action, err := url.Parse(m[1])
		if err != nil || action.Path != "/organizations/example-org/settings/apps/new" {
			t.Fatal(action, err)
		}
		if i == 0 {
			f.touch("broken", "")
		}
		page = f.get("/created/"+a.role+"?code="+a.role+"&state="+action.Query().Get("state"), 200)
		if i == 0 {
			// A key the cluster could not store is kept and tried again on the next load.
			f.has(page, "cluster unavailable", "Keep this command running")
			if err := os.Remove(filepath.Join(f.root, "broken")); err != nil {
				t.Fatal(err)
			}
			page = f.get("/", 200)
		}
		f.has(page, "Install on GitHub", "/apps/orders-"+a.role+"/installations/new")
		if strings.Contains(page, "PRIVATE KEY") {
			t.Fatal("the page shows a private key")
		}
		raw, err := os.ReadFile(filepath.Join(f.root, a.secret()))
		if err != nil {
			t.Fatal(err)
		}
		var secret struct {
			Metadata struct{ Annotations map[string]string }
		}
		if err := json.Unmarshal(raw, &secret); err != nil {
			t.Fatal(err)
		}
		installed[secret.Metadata.Annotations[appIDAnnotation]] = true
	}

	f.has(f.get("/", 200), "create secret generic kfactory-model")
	f.touch("kfactory-model", "secret/kfactory-model")
	f.has(f.get("/", 200), "kfactory init")
	f.touch("definition", "")
	f.has(f.get("/", 200), "repositories: [example-org/orders]", `gate: {appId: "100", botLogin: "orders-gate[bot]"}`, `merger: {appId: "121"}`)
	f.touch("deployed", "")
	if page := f.get("/", 200); strings.Contains(page, "To do") || strings.Contains(page, `class="next"`) {
		t.Fatal(page)
	}
}

func TestSetupRefuses(t *testing.T) {
	f := newSetupFixture(t, http.NotFoundHandler())
	f.get("/created/gate?code=x&state=wrong", 403)
	f.get("/created/gate?state="+f.s.states["gate"], 403)
	// A state is good for its own App only.
	f.get("/created/merger?code=x&state="+f.s.states["gate"], 403)
	f.get("/created/gate?code=x&state="+f.s.states["gate"], 502)
	f.get("/other", 404)
	req, err := http.NewRequest("GET", f.page.URL, nil)
	if err != nil {
		t.Fatal(err)
	}
	req.Host = "rebound.example"
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if resp.StatusCode != 403 {
		t.Fatal(resp.Status)
	}
	// A key stored by hand counts, and nothing offers to replace it.
	f.touch("kfactory-gate-app-key", `{"metadata":{},"data":{}}`)
	f.has(f.get("/", 200), "key stored by hand", "/created/author")
	// No App is offered while its key could not be stored.
	f.touch("denied", "")
	if page := f.get("/", 200); !strings.Contains(page, "You may not create Secrets") || strings.Contains(page, "<form") {
		t.Fatal(page)
	}
}

func TestSetupAppNames(t *testing.T) {
	for _, a := range setupApps {
		if name := a.name("an-organization-with-a-very-long-na"); len(name) > 34 || strings.Contains(name, "--") {
			t.Fatal(name)
		}
	}
}
