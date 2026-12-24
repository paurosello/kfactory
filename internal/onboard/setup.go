package onboard

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	_ "embed"
	"encoding/json"
	"errors"
	"fmt"
	"html/template"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"os/exec"
	"os/signal"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/golang-jwt/jwt/v5"
	appsv1 "k8s.io/api/apps/v1"

	"github.com/paurosello/kfactory/internal/definition"
)

// setupApp is one of the factory's GitHub Apps, with the repository permissions it needs.
type setupApp struct {
	role, use   string
	permissions map[string]string
}

var setupApps = []setupApp{
	{"gate", "asks questions and posts acceptance criteria on issues", map[string]string{
		"metadata": "read", "issues": "write"}},
	{"author", "writes the code and opens pull requests", map[string]string{
		"metadata": "read", "issues": "write", "contents": "write", "pull_requests": "write",
		"statuses": "read", "checks": "read", "actions": "read"}},
	{"reviewer", "posts the reviews", map[string]string{
		"metadata": "read", "contents": "read", "issues": "read", "pull_requests": "write", "statuses": "write"}},
	{"merger", "posts the decision and merges", map[string]string{
		"metadata": "read", "pull_requests": "write", "contents": "write", "statuses": "write"}},
}

func (a setupApp) secret() string { return "kfactory-" + a.role + "-app-key" }

// name suggests an App name. GitHub allows 34 characters, unique across GitHub, and lets the
// person change it before the App is created.
func (a setupApp) name(owner string) string {
	suffix := "-kfactory-" + a.role
	return strings.TrimRight(owner[:min(len(owner), 34-len(suffix))], "-") + suffix
}

const (
	appIDAnnotation   = "kfactory.dev/github-app-id"
	appSlugAnnotation = "kfactory.dev/github-app-slug"
)

// createdApp is what the page keeps of GitHub's answer when it has created an App.
type createdApp struct {
	ID   int64  `json:"id"`
	Slug string `json:"slug"`
	PEM  string `json:"pem"`
}

// setupStep is one line of the status list. A step that is not done says what to do next.
type setupStep struct {
	Name, Detail string
	Done         bool
	Problem      string
	Help         string
	Command      string
	Link, Label  string
	Form, Fields string // where the page posts an App manifest, and the manifest
	Next         bool

	id   string
	slug string
}

type setup struct {
	o           options
	github, api string
	origin      string
	client      *http.Client
	states      map[string]string

	mu      sync.Mutex
	unsaved map[string]createdApp // keys GitHub gave us that the cluster has not stored yet
}

//go:embed setup.html
var setupHTML string

var setupPage = template.Must(template.New("setup").Parse(setupHTML))

func newSetup(o options, origin string) *setup {
	s := &setup{o: o, github: "https://github.com", api: "https://api.github.com", origin: origin,
		client: &http.Client{Timeout: 30 * time.Second}, states: map[string]string{}, unsaved: map[string]createdApp{}}
	for _, a := range setupApps {
		s.states[a.role] = rand.Text()
	}
	return s
}

