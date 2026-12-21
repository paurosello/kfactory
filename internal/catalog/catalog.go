// Package catalog reads the same Markdown index at generation time and at runtime.
package catalog

import (
	"bytes"
	"fmt"
	"io/fs"
	"path"
	"strings"
	"unicode"

	"github.com/yuin/goldmark"
	"github.com/yuin/goldmark/ast"
	"github.com/yuin/goldmark/text"
)

type Topic struct {
	ID    string `json:"id"`
	Title string `json:"title"`
	Path  string `json:"source"`
}

func Index(data []byte) ([]Topic, error) {
	var topics []Topic
	seen := map[string]bool{}
	root := goldmark.DefaultParser().Parse(text.NewReader(data))
	err := ast.Walk(root, func(n ast.Node, in bool) (ast.WalkStatus, error) {
		l, ok := n.(*ast.Link)
		if !ok || !in {
			return ast.WalkContinue, nil
		}
		file := strings.TrimPrefix(string(l.Destination), "https://raw.githubusercontent.com/paurosello/kfactory/main/")
		if !fs.ValidPath(file) || strings.ContainsAny(file, ":*?[\\") {
			return ast.WalkStop, fmt.Errorf("expected a repository document: %s", file)
		}
		id := strings.ToLower(strings.TrimSuffix(path.Base(file), path.Ext(file)))
		if id == "readme" && path.Dir(file) != "." {
			id = path.Base(path.Dir(file))
		}
		if seen[id] {
			return ast.WalkStop, fmt.Errorf("duplicate topic %s", id)
		}
		seen[id] = true
		topics = append(topics, Topic{id, string(l.Text(data)), file})
		return ast.WalkContinue, nil
	})
	if err == nil && len(topics) == 0 {
		return nil, fmt.Errorf("empty llms.txt")
	}
	return topics, err
}

type Section struct {
	ID         string `json:"id"`
	Title      string `json:"title"`
	Start, End int    `json:"-"`
}

func Sections(data []byte) []Section {
	// Hugo front matter is metadata, not a setext heading. Keep byte offsets
	// relative to the original document for lossless section retrieval.
	offset := 0
	if bytes.HasPrefix(data, []byte("---\n")) {
		if end := bytes.Index(data[4:], []byte("\n---\n")); end >= 0 {
			offset = 4 + end + 5
		}
	}
	var result []Section
	var levels []int
	used := map[string]bool{}
	root := goldmark.DefaultParser().Parse(text.NewReader(data[offset:]))
	for n := root.FirstChild(); n != nil; n = n.NextSibling() {
		h, ok := n.(*ast.Heading)
		if !ok || h.Lines().Len() == 0 {
			continue
		}
		title := string(h.Text(data[offset:]))
		base := strings.Join(strings.FieldsFunc(strings.ToLower(title), func(r rune) bool { return !unicode.IsLetter(r) && !unicode.IsDigit(r) }), "-")
		if base == "" {
			base = "section"
		}
		id := base
		for i := 2; used[id]; i++ {
			id = fmt.Sprintf("%s-%d", base, i)
		}
		used[id] = true
		start := bytes.LastIndexByte(data[:offset+h.Lines().At(0).Start], '\n') + 1
		for i := len(result) - 1; i >= 0 && levels[i] >= h.Level; i-- {
			if result[i].End == len(data) {
				result[i].End = start
			}
		}
		result = append(result, Section{id, title, start, len(data)})
		levels = append(levels, h.Level)
	}
	return result
}
