// Package configcmd prints the effective repository definition before install-time
// AgentTemplate bindings or gateway substitutions. A repository without .kfactory/factory.yaml
// has no definition: the command fails and points to kfactory init.
package configcmd

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"strings"

	"github.com/paurosello/kfactory/internal/definition"
	"github.com/paurosello/kfactory/internal/validate"
)

func Main(args []string, out, errOut io.Writer) int {
	if len(args) < 1 || args[0] != "resolve" || len(args) > 2 || len(args) == 2 && strings.HasPrefix(args[1], "-") {
		fmt.Fprintln(errOut, "usage: kfactory config resolve [root]")
		return 2
	}
	root := "."
	if len(args) == 2 {
		root = args[1]
	}
	d, err := validate.Load(root)
	if err == nil {
		var buf bytes.Buffer
		err = json.Indent(&buf, []byte(definition.Dumps(d)), "", "  ")
		if err == nil {
			_, err = fmt.Fprintln(out, buf.String())
		}
	}
	if err != nil {
		fmt.Fprintln(errOut, err)
		return 1
	}
	return 0
}