// setup serves the page on this computer until it is interrupted.
func (o options) setup() error {
	repo, err := o.resolveRepo()
	if err != nil {
		return err
	}
	o.repo = repo
	if o.context == "" {
		// Name the cluster on the page and stay with it, whatever the current context becomes.
		data, err := o.command("kubectl", "config", "current-context")
		if err != nil {
			return fmt.Errorf("choose a cluster with --context: %w", err)
		}
		o.context = strings.TrimSpace(string(data))
	}
	listener, err := net.Listen("tcp4", net.JoinHostPort("127.0.0.1", strconv.Itoa(o.port)))
	if err != nil {
		return err
	}
	s := newSetup(o, "http://"+listener.Addr().String())
	ctx, stop := signal.NotifyContext(context.Background(), syscall.SIGINT, syscall.SIGTERM)
	defer stop()
	srv := &http.Server{Handler: s, ReadHeaderTimeout: 5 * time.Second}
	defer context.AfterFunc(ctx, func() { _ = srv.Close() })()
	fmt.Fprintf(o.out, "Set up kfactory for %s: %s/\nPress Ctrl+C to stop.\n", repo, s.origin)
	if !o.noBrowser {
		opener := "xdg-open"
		if runtime.GOOS == "darwin" {
			opener = "open"
		}
		_ = exec.Command(opener, s.origin+"/").Start() // the address is printed above
	}
	if err := srv.Serve(listener); !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

func (s *setup) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	// Another website cannot reach the page through a name that points at this computer.
	if "http://"+r.Host != s.origin {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	if r.Method != http.MethodGet {
		http.Error(w, "GET only", http.StatusMethodNotAllowed)
		return
	}
	w.Header().Set("Cache-Control", "no-store")
	w.Header().Set("Referrer-Policy", "no-referrer")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; style-src 'unsafe-inline'; base-uri 'none'; frame-ancestors 'none'")
	if r.URL.Path == "/" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		if err := setupPage.Execute(w, map[string]any{
			"Repo": s.o.repo, "Namespace": s.o.namespace, "Context": s.o.context, "Steps": s.steps(),
		}); err != nil {
			log.Print(err)
		}
		return
	}
	for _, a := range setupApps {
		if r.URL.Path == "/created/"+a.role {
			s.created(w, r, a)
			return
		}
	}
	http.NotFound(w, r)
}

// created is where GitHub returns after the person confirmed an App. It exchanges the one-time
// code for the App and its private key, and stores the key in the cluster.
func (s *setup) created(w http.ResponseWriter, r *http.Request, a setupApp) {
	q := r.URL.Query()
	if subtle.ConstantTimeCompare([]byte(q.Get("state")), []byte(s.states[a.role])) != 1 || q.Get("code") == "" {
		http.Error(w, "this link was not made by the setup page", http.StatusForbidden)
		return
	}
	var app createdApp
	if err := s.call(r.Context(), "POST", "/app-manifests/"+url.PathEscape(q.Get("code"))+"/conversions", "", &app); err != nil {
		http.Error(w, "GitHub did not hand over the App: "+err.Error()+
			"\n\nIf you reloaded this page, go back to "+s.origin+"/. If the App has no key there, delete it on GitHub and create it again.", http.StatusBadGateway)
		return
	}
	s.mu.Lock()
	s.unsaved[a.role] = app
	s.mu.Unlock()
	http.Redirect(w, r, "/", http.StatusSeeOther)
}

