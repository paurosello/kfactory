package controller

import (
	"github.com/paurosello/kfactory/internal/definition"

	"errors"
	"fmt"
	"net/url"
)

// The definition (contract section 13): read at the default branch head when it moved,
// published to the ConfigMap kfactory-definition under the repository's key, adopted only once that write succeeded, and
// reported as the commit status kfactory/definition on that head.

// defState is the controller's memory of the definition.
type defState struct {
	definition      *Def   // the definition in force: the last valid one
	definitionOK    bool   // false while the default branch head's definition is invalid
	definitionHead  string // the default branch head the definition was read at
	published       string // the definition text last written to the ConfigMap
	definitionRetry bool   // a valid definition could not be published: read it again soon
}

// defKey is this repository's key in the ConfigMap kfactory-definition.
func (c *Controller) defKey() string { return definition.Key(c.cfg.Repo) }

// errInvalid marks an invalid definition, as opposed to a failure to read it.
type errInvalid struct{ msg string }

func (e *errInvalid) Error() string { return e.msg }

func invalid(err error) bool {
	var e *errInvalid
	return errors.As(err, &e)
}

// readerAt is read(path) for the definition loader: a file's text at the commit, found false
// when it is absent there. Any other answer is an error, so a GitHub error is never taken for a
// missing file (that would make the definition invalid). Text that is not UTF-8 makes the
// definition invalid.
func (c *Controller) readerAt(ref string) func(string) (string, bool, error) {
	return func(filePath string) (string, bool, error) {
		status, answer, err := c.ghCall("GET", fmt.Sprintf("/repos/%s/contents/%s?ref=%s", c.cfg.Repo, escapeFilePath(filePath), ref), nil, "")
		if err != nil {
			return "", false, err
		}
		if status == 404 {
			return "", false, nil
		}
		if status >= 300 {
			return "", false, fmt.Errorf("GitHub contents %s@%s: %d %s", filePath, truncate(ref, 8), status, str(answer["message"]))
		}
		if t, ok := answer["type"]; ok && str(t) != "file" {
			return "", false, nil // a directory of that name is not the file
		}
		raw, err := decodeContent(str(answer["content"]))
		if err != nil || !validUTF8(raw) {
			return "", false, &errInvalid{filePath + ": not UTF-8 text"}
		}
		return string(raw), true, nil
	}
}

// publishedDefinition is the definition last published to the ConfigMap (the last valid one
// before a restart), or nil.
func (c *Controller) publishedDefinition() *Def {
	data, found, err := c.kube.GetConfigMap(definition.ConfigMap)
	if err == nil && found && data[c.defKey()] != "" {
		var d *Def
		d, err = loadsDefinition(data[c.defKey()])
		if err == nil {
			c.published = data[c.defKey()]
			c.logf(fmt.Sprintf("definition in force: the one last published (%s)", definitionSource(d)))
			return d
		}
	}
	if err != nil {
		c.logf(fmt.Sprintf("reading ConfigMap %s failed: %v", definition.ConfigMap, err))
	}
	return nil
}

// publishDefinition writes the definition to its key in the ConfigMap the MCP server reads, only when it changed.
func (c *Controller) publishDefinition(d *Def) error {
	text, err := dumpDefinition(d)
	if err != nil {
		return err
	}
	return c.ensurePublished(text, d)
}

func (c *Controller) ensurePublished(text string, d *Def) error {
	current, found, err := c.kube.GetConfigMap(definition.ConfigMap)
	if err != nil {
		return err
	}
	if !found || current[c.defKey()] != text {
		if err := c.kube.PutConfigMap(definition.ConfigMap, map[string]string{c.defKey(): text}); err != nil {
			return err
		}
		c.logf(fmt.Sprintf("ConfigMap %s updated: %s", definition.ConfigMap, definitionSource(d)))
	}
	c.published = text
	return nil
}

// setDefinitionStatus sets kfactory/definition on the default branch head (merger token),
// unless it already says so.
func (c *Controller) setDefinitionStatus(head, state, description string) error {
	description = truncate(description, 140)
	statuses, err := c.latestStatuses(head)
	if err != nil {
		return err
	}
	if s, ok := statuses[cDefinition]; ok && s.Creator.Login != "" && s.Creator.Login == c.logins["merger"] && s.State == state && s.Description == description {
		return nil
	}
	return c.github("POST", fmt.Sprintf("/repos/%s/statuses/%s", c.cfg.Repo, head),
		map[string]any{"state": state, "context": cDefinition, "description": description}, c.tokens["merger"], nil)
}

// errMissingDefinition is the invalid definition of a repository without .kfactory/factory.yaml.
var errMissingDefinition = &errInvalid{definitionPath + "/factory.yaml: missing; run kfactory init to create the definition"}

// loadDefinition runs once per pass: the definition at the default branch head, read again only
// when the head moved. Valid: it is in force, published, and kfactory/definition is success.
// Invalid (a missing .kfactory/factory.yaml included): the last valid one stays in force for
// issues in flight, no new issue starts, and kfactory/definition is failure with the message. A GitHub error fails and changes nothing.
func (c *Controller) loadDefinition() error {
	c.definitionRetry = false
	info, err := c.repoInfo()
	if err != nil {
		return err
	}
	var commit Commit
	if err := c.cachedInto(fmt.Sprintf("/repos/%s/commits/%s", c.cfg.Repo, url.PathEscape(info.DefaultBranch)), &commit); err != nil {
		return err
	}
	head := commit.SHA
	if head == c.definitionHead {
		if c.definition != nil && c.published != "" {
			return c.ensurePublished(c.published, c.definition)
		}
		return nil
	}
	read := c.readerAt(head)
	d, err := func() (*Def, error) {
		d, err := loadRepoDefinition(read)
		if err != nil {
			return nil, err
		}
		if d == nil {
			return nil, errMissingDefinition
		}
		sha := head
		d.Source.SHA = &sha
		return d, nil
	}()
	if err != nil && !invalid(err) {
		return err
	}
	if err != nil {
		msg := oneLine(err.Error())
		c.logf(fmt.Sprintf("%s: definition at %s is invalid, no new issue starts: %s", c.cfg.Repo, truncate(head, 8), msg))
		c.definitionOK = false
		if c.definition == nil {
			c.definition = c.publishedDefinition()
		}
		if err := c.setDefinitionStatus(head, "failure", msg); err != nil {
			return err
		}
		c.definitionHead = head
		return nil
	}
	// Published before it is adopted: the MCP server reads only the ConfigMap, so the controller
	// must not run a definition the server does not have. A failed write keeps the one in force
	// and leaves this head unread, so the next pass tries again.
	if err := c.publishDefinition(d); err != nil {
		kept := "none yet"
		if c.definition != nil {
			kept = definitionSource(c.definition)
		}
		c.logf(fmt.Sprintf("%s: definition at %s is valid but publishing it to ConfigMap %s failed, "+
			"so it is not adopted; the one in force is kept (%s): %v", c.cfg.Repo, truncate(head, 8), definition.ConfigMap, kept, err))
		c.definitionRetry = true
		return nil
	}
	c.definition, c.definitionOK = d, true
	if err := c.setDefinitionStatus(head, "success", "valid: "+d.Source.Kind); err != nil {
		return err
	}
	c.logf(fmt.Sprintf("%s: definition at %s: %s", c.cfg.Repo, truncate(head, 8), definitionSource(d)))
	c.definitionHead = head
	return nil
}
