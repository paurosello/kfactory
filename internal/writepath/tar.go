package writepath

import (
	"archive/tar"
	"bytes"
	"fmt"
	"io"
	"regexp"
	"sort"
	"strings"
	"unicode/utf8"
)

var shaRE = regexp.MustCompile(`^[0-9a-f]{40}$`)

const metaPrefix = ".kfactory-submit/"

var metaNames = map[string]bool{"title": true, "description": true, "deleted": true, "base": true}

// Submission is a parsed submit tar.
type Submission struct {
	Title       string
	Description string
	Deleted     []string          // in the order of the deleted list
	Base        map[string]string // path -> blob sha
	BaseOrder   []string          // the base list's paths in their order
	Files       map[string][]byte // path -> new content
}

// CheckPath returns why a path is not allowed, or "".
func CheckPath(p string) string {
	if p == "" {
		return "empty path"
	}
	if strings.HasPrefix(p, "/") {
		return "absolute path"
	}
	for _, c := range p {
		if c == '\\' || c < 32 || c == 127 {
			return "backslash or control character in the path"
		}
	}
	parts := strings.Split(p, "/")
	for _, s := range parts {
		if s == "" || s == "." || s == ".." {
			return "empty, '.' or '..' segment"
		}
	}
	for _, s := range parts {
		if s == ".git" {
			return "path inside .git"
		}
	}
	if strings.HasPrefix(p, ".github/workflows/") {
		return "workflow files cannot be changed by the factory"
	}
	return ""
}

func text(data []byte, what string) (string, error) {
	if !utf8.Valid(data) {
		return "", &WriteError{Status: 400, Message: what + " is not UTF-8"}
	}
	return string(data), nil
}

// member is one tar header, with its content for regular files.
type member struct {
	hdr     *tar.Header
	data    []byte
	tooBig  bool // claims more bytes than the archive holds
	dataErr bool // the content could not be read
}

// members lists the archive's members: a bad header at the very start means the body is not a tar
// archive; a bad or missing header later ends the list. A member that claims more bytes than the
// archive holds ends the list too (no next header can be found), and is refused by the caller.
func members(body []byte) ([]member, error) {
	notTar := &WriteError{Status: 400, Message: "the body is not a tar archive"}
	tr := tar.NewReader(bytes.NewReader(body))
	var out []member
	for {
		hdr, err := tr.Next()
		if err == io.EOF {
			break
		}
		if err != nil {
			if len(out) == 0 {
				return nil, notTar
			}
			break
		}
		if hdr.Typeflag == tar.TypeXGlobalHeader {
			continue // a global pax header holds settings, not a member
		}
		m := member{hdr: hdr}
		if hdr.Size > int64(len(body)) {
			m.tooBig = true
			out = append(out, m)
			break
		}
		if isReg(hdr) && !isSparse(hdr) {
			data, err := io.ReadAll(tr)
			if err != nil {
				m.dataErr = true
			}
			m.data = data
		}
		out = append(out, m)
	}
	if len(out) == 0 {
		// an empty body, or one that starts with an end-of-archive block, is not an archive
		return nil, notTar
	}
	return out, nil
}

func isReg(h *tar.Header) bool {
	switch h.Typeflag {
	case tar.TypeReg, tar.TypeRegA, tar.TypeCont, tar.TypeGNUSparse:
		return true
	}
	return false
}

func isSparse(h *tar.Header) bool {
	if h.Typeflag == tar.TypeGNUSparse {
		return true
	}
	for k := range h.PAXRecords {
		if strings.HasPrefix(k, "GNU.sparse.") {
			return true
		}
	}
	return false
}