// call sends one request to GitHub's API. Its errors never hold a successful answer, which may
// carry a private key.
func (s *setup) call(ctx context.Context, method, path, token string, out any) error {
	req, err := http.NewRequestWithContext(ctx, method, s.api+path, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	if resp.StatusCode/100 != 2 {
		return statusError(resp.StatusCode)
	}
	return json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(out)
}

type statusError int

func (e statusError) Error() string { return "HTTP " + strconv.Itoa(int(e)) }

func (s *setup) kubectl(stdin []byte, args ...string) ([]byte, error) {
	return s.o.commandInput(stdin, "kubectl", append([]string{"--context", s.o.context, "--namespace", s.o.namespace}, args...)...)
}

// kubectlText is a kubectl command for the person to run, with the same target as the page.
func (s *setup) kubectlText(args string) string {
	return "kubectl --context '" + strings.ReplaceAll(s.o.context, "'", `'\''`) + "' -n " + s.o.namespace + " " + args
}

// steps reads the state of the setup from GitHub and the cluster. Nothing is remembered
// between two loads of the page except a key that could not be stored.
func (s *setup) steps() []setupStep {
	first, organization := s.access()
	steps := make([]setupStep, len(setupApps)+4)
	steps[0] = first
	n := len(setupApps)
	if first.Done {
		var wg sync.WaitGroup
		var models []string
		var running bool
		for i, a := range setupApps {
			wg.Go(func() { steps[i+1] = s.app(a, organization) })
		}
		wg.Go(func() { steps[n+1], models = s.model() })
		wg.Go(func() { steps[n+2] = s.definition() })
		wg.Go(func() { steps[n+3], running = s.installed() })
		wg.Wait()
		if !running && steps[n+3].Problem == "" {
			steps[n+3].Command = s.values(steps[1:n+1], models)
		}
	} else {
		for i, a := range setupApps {
			steps[i+1].Name = a.title()
		}
		steps[n+1].Name, steps[n+2].Name, steps[n+3].Name = "Model", "Definition", "Installation"
	}
	for i := range steps {
		if !steps[i].Done {
			steps[i].Next = true
			break
		}
	}
	return steps
}

func (a setupApp) title() string { return strings.ToUpper(a.role[:1]) + a.role[1:] + " App" }

// access checks that this computer can reach the repository and store Secrets, before any App
// is created: GitHub hands out each private key only once.
func (s *setup) access() (step setupStep, organization bool) {
	step = setupStep{Name: "GitHub and cluster access"}
	kind, err := s.o.command("gh", "api", "repos/"+s.o.repo, "--jq", ".owner.type")
	if err != nil {
		step.Problem, step.Help, step.Command = err.Error(), "Sign in to GitHub with an account that can see the repository.", "gh auth login"
		return step, false
	}
	if _, err := s.kubectl(nil, "get", "namespace", s.o.namespace, "-o", "name"); err != nil {
		step.Problem, step.Help = err.Error(), "Check the cluster. If only the namespace is missing, create it."
		step.Command = s.kubectlText("create namespace " + s.o.namespace)
		return step, false
	}
	for _, verb := range []string{"create", "get"} {
		if _, err := s.kubectl(nil, "auth", "can-i", verb, "secrets"); err != nil {
			step.Problem = "You may not " + verb + " Secrets in the namespace " + s.o.namespace + "."
			step.Help = "Use a cluster account that can."
			return step, false
		}
	}
	step.Done = true
	return step, strings.TrimSpace(string(kind)) == "Organization"
}

func (s *setup) app(a setupApp, organization bool) setupStep {
	step := setupStep{Name: a.title(), Detail: a.use}
	if err := s.save(a); err != nil {
		step.Problem = "The App exists, but its key is not stored in the cluster yet: " + err.Error()
		step.Help = "Keep this command running, fix the problem and check again. GitHub does not show the key twice."
		return step
	}
	data, err := s.kubectl(nil, "get", "secret", a.secret(), "--ignore-not-found", "-o", "json")
	if err != nil {
		step.Problem = err.Error()
		return step
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		s.offer(&step, a, organization)
		return step
	}
	var secret struct {
		Metadata struct {
			Annotations map[string]string `json:"annotations"`
		} `json:"metadata"`
		Data map[string][]byte `json:"data"`
	}
	if err := json.Unmarshal(data, &secret); err != nil {
		step.Problem = "cannot read the Secret " + a.secret()
		return step
	}
	step.id, step.slug = secret.Metadata.Annotations[appIDAnnotation], secret.Metadata.Annotations[appSlugAnnotation]
	if step.id == "" || step.slug == "" {
		step.Done, step.Detail = true, "key stored by hand, so its installation is not checked here"
		return step
	}
	step.Detail = step.slug
	switch err := s.installation(step.id, secret.Data["private-key.pem"]); {
	case err == nil:
		step.Done = true
	case errors.Is(err, statusError(http.StatusNotFound)):
		step.Help = "Install it on " + s.o.repo + ", then come back and check again."
		step.Link, step.Label = s.github+"/apps/"+url.PathEscape(step.slug)+"/installations/new", "Install on GitHub"
	case errors.Is(err, statusError(http.StatusUnauthorized)):
		step.Problem = "GitHub does not accept the stored key."
		step.Help = "If you deleted the App, remove its Secret and create it again."
		step.Command = s.kubectlText("delete secret " + a.secret())
	default:
		step.Problem = "cannot check the installation: " + err.Error()
	}
	return step
}

// offer fills in the form that sends the App's manifest to GitHub.
func (s *setup) offer(step *setupStep, a setupApp, organization bool) {
	owner, _, _ := strings.Cut(s.o.repo, "/")
	manifest, err := json.Marshal(map[string]any{
		"name": a.name(owner), "url": "https://github.com/paurosello/kfactory",
		"description":  "kfactory " + a.role + ": " + a.use + ".",
		"public":       false,
		"redirect_url": s.origin + "/created/" + a.role,
		// GitHub wants a URL here even when the webhook is off.
		"hook_attributes":     map[string]any{"url": "https://example.com/unused", "active": false},
		"default_permissions": a.permissions, "default_events": []string{},
	})
	if err != nil {
		step.Problem = err.Error()
		return
	}
	path := "/settings/apps/new"
	if organization {
		path = "/organizations/" + url.PathEscape(owner) + path
	}
	step.Help = "GitHub opens with the name and permissions filled in. Confirm there and you come back here."
	step.Form, step.Fields, step.Label = s.github+path+"?state="+s.states[a.role], string(manifest), "Create on GitHub"
}

// save stores a key GitHub handed over. It never replaces a Secret that exists, and the key
// reaches kubectl on standard input only.
func (s *setup) save(a setupApp) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	app, ok := s.unsaved[a.role]
	if !ok {
		return nil
	}
	secret, err := json.Marshal(map[string]any{
		"apiVersion": "v1", "kind": "Secret", "type": "Opaque",
		"metadata": map[string]any{"name": a.secret(), "namespace": s.o.namespace, "annotations": map[string]string{
			appIDAnnotation: strconv.FormatInt(app.ID, 10), appSlugAnnotation: app.Slug,
		}},
		"data": map[string][]byte{"private-key.pem": []byte(app.PEM)},
	})
	if err != nil {
		return err
	}
	if _, err := s.kubectl(secret, "create", "-f", "-"); err != nil {
		return err
	}
	delete(s.unsaved, a.role)
	return nil
}

