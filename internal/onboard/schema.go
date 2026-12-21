package onboard

import (
	"fmt"
	"slices"

	"github.com/google/jsonschema-go/jsonschema"
	"github.com/paurosello/kfactory/internal/definition"
)

// Schema describes the two agent responses. The resolved summary projects
// the controller definition without its provenance and full role prompts.
func Schema(name string) (*jsonschema.Schema, error) {
	switch name {
	case "find":
		return jsonschema.For[searchResult](nil)
	case "onboard":
		s, err := jsonschema.For[report](nil)
		if err != nil {
			return nil, err
		}
		d, err := jsonschema.For[definition.Definition](nil)
		if err != nil {
			return nil, err
		}
		for _, k := range []string{"source", "roles"} {
			delete(d.Properties, k)
			d.Required = slices.DeleteFunc(d.Required, func(v string) bool { return v == k })
		}
		for _, k := range []string{"gate", "route"} {
			d.Properties["stages"].Properties[k] = &jsonschema.Schema{Types: []string{"string", "null"}}
		}
		s.Properties["effective"] = d
		return s, nil
	default:
		return nil, fmt.Errorf("expected schema onboard or schema find")
	}
}