// ParseTar reads the submit layout. Every refusal is a *WriteError with status 400.
func ParseTar(body []byte) (*Submission, error) {
	ms, err := members(body)
	if err != nil {
		return nil, err
	}
	meta := map[string][]byte{}
	files := map[string][]byte{}
	seen := map[string]bool{}
	for _, m := range ms {
		name := m.hdr.Name
		for strings.HasPrefix(name, "./") {
			name = name[2:]
		}
		if m.hdr.Typeflag == tar.TypeDir {
			continue
		}
		if !isReg(m.hdr) || isSparse(m.hdr) {
			return nil, &WriteError{Status: 400, Message: name + ": only regular files can be submitted (no links, devices or sparse files)"}
		}
		if m.tooBig {
			return nil, &WriteError{Status: 400, Message: name + ": claims more bytes than the archive holds"}
		}
		if seen[name] {
			return nil, &WriteError{Status: 400, Message: name + " appears twice in the archive"}
		}
		seen[name] = true
		if m.dataErr {
			return nil, &WriteError{Status: 400, Message: "the body is not a tar archive"}
		}
		data := m.data
		if data == nil {
			data = []byte{}
		}
		switch {
		case strings.HasPrefix(name, metaPrefix) && metaNames[name[len(metaPrefix):]]:
			meta[name[len(metaPrefix):]] = data
		case strings.HasPrefix(name, "files/"):
			p := name[len("files/"):]
			if why := CheckPath(p); why != "" {
				return nil, &WriteError{Status: 400, Message: p + ": " + why, Files: []string{p}}
			}
			files[p] = data
		default:
			return nil, &WriteError{Status: 400, Message: name + ": not part of the submit layout"}
		}
	}
	for _, k := range []string{"title", "description"} {
		if _, ok := meta[k]; !ok {
			return nil, &WriteError{Status: 400, Message: ".kfactory-submit/" + k + " is missing"}
		}
	}
	title, err := text(meta["title"], "the title")
	if err != nil {
		return nil, err
	}
	title = strings.TrimRight(title, "\n")
	description, err := text(meta["description"], "the description")
	if err != nil {
		return nil, err
	}
	deletedText, err := text(meta["deleted"], "the deleted list")
	if err != nil {
		return nil, err
	}
	var deleted []string
	for _, ln := range strings.Split(deletedText, "\n") {
		if ln != "" {
			deleted = append(deleted, ln)
		}
	}
	baseText, err := text(meta["base"], "the base list")
	if err != nil {
		return nil, err
	}
	base := map[string]string{}
	var baseOrder []string
	for _, ln := range strings.Split(baseText, "\n") {
		if ln == "" {
			continue
		}
		sha, p, sep := strings.Cut(ln, "\t")
		if !sep || !shaRE.MatchString(sha) {
			return nil, &WriteError{Status: 400, Message: "the base list has a line that is not '<blob sha>\\t<path>'"}
		}
		if _, dup := base[p]; dup {
			return nil, &WriteError{Status: 400, Message: p + " appears twice in the base list", Files: []string{p}}
		}
		base[p] = sha
		baseOrder = append(baseOrder, p)
	}
	for _, p := range append(append([]string{}, deleted...), baseOrder...) {
		if why := CheckPath(p); why != "" {
			return nil, &WriteError{Status: 400, Message: p + ": " + why, Files: []string{p}}
		}
	}
	delSet := map[string]bool{}
	for _, p := range deleted {
		delSet[p] = true
	}
	if len(delSet) != len(deleted) {
		return nil, &WriteError{Status: 400, Message: "a path appears twice in the deleted list"}
	}
	var both, noBase, stray []string
	for p := range delSet {
		if _, ok := files[p]; ok {
			both = append(both, p)
		}
		if _, ok := base[p]; !ok {
			noBase = append(noBase, p)
		}
	}
	for p := range base {
		if _, ok := files[p]; !ok && !delSet[p] {
			stray = append(stray, p)
		}
	}
	sort.Strings(both)
	sort.Strings(noBase)
	sort.Strings(stray)
	if len(both) > 0 {
		return nil, &WriteError{Status: 400, Message: "paths both changed and deleted: " + strings.Join(both, ", "), Files: both}
	}
	if len(noBase) > 0 {
		return nil, &WriteError{Status: 400, Message: "deleted paths without a base entry: " + strings.Join(noBase, ", "), Files: noBase}
	}
	if len(stray) > 0 {
		return nil, &WriteError{Status: 400, Message: "base entries for paths that are neither changed nor deleted: " + strings.Join(stray, ", "), Files: stray}
	}
	return &Submission{Title: title, Description: description, Deleted: deleted, Base: base, BaseOrder: baseOrder, Files: files}, nil
}

func checkLimits(sub *Submission, lim Limits) error {
	title := sub.Title
	if strings.TrimSpace(title) == "" || strings.ContainsAny(title, "\n\r") {
		return &WriteError{Status: 400, Message: "the title must be one non-empty line"}
	}
	if n := utf8.RuneCountInString(title); n > lim.MaxTitle {
		return &WriteError{Status: 400, Message: fmt.Sprintf("the title is %d characters; the limit is %d", n, lim.MaxTitle)}
	}
	if n := utf8.RuneCountInString(sub.Description); n > lim.MaxDescription {
		return &WriteError{Status: 400, Message: fmt.Sprintf("the description is %d characters; the limit is %d", n, lim.MaxDescription)}
	}
	count := len(sub.Files) + len(sub.Deleted)
	if count == 0 {
		return &WriteError{Status: 400, Message: "the change adds, modifies or deletes no file"}
	}
	if count > lim.MaxFiles {
		return &WriteError{Status: 413, Message: fmt.Sprintf("%d files changed; the limit is %d", count, lim.MaxFiles)}
	}
	size := 0
	for _, v := range sub.Files {
		size += len(v)
	}
	if size > lim.MaxBytes {
		return &WriteError{Status: 413, Message: fmt.Sprintf("%d bytes of file content; the limit is %d", size, lim.MaxBytes)}
	}
	if strings.Contains(sub.Description, markerStart) {
		return &WriteError{Status: 400, Message: "the description contains a marker of the factory's (" + markerStart + "); leave it out"}
	}
	if leaked := Forbidden(title+"\n"+sub.Description, lim.Forbidden); len(leaked) > 0 {
		return &WriteError{Status: 400, Message: "the title or description mentions details of the factory's environment (" +
			strings.Join(leaked, ", ") + "); write only about the change"}
	}
	return nil
}

// Forbidden returns the words of list that text contains, case ignored, in list order.
func Forbidden(text string, list []string) []string {
	low := strings.ToLower(text)
	var out []string
	for _, w := range list {
		if strings.Contains(low, strings.ToLower(w)) {
			out = append(out, w)
		}
	}
	return out
}