// installation signs in as the App and asks whether it is installed on the repository.
func (s *setup) installation(id string, key []byte) error {
	private, err := jwt.ParseRSAPrivateKeyFromPEM(key)
	if err != nil {
		return errors.New("the stored key is not a valid private key")
	}
	now := time.Now()
	token, err := jwt.NewWithClaims(jwt.SigningMethodRS256, jwt.RegisteredClaims{
		Issuer: id, IssuedAt: jwt.NewNumericDate(now.Add(-time.Minute)), ExpiresAt: jwt.NewNumericDate(now.Add(5 * time.Minute)),
	}).SignedString(private)
	if err != nil {
		return err
	}
	var answer struct{}
	return s.call(context.Background(), "GET", "/repos/"+s.o.repo+"/installation", token, &answer)
}

// model looks for what gives the agents a model: the key the chart uses by default, or ModelConfigs
// of the person's own, whose names it returns.
func (s *setup) model() (step setupStep, existing []string) {
	step = setupStep{Name: "Model", Detail: "Secret kfactory-model"}
	data, err := s.kubectl(nil, "get", "secret", "kfactory-model", "--ignore-not-found", "-o", "name")
	if err != nil {
		step.Problem = err.Error()
		return step, nil
	}
	if len(data) > 0 {
		step.Done = true
		return step, nil
	}
	data, err = s.kubectl(nil, "get", "modelconfigs.api.kagent.dev", "-o", "name")
	if err != nil {
		step.Problem = "cannot look for existing ModelConfigs: " + err.Error()
	}
	for _, name := range strings.Fields(string(data)) {
		name = name[strings.LastIndex(name, "/")+1:]
		// Those the chart makes need a key of their own.
		if name != "kfactory-model" && name != "kfactory-security-model" && !strings.HasPrefix(name, "kfactory-model-") {
			existing = append(existing, name)
		}
	}
	if len(existing) > 0 {
		step.Done, step.Detail = true, "existing ModelConfig "+strings.Join(existing, ", ")
		return step, existing
	}
	step.Help = "Put the model provider's API key in a file, then store it in the cluster. Or create your own ModelConfig in the namespace."
	step.Command = s.kubectlText("create secret generic kfactory-model --from-file=api-key=FILE")
	return step, nil
}

func (s *setup) definition() setupStep {
	step := setupStep{Name: "Definition", Detail: factoryPath + " on the default branch"}
	if _, err := s.o.command("gh", "api", "repos/"+s.o.repo+"/contents/"+factoryPath, "--jq", ".path"); err != nil {
		if !strings.Contains(err.Error(), "HTTP 404") {
			step.Problem = err.Error()
			return step
		}
		step.Help = "In a checkout of the repository, write the starter definition and create the labels. Then review the files and merge them."
		step.Command = "kfactory init\nkfactory validate --hints\nkfactory onboard --apply --repo " + s.o.repo
		return step
	}
	step.Done = true
	return step
}

