// Command swaggen regenerates the Swagger documents under docs/.
//
// Why this exists: the usual way is `swag init ...` (see `make docs`), but the
// swag CLI is not vendored — installing it needs network access to pull its
// own dependencies (urfave/cli). This command calls the same generator
// library (github.com/swaggo/swag/gen, pinned in go.mod) directly, so a
// machine without the CLI can still regenerate the docs offline.
//
// The configuration below mirrors what the CLI would do for this repo:
//
//   - SearchDir cmd/server + MainAPIFile main.go: the routes are registered
//     from cmd/server; everything else (internal packages) is picked up as a
//     dependency.
//   - ParseDependency 3 ("parse all"): models *and* operations of the
//     dependency packages. Level 1 (the CLI's --parseDependency) only parses
//     models, which silently drops the enum definitions.
//   - ParseInternal + ParseGoList: internal packages are part of the graph,
//     and `go list -deps` is the only resolver that works here (the
//     depth-based resolver asks for the package name of the repo root, which
//     has no Go files).
//   - PropNamingStrategy snakecase: the API's JSON fields are snake_case, so
//     the document should show the real field names.
//
// Two differences from the old generated document, both caused by the pinned
// swag v1.16.6 (the previous document was produced by an older swag):
//
//   - Definitions are named by short package name (errors.ErrorCode) instead
//     of the full import path (github_com_Tencent_WeKnora_internal_errors.ErrorCode).
//   - Parameter paths use the same names, but the definition set is keyed
//     differently.
//
// The contract test in docs/swagger_contract_test.go looks the error-code
// definition up by suffix for exactly this reason.
package main

import (
	"fmt"
	"os"

	"github.com/swaggo/swag/gen"
)

func main() {
	cfg := &gen.Config{
		SearchDir:          "cmd/server",
		MainAPIFile:        "main.go",
		OutputDir:          "./docs",
		PropNamingStrategy: "snakecase",
		OutputTypes:        []string{"go", "json", "yaml"},
		ParseDependency:    3,
		ParseInternal:      true,
		ParseDepth:         100,
		CollectionFormat:   "csv",
		PackageName:        "docs",
		ParseGoList:        true,
	}
	if err := gen.New().Build(cfg); err != nil {
		fmt.Fprintln(os.Stderr, "swaggen:", err)
		os.Exit(1)
	}
	fmt.Println("swaggen: docs/swagger.json, docs/swagger.yaml and docs/docs.go regenerated")
}
