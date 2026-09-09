// Package openapidoc generates the OpenAPI document for the HTTP transport.
//
// The description itself lives in httpsrv (see openapi_doc.go), next to the handlers it
// describes. This package only turns that table into a document.
package openapidoc

import (
	"fmt"
	"reflect"
	"strings"

	"github.com/swaggest/jsonschema-go"
	"github.com/swaggest/openapi-go"
	"github.com/swaggest/openapi-go/openapi31"

	"ledger-beetle/httpsrv"
)

const SpecVersion = "1.0.0"

const (
	specTitle       = "Ledger Beetle"
	specDescription = "HTTP API for the Ledger Beetle accounting ledger over TigerBeetle."
)

// BuildSpec reflects httpsrv.DocRoutes into an OpenAPI 3.1 document and returns it as YAML, newline-terminated.
func BuildSpec() ([]byte, error) {
	r := openapi31.NewReflector()

	// Every schema is reflected out of the httpsrv package from here, so the
	// reflector names them all "HttpsrvAccount", "HttpsrvErrorBody" and so on.
	// The package a type happens to live in is an implementation detail a
	// caller reading the document has no use for, so it is dropped. Only
	// httpsrv types are reflected, so this cannot collide with anything.
	r.JSONSchemaReflector().DefaultOptions = append(
		r.JSONSchemaReflector().DefaultOptions,
		jsonschema.InterceptDefName(func(_ reflect.Type, defaultDefName string) string {
			return strings.TrimPrefix(defaultDefName, "Httpsrv")
		}),
	)

	r.Spec.Info.
		WithTitle(specTitle).
		WithVersion(SpecVersion).
		WithDescription(specDescription)

	docTags := httpsrv.DocTags()
	tags := make([]openapi31.Tag, 0, len(docTags))
	for _, tag := range docTags {
		tags = append(tags, openapi31.Tag{Name: tag.Name, Description: &tag.Description})
	}
	r.Spec.WithTags(tags...)

	for _, route := range httpsrv.DocRoutes() {
		if err := addOperation(r, route); err != nil {
			return nil, fmt.Errorf("%s %s: %w", route.Method, route.Path, err)
		}
	}

	spec, err := r.Spec.MarshalYAML()
	if err != nil {
		return nil, fmt.Errorf("failed to marshal spec: %w", err)
	}

	// Make sure the file ends with a new line.
	if len(spec) == 0 || spec[len(spec)-1] != '\n' {
		spec = append(spec, '\n')
	}

	return spec, nil
}

func addOperation(r *openapi31.Reflector, route httpsrv.DocRoute) error {
	oc, err := r.NewOperationContext(route.Method, route.Path)
	if err != nil {
		return fmt.Errorf("failed to create operation context: %w", err)
	}

	oc.SetTags(route.Tag)
	oc.SetSummary(route.Summary)

	if route.Req != nil {
		oc.AddReqStructure(route.Req)
	}

	for _, resp := range route.Responses {
		if resp.Body != nil {
			oc.AddRespStructure(resp.Body,
				openapi.WithHTTPStatus(resp.Status),
				withDescription(resp.Description),
			)
		}

		if !resp.TextPlain {
			continue
		}

		opts := []openapi.ContentOption{
			openapi.WithHTTPStatus(resp.Status),
			openapi.WithContentType("text/plain"),
		}
		if resp.Body == nil {
			opts = append(opts, withDescription(resp.Description))
		}
		oc.AddRespStructure("", opts...)
	}

	if err := r.AddOperation(oc); err != nil {
		return fmt.Errorf("failed to add operation: %w", err)
	}

	return nil
}

func withDescription(description string) openapi.ContentOption {
	return func(cu *openapi.ContentUnit) {
		cu.Description = description
	}
}