// installed is done once the controller has read the repository: it then sets the commit status
// kfactory/definition on the default branch. running says whether the controller is deployed.
func (s *setup) installed() (step setupStep, running bool) {
	step = setupStep{Name: "Installation", Detail: "the kfactory controller"}
	data, err := s.kubectl(nil, "get", "deployment/kfactory-controller", "--ignore-not-found", "-o", "json")
	if err != nil {
		step.Problem = err.Error()
		return step, false
	}
	if len(strings.TrimSpace(string(data))) == 0 {
		step.Help = "Put these lines in your values file, replace the words in capitals and install the chart. Protect the default branch before the first issue."
		step.Link, step.Label = "https://paurosello.github.io/kfactory/docs/getting-started/install/", "Open the install guide"
		return step, false
	}
	var dep appsv1.Deployment
	if err := json.Unmarshal(data, &dep); err != nil {
		step.Problem = "cannot decode the controller deployment"
		return step, true
	}
	logs := s.kubectlText("logs deployment/kfactory-controller --tail=50")
	if dep.Status.AvailableReplicas == 0 {
		step.Problem = "The controller is deployed, but its pod is not running."
		step.Command = s.kubectlText("describe pods -l app=kfactory-controller")
		return step, true
	}
	repos, _ := definition.ParseRepos(controllerEnv(dep)["KFACTORY_REPOS"])
	if !slices.ContainsFunc(repos, func(r string) bool { return strings.EqualFold(r, s.o.repo) }) {
		step.Problem = "The controller does not watch " + s.o.repo + "."
		step.Help = "Add it to github.repositories in your values file and upgrade the chart."
		return step, true
	}
	data, err = s.o.command("gh", "api", "repos/"+s.o.repo+"/commits/HEAD/status?per_page=100",
		"--jq", `.statuses[] | select(.context == "kfactory/definition") | .state + " " + .description`)
	if err != nil {
		step.Problem = "cannot read what the controller reported: " + err.Error()
		return step, true
	}
	switch state, description, _ := strings.Cut(strings.TrimSpace(string(data)), " "); state {
	case "success":
		step.Done = true
	case "":
		step.Help = "The controller runs, but has not reported on the latest commit of the default branch yet. Check again in a minute. If this stays, its log says why, for example \"skipping repository\" when an App is not installed."
		step.Command = logs
	default:
		step.Problem = "The controller refuses the definition: " + description
		step.Help = "Fix the files in .kfactory/ on the default branch."
	}
	return step, true
}

// values are the Helm values the chart cannot do without. What the page cannot know is in capitals.
func (s *setup) values(apps []setupStep, models []string) string {
	var b strings.Builder
	fmt.Fprintf(&b, "image:\n  repository: ghcr.io/paurosello/kfactory/runtime\ngithub:\n  repositories: [%s]\n  apps:\n", s.o.repo)
	for i, a := range setupApps {
		id, login := apps[i].id, apps[i].slug+"[bot]"
		if id == "" {
			id, login = "APP_ID", "APP_SLUG[bot]"
		}
		if a.role == "merger" {
			fmt.Fprintf(&b, "    merger: {appId: %q}\n", id)
		} else {
			fmt.Fprintf(&b, "    %s: {appId: %q, botLogin: %q}\n", a.role, id, login)
		}
	}
	b.WriteString("model:\n")
	switch len(models) {
	case 0:
		b.WriteString("  name: MODEL_NAME   # of Anthropic, or also set provider\n")
	case 1:
		fmt.Fprintf(&b, "  existingModelConfig: %q\n", models[0])
	default:
		fmt.Fprintf(&b, "  existingModelConfig: MODEL_CONFIG   # one of %s\n", strings.Join(models, ", "))
	}
	b.WriteString("substrate:\n  workerPool:\n    image: ghcr.io/kagent-dev/substrate/ateworker-gvisor:SUBSTRATE_VERSION\n" +
		"  snapshotLocation: s3://BUCKET/kfactory\n")
	return b.String()
}
