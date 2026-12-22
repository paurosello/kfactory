package blueprint

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"unicode"
	"unicode/utf8"

	"gopkg.in/yaml.v3"

	"github.com/paurosello/kfactory/internal/definition"
)

const (
	maxFile      = 8 << 20
	maxTitle     = 256
	maxSubIssues = 100 // GitHub's limit for one parent
	// GitHub refuses a body over 65536 characters, and send adds a marker of its own.
	githubBody = 65536
	maxBody    = githubBody - 200
)

var (
	idRE    = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,39}$`)
	repoRE  = regexp.MustCompile(`^[A-Za-z0-9](?:[A-Za-z0-9-]{0,38})/[A-Za-z0-9_.-]{1,100}$`)
	sendRE  = regexp.MustCompile(`^[0-9]{10}-[0-9a-f]{16}$`)
	emptyRE = regexp.MustCompile(`^(\s*(?:-\s+)?number:)(?:[ \t]+(?:null|~))?(\s*(?:#.*)?\s*)$`)
	topKeys = []string{"version", "repository", "feature", "issues", "sendId", "sent"}
)

// Issue is one issue to create: a sub-issue, the single issue, or the parent (ID "").
type Issue struct {
	ID       string   `json:"id"`
	Title    string   `json:"title"`
	Body     string   `json:"body"`
	WaitsFor []string `json:"waitsFor"`
	Number   int      `json:"-"` // written back by send, 0 before
}

// Blueprint is one blueprint file.
type Blueprint struct {
	Repository string  `json:"repository"`
	Feature    *Issue  `json:"feature"` // nil for a single issue
	Issues     []Issue `json:"issues"`

	// SendID and Sent are written by send: they let a send that failed go on without creating
	// anything twice.
	SendID string `json:"-"`
	Sent   bool   `json:"-"`
}

// Hash names the content a person approves: everything but what send writes back.
func (b *Blueprint) Hash() string {
	raw, err := json.Marshal(b)
	if err != nil {
		panic(err) // only strings and lists
	}
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

// all is every issue in the order send creates them: the parent first.
func (b *Blueprint) all() []*Issue {
	var out []*Issue
	if b.Feature != nil {
		out = append(out, b.Feature)
	}
	for i := range b.Issues {
		out = append(out, &b.Issues[i])
	}
	return out
}

func (b *Blueprint) issue(id string) *Issue {
	for i := range b.Issues {
		if b.Issues[i].ID == id {
			return &b.Issues[i]
		}
	}
	return nil
}

// Load reads and checks a blueprint file.
func Load(path string) (*Blueprint, error) {
	b, _, err := read(path)
	return b, err
}

func read(path string) (*Blueprint, []byte, error) {
	st, err := os.Stat(path)
	if err != nil {
		return nil, nil, err
	}
	if !st.Mode().IsRegular() || st.Size() > maxFile {
		return nil, nil, fmt.Errorf("%s: not a regular file of at most %d MiB", path, maxFile>>20)
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, nil, err
	}
	b, err := parse(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("%s: %w", path, err)
	}
	return b, raw, nil
}

func parse(raw []byte) (*Blueprint, error) {
	if !utf8.Valid(raw) {
		return nil, errors.New("not UTF-8 text")
	}
	v, err := definition.ParseYAML(string(raw))
	if err != nil {
		return nil, err
	}
	m, err := mapping(v, "the top level", topKeys)
	if err != nil {
		return nil, err
	}
	if m["version"] != 1 {
		return nil, errors.New("version must be 1")
	}
	b := &Blueprint{}
	b.Repository, _ = m["repository"].(string)
	if !repoRE.MatchString(b.Repository) {
		return nil, errors.New("repository must be OWNER/NAME")
	}
	if v, ok := m["sendId"]; ok {
		if b.SendID, _ = v.(string); !sendRE.MatchString(b.SendID) {
			return nil, errors.New("sendId is written by kfactory: remove the line")
		}
	}
	if v, ok := m["sent"]; ok {
		if b.Sent, ok = v.(bool); !ok {
			return nil, errors.New("sent must be true or false")
		}
	}
	if v, ok := m["feature"]; ok && v != nil {
		f, err := mapping(v, "feature", []string{"title", "body", "number"})
		if err != nil {
			return nil, err
		}
		b.Feature = &Issue{}
		if err := b.Feature.fill(f, "feature"); err != nil {
			return nil, err
		}
	}
	list, _ := m["issues"].([]any)
	switch {
	case len(list) == 0:
		return nil, errors.New("issues needs at least one issue")
	case b.Feature == nil && len(list) > 1:
		return nil, errors.New("several issues need a feature with a title and a body, which becomes their parent issue")
	case len(list) > maxSubIssues:
		return nil, fmt.Errorf("issues holds %d issues, GitHub allows %d for one parent", len(list), maxSubIssues)
	}
	for n, v := range list {
		where := fmt.Sprintf("issues[%d]", n)
		im, err := mapping(v, where, []string{"id", "title", "body", "waitsFor", "number"})
		if err != nil {
			return nil, err
		}
		var i Issue
		if i.ID, _ = im["id"].(string); !idRE.MatchString(i.ID) {
			return nil, fmt.Errorf("%s: id must be text of at most 40 lower-case letters, digits and dashes", where)
		}
		if b.issue(i.ID) != nil {
			return nil, fmt.Errorf("%s: id %s is used twice", where, i.ID)
		}
		where = "issue " + i.ID
		if err := i.fill(im, where); err != nil {
			return nil, err
		}
		if v, ok := im["waitsFor"]; ok && v != nil {
			waits, isList := v.([]any)
			if !isList {
				return nil, fmt.Errorf("%s: waitsFor must be a list of ids", where)
			}
			for _, w := range waits {
				id, _ := w.(string)
				if id == "" || slices.Contains(i.WaitsFor, id) {
					return nil, fmt.Errorf("%s: waitsFor must list each id once", where)
				}
				i.WaitsFor = append(i.WaitsFor, id)
			}
		}
		b.Issues = append(b.Issues, i)
	}
	numbers := map[int]bool{}
	for _, i := range b.all() {
		if i.Number != 0 && numbers[i.Number] {
			return nil, fmt.Errorf("number %d is used twice", i.Number)
		}
		numbers[i.Number] = true
		if i.Number != 0 && b.SendID == "" {
			return nil, errors.New("an issue has a number but the file has no sendId: remove the number lines to send it as new issues")
		}
	}
	return b, b.graph()
}

func mapping(v any, where string, keys []string) (map[string]any, error) {
	m, ok := v.(map[string]any)
	if !ok {
		return nil, fmt.Errorf("%s must be a mapping", where)
	}
	for k := range m {
		if !slices.Contains(keys, k) {
			return nil, fmt.Errorf("%s: unknown key %q (known: %s)", where, k, strings.Join(keys, ", "))
		}
	}
	return m, nil
}

func (i *Issue) fill(m map[string]any, where string) error {
	title, _ := m["title"].(string)
	i.Title = strings.TrimSpace(title)
	if n := utf8.RuneCountInString(i.Title); n == 0 || n > maxTitle || strings.ContainsFunc(i.Title, unicode.IsControl) {
		return fmt.Errorf("%s: title must be one line of 1 to %d characters", where, maxTitle)
	}
	body, _ := m["body"].(string)
	i.Body = strings.TrimSpace(body)
	if n := utf8.RuneCountInString(i.Body); n == 0 || n > maxBody {
		return fmt.Errorf("%s: body must be text of 1 to %d characters", where, maxBody)
	}
	if strings.ContainsFunc(i.Body, func(r rune) bool { return unicode.IsControl(r) && r != '\n' && r != '\t' }) {
		return fmt.Errorf("%s: body holds a control character", where)
	}
	if strings.Contains(i.Body, markerPrefix) {
		return fmt.Errorf("%s: body must not hold the marker %q", where, markerPrefix)
	}
	if v, ok := m["number"]; ok && v != nil {
		n, isInt := v.(int)
		if !isInt || n < 1 {
			return fmt.Errorf("%s: number is the issue number kfactory writes: remove the line", where)
		}
		i.Number = n
	}
	return nil
}

// graph checks that waitsFor names known issues and has no cycle.
func (b *Blueprint) graph() error {
	for _, i := range b.Issues {
		for _, w := range i.WaitsFor {
			if b.issue(w) == nil {
				return fmt.Errorf("issue %s: waitsFor names %s, which is not an issue of this blueprint", i.ID, w)
			}
		}
	}
	state := map[string]int{} // 1: on the path, 2: done
	var path []string
	var visit func(id string) error
	visit = func(id string) error {
		switch state[id] {
		case 1:
			loop := append(slices.Clone(path[slices.Index(path, id):]), id)
			return fmt.Errorf("circular dependency: %s", strings.Join(loop, " waits for "))
		case 2:
			return nil
		}
		state[id] = 1
		path = append(path, id)
		for _, w := range b.issue(id).WaitsFor {
			if err := visit(w); err != nil {
				return err
			}
		}
		path = path[:len(path)-1]
		state[id] = 2
		return nil
	}
	for _, i := range b.Issues {
		if err := visit(i.ID); err != nil {
			return err
		}
	}
	return nil
}

// layers is the depth of each issue in the dependency graph, by position in Issues.
func (b *Blueprint) layers() []int {
	depth := map[string]int{}
	var of func(id string) int
	of = func(id string) int {
		if d, ok := depth[id]; ok {
			return d
		}
		d := 0
		for _, w := range b.issue(id).WaitsFor {
			d = max(d, of(w)+1)
		}
		depth[id] = d
		return d
	}
	out := make([]int, len(b.Issues))
	for n, i := range b.Issues {
		out[n] = of(i.ID)
	}
	return out
}

var errChanged = errors.New("the blueprint file changed since it was shown: look at it again before you send it")

// record writes what send learned (the numbers, the send id, sent) into the file. Nothing else
// changes: lines are added, and only a file whose layout does not allow that is written anew.
func (b *Blueprint) record(path string) error {
	real, err := filepath.EvalSymlinks(path)
	if err != nil {
		return err
	}
	now, raw, err := read(real)
	if err != nil {
		return err
	}
	if now.Hash() != b.Hash() {
		return errChanged
	}
	if !b.follows(now) {
		return fmt.Errorf("%s holds the numbers of another send: look at GitHub before you send it again", path)
	}
	for _, edit := range []func([]byte) ([]byte, error){b.addLines, b.encode} {
		text, err := edit(raw)
		if err != nil {
			continue
		}
		if got, err := parse(text); err == nil && got.same(b) {
			return replaceFile(real, text)
		}
	}
	return fmt.Errorf("%s: the issue numbers cannot be written back", path)
}

// follows is whether b only adds to what an earlier send wrote into now.
func (b *Blueprint) follows(now *Blueprint) bool {
	if now.SendID != "" && now.SendID != b.SendID || now.Sent && !b.Sent {
		return false
	}
	mine := b.all()
	for n, i := range now.all() {
		if i.Number != 0 && i.Number != mine[n].Number {
			return false
		}
	}
	return true
}

func (b *Blueprint) same(o *Blueprint) bool {
	if b.Hash() != o.Hash() || b.SendID != o.SendID || b.Sent != o.Sent {
		return false
	}
	x, y := b.all(), o.all()
	for n := range x {
		if x[n].Number != y[n].Number {
			return false
		}
	}
	return true
}

// value is the value node of a key in a mapping node.
func value(m *yaml.Node, key string) *yaml.Node {
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

func document(raw []byte) (doc, top, feature *yaml.Node, issues []*yaml.Node, err error) {
	doc = new(yaml.Node)
	if err := yaml.Unmarshal(raw, doc); err != nil || len(doc.Content) != 1 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, nil, nil, nil, errors.New("not a YAML mapping")
	}
	top = doc.Content[0]
	list := value(top, "issues")
	if list == nil {
		return nil, nil, nil, nil, errors.New("no issues")
	}
	return doc, top, value(top, "feature"), list.Content, nil
}

// addLines inserts the new keys as lines: at the top of the file and of the feature, and below
// the id of an issue. A "number:" without a value is filled in where it is.
func (b *Blueprint) addLines(raw []byte) ([]byte, error) {
	_, top, feature, issues, err := document(raw)
	if err != nil {
		return nil, err
	}
	lines := strings.SplitAfter(string(raw), "\n")
	end := "\n"
	if strings.HasSuffix(lines[0], "\r\n") {
		end = "\r\n"
	}
	before := map[int]string{} // line index -> text put before it
	add := func(line, column int, text string) {
		before[line] += strings.Repeat(" ", column-1) + text + end
	}
	first := func(m *yaml.Node) (int, int) { return m.Content[0].Line - 1, m.Content[0].Column }
	number := func(m *yaml.Node, line, column, n int) {
		if v := value(m, "number"); v == nil {
			add(line, column, fmt.Sprintf("number: %d", n))
		} else if v.Tag == "!!null" {
			for k := 0; k < len(m.Content); k += 2 {
				if key := m.Content[k]; key.Value == "number" {
					lines[key.Line-1] = emptyRE.ReplaceAllString(lines[key.Line-1], fmt.Sprintf("${1} %d${2}", n))
				}
			}
		}
	}
	if b.SendID != "" && value(top, "sendId") == nil {
		l, c := first(top)
		add(l, c, "sendId: "+b.SendID+" # written by kfactory blueprint, to resume a send")
	}
	if b.Sent && value(top, "sent") == nil {
		l, c := first(top)
		add(l, c, "sent: true")
	}
	if b.Feature != nil && b.Feature.Number != 0 {
		l, c := first(feature)
		number(feature, l, c, b.Feature.Number)
	}
	for n, i := range b.Issues {
		if i.Number != 0 {
			_, c := first(issues[n])
			number(issues[n], value(issues[n], "id").Line, c, i.Number)
		}
	}
	var out strings.Builder
	for n := 0; n <= len(lines); n++ {
		if text := before[n]; text != "" {
			if out.Len() > 0 && !strings.HasSuffix(out.String(), "\n") {
				out.WriteString(end)
			}
			out.WriteString(text)
		}
		if n < len(lines) {
			out.WriteString(lines[n])
		}
	}
	return []byte(out.String()), nil
}

// encode is the fallback for a layout without room for lines, such as {a: b}.
func (b *Blueprint) encode(raw []byte) ([]byte, error) {
	doc, top, feature, issues, err := document(raw)
	if err != nil {
		return nil, err
	}
	set := func(m *yaml.Node, key, tag, text string) {
		if v := value(m, key); v != nil {
			if v.Tag == "!!null" { // never over a number that is there
				v.Kind, v.Tag, v.Value = yaml.ScalarNode, tag, text
			}
			return
		}
		m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
			&yaml.Node{Kind: yaml.ScalarNode, Tag: tag, Value: text})
	}
	if b.SendID != "" {
		set(top, "sendId", "!!str", b.SendID)
	}
	if b.Sent {
		set(top, "sent", "!!bool", "true")
	}
	if b.Feature != nil && b.Feature.Number != 0 {
		set(feature, "number", "!!int", fmt.Sprint(b.Feature.Number))
	}
	for n, i := range b.Issues {
		if i.Number != 0 {
			set(issues[n], "number", "!!int", fmt.Sprint(i.Number))
		}
	}
	var out bytes.Buffer
	enc := yaml.NewEncoder(&out)
	enc.SetIndent(2)
	if err := errors.Join(enc.Encode(doc), enc.Close()); err != nil {
		return nil, err
	}
	return out.Bytes(), nil
}

// replaceFile writes the file in one step, so a stop in between leaves the old one.
func replaceFile(path string, data []byte) error {
	mode := os.FileMode(0600)
	if st, err := os.Stat(path); err == nil {
		mode = st.Mode().Perm()
	}
	f, err := os.CreateTemp(filepath.Dir(path), ".blueprint-*")
	if err != nil {
		return err
	}
	defer os.Remove(f.Name()) // gone after the rename
	_, err = f.Write(data)
	if err = errors.Join(err, f.Chmod(mode), f.Sync(), f.Close()); err != nil {
		return err
	}
	return os.Rename(f.Name(), path)
}
