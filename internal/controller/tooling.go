package controller

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"strings"
)

// toolingRuntimes are the Harness runtimes a definition's tooling image can replace, in the order
// a Harness spec is checked for them. A byo Harness has no built-in runtime and keeps its image.
var toolingRuntimes = []string{"claude", "codex", "kagent"}

const (
	toolingHarnessPrefix = "kfactory-tools-"
	lToolingBase         = "kfactory.dev/tooling-base"
	aToolingImage        = "kfactory.dev/tooling-image"
)

// toolingAllowed reports whether the install lets an image run as a step's sandbox: its repository
// (the part before @sha256:) is an allowed prefix or lies under one, on a path boundary, so
// ghcr.io/org does not admit ghcr.io/org-other.
func (cfg *Config) toolingAllowed(image string) bool {
	repo, _, _ := strings.Cut(image, "@")
	for _, p := range cfg.ToolingImages {
		p = strings.TrimSuffix(p, "/")
		if repo == p || strings.HasPrefix(repo, p+"/") {
			return true
		}
	}
	return false
}

// toolingHarness is the Harness a step runs on once the definition's tooling is applied to base,
// the Harness the step would otherwise run on. When the definition names a tooling image for the
// runtime base runs and the install allows it, that is a copy of base with the image as its
// workload, kfactory-tools-<hash of base, its spec and image>, created on first use and shared by
// every step and repository with the same base and image. Otherwise it is base itself. Without an
// allowed image it makes no Kubernetes call: the install then grants no access to Harnesses.
func (c *Controller) toolingHarness(base string, d *Def, issueRef string) (string, error) {
	if d == nil || d.Tooling == nil || len(d.Tooling.Images) == 0 {
		return base, nil
	}
	anyAllowed := false
	for _, image := range d.Tooling.Images {
		anyAllowed = anyAllowed || c.cfg.toolingAllowed(image)
	}
	if !anyAllowed {
		c.logf(fmt.Sprintf("%s: no tooling image of the definition is among the install's allowed tooling images (tooling.allowedImages); the step runs on Harness %s",
			issueRef, base))
		return base, nil
	}
	obj, found, err := c.kube.GetHarness(base)
	if err != nil {
		return "", err
	}
	if !found {
		return base, nil // the Agent names base and reports it missing, as without tooling
	}
	spec, _ := obj["spec"].(map[string]any)
	runtime := ""
	for _, r := range toolingRuntimes {
		if _, ok := spec[r]; ok {
			runtime = r
			break
		}
	}
	image := d.Tooling.Images[runtime]
	if runtime == "" || image == "" {
		return base, nil
	}
	if !c.cfg.toolingAllowed(image) {
		c.logf(fmt.Sprintf("%s: tooling image %s (%s) is not among the install's allowed tooling images; the step runs on Harness %s",
			issueRef, image, runtime, base))
		return base, nil
	}
	var clone map[string]any
	raw, err := json.Marshal(spec) // map keys sorted: the same spec gives the same bytes
	if err != nil {
		return "", err
	}
	name := toolingHarnessName(base, raw, image)
	if err := json.Unmarshal(raw, &clone); err != nil {
		return "", err
	}
	// The tooling image is the runtime image with the project's tools added: it replaces the
	// runtime image and keeps the runtime's own command (claude and codex accept no other).
	clone["workload"] = map[string]any{"image": image}
	created, err := c.kube.CreateHarness(map[string]any{"apiVersion": "api.kagent.dev/v1alpha3", "kind": "Harness",
		"metadata": map[string]any{"name": name, "namespace": c.cfg.Namespace,
			"labels":      map[string]any{lName: "kfactory", lToolingBase: base},
			"annotations": map[string]any{aToolingImage: image}},
		"spec": clone})
	if err != nil {
		return "", err
	}
	if created {
		c.logf(fmt.Sprintf("%s: Harness %s created from %s with tooling image %s", issueRef, name, base, image))
	}
	return name, nil
}

// toolingHarnessName is the name of base's copy with image: the same for every step and repository
// that has that base and image, and a new one when the base's spec or the image changes, since a
// copy is never patched.
func toolingHarnessName(base string, spec []byte, image string) string {
	sum := sha256.Sum256([]byte(base + "\n" + string(spec) + "\n" + image))
	return toolingHarnessPrefix + hex.EncodeToString(sum[:])[:12]
}
