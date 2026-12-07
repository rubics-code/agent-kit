// Command kit is the Kit's tool for developers.
//
//	go run ./cmd/kit catalog        the catalog of tool groups, as Markdown
//	go run ./cmd/kit catalog -json  the same catalog, as JSON
//
// The catalog lists each registered group, and each tool with its access and
// the scopes that a caller needs. docs/catalog.md is this output. A test
// fails when that file is not current.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"

	_ "github.com/rubics-code/agent-kit/kit/groups/all"
	"github.com/rubics-code/agent-kit/kit/registry"
)

const usage = `Usage:
  kit catalog [-json]   list the tool groups and their tools
`

func main() {
	if err := run(os.Args[1:], os.Stdout); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
}

func run(args []string, out io.Writer) error {
	if len(args) == 0 {
		return fmt.Errorf("no command\n%s", usage)
	}
	switch args[0] {
	case "catalog":
		fs := flag.NewFlagSet("catalog", flag.ContinueOnError)
		asJSON := fs.Bool("json", false, "write JSON, not Markdown")
		if err := fs.Parse(args[1:]); err != nil {
			return err
		}
		cat, err := Build(registry.All())
		if err != nil {
			return err
		}
		if *asJSON {
			return cat.JSON(out)
		}
		return cat.Markdown(out)
	default:
		return fmt.Errorf("unknown command %q\n%s", args[0], usage)
	}
}
