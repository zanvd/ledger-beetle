// Command openapi regenerates the OpenAPI document the HTTP server serves.
//
// Run it with `make openapi` from the repository root after changing an HTTP DTO or a route.
package main

import (
	"flag"
	"fmt"
	"os"

	"ledger-beetle/httpsrv/openapidoc"
)

// defaultOut is relative to src/, which is where `make openapi` runs.
const defaultOut = "httpsrv/openapidoc/openapi.yaml"

func main() {
	out := flag.String("out", defaultOut, "path to write the OpenAPI document to")
	flag.Parse()

	if err := run(*out); err != nil {
		fmt.Fprintln(os.Stderr, "openapi:", err)
		os.Exit(1)
	}
}

func run(out string) error {
	spec, err := openapidoc.BuildSpec()
	if err != nil {
		return fmt.Errorf("failed to build spec: %w", err)
	}

	if err := os.WriteFile(out, spec, 0o644); err != nil {
		return fmt.Errorf("failed to write %s: %w", out, err)
	}

	fmt.Println("wrote", out)
	return nil
}
