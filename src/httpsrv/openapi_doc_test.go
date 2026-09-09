package httpsrv

import (
	"log/slog"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"strings"
	"testing"
)

// jsonName returns the JSON object key a struct field marshals to.
func jsonName(f reflect.StructField) string {
	name, _, _ := strings.Cut(f.Tag.Get("json"), ",")
	if name == "" {
		return f.Name
	}
	return name
}

// The doc-only response types in openapi_doc.go stand in for response[T],
// which is unexported and generic and so cannot be named from the generator
// package. This asserts each one is structurally identical to the envelope it
// documents, so a change to response[T] cannot silently leave the published
// schema describing the old shape.
func TestDocResponses_MatchResponseEnvelope(t *testing.T) {
	tests := []struct {
		name     string
		doc      reflect.Type
		envelope reflect.Type
	}{
		{"healthCheckResponse", reflect.TypeFor[healthCheckResponse](), reflect.TypeFor[response[HealthResponse]]()},
		{"accountListResponse", reflect.TypeFor[accountListResponse](), reflect.TypeFor[response[[]Account]]()},
		{"accountBalanceListResponse", reflect.TypeFor[accountBalanceListResponse](), reflect.TypeFor[response[[]AccountBalance]]()},
		{"accountCreateResponse", reflect.TypeFor[accountCreateResponse](), reflect.TypeFor[response[AccountCreateResult]]()},
		{"transferListResponse", reflect.TypeFor[transferListResponse](), reflect.TypeFor[response[[]Transfer]]()},
		{"transferCreateResponse", reflect.TypeFor[transferCreateResponse](), reflect.TypeFor[response[TransferCreateResult]]()},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got, want := tt.doc.NumField(), tt.envelope.NumField(); got != want {
				t.Fatalf("field count = %d, %s has %d", got, tt.envelope, want)
			}

			for i := range tt.doc.NumField() {
				doc, envelope := tt.doc.Field(i), tt.envelope.Field(i)

				if doc.Type != envelope.Type {
					t.Errorf("field %d (%s) type = %s, %s.%s is %s",
						i, doc.Name, doc.Type, tt.envelope, envelope.Name, envelope.Type)
				}
				if got, want := jsonName(doc), jsonName(envelope); got != want {
					t.Errorf("field %d (%s) JSON name = %q, %s.%s is %q",
						i, doc.Name, got, tt.envelope, envelope.Name, want)
				}
			}
		})
	}
}

func TestDocRoutes_CoverRegisteredRoutes(t *testing.T) {
	srv := NewServer(slog.New(slog.DiscardHandler), mockAccountService{}, mockTransferService{}, "", ServerTimeouts{})

	seen := make(map[string]bool, len(DocRoutes()))
	for _, route := range DocRoutes() {
		pattern := route.Method + " " + route.Path

		if seen[pattern] {
			t.Errorf("%s is documented twice", pattern)
		}
		seen[pattern] = true

		reqPath := strings.ReplaceAll(route.Path, "{id}", "1")
		req := httptest.NewRequest(route.Method, reqPath, nil)

		_, got := srv.Mux.Handler(req)
		if got != pattern {
			t.Errorf("%s resolves to pattern %q, want %q", pattern, got, pattern)
		}
	}
}

func TestDocTags_CoverEveryRouteTag(t *testing.T) {
	declared := make(map[string]bool, len(DocTags()))
	for _, tag := range DocTags() {
		if tag.Description == "" {
			t.Errorf("tag %q has no description", tag.Name)
		}
		declared[tag.Name] = true
	}

	for _, route := range DocRoutes() {
		if !declared[route.Tag] {
			t.Errorf("%s %s is tagged %q, which DocTags does not declare",
				route.Method, route.Path, route.Tag)
		}
	}
}

func TestDocParams_MatchQueryRequestParser(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/?"+queryValuesFor(reflect.TypeFor[queryParams]()).Encode(), nil)

	assertEveryFieldPopulated(t, reflect.ValueOf(newQueryRequest(req)), reflect.TypeFor[queryParams]())
}

func TestDocParams_MatchByAccountRequestParser(t *testing.T) {
	req := httptest.NewRequest(http.MethodGet, "/?"+queryValuesFor(reflect.TypeFor[byAccountParams]()).Encode(), nil)
	req.SetPathValue("id", "1")

	assertEveryFieldPopulated(t, reflect.ValueOf(newByAccountRequest(req)), reflect.TypeFor[byAccountParams]())
}

// queryValuesFor builds a query string naming every parameter the doc struct
// declares a "query" tag for, each with a non-empty marker value.
func queryValuesFor(docType reflect.Type) url.Values {
	vals := url.Values{}
	for i := range docType.NumField() {
		if name := docType.Field(i).Tag.Get("query"); name != "" {
			vals.Set(name, "1")
		}
	}
	return vals
}

// assertEveryFieldPopulated checks that a raw request struct parsed from a
// request naming every documented parameter came back with all of its fields
// filled in, and that it has no more fields than the doc struct documents.
func assertEveryFieldPopulated(t *testing.T, parsed reflect.Value, docType reflect.Type) {
	t.Helper()

	for i := range parsed.NumField() {
		if parsed.Field(i).String() == "" {
			t.Errorf("%s.%s was not populated: the parser reads a parameter %s does not document",
				parsed.Type(), parsed.Type().Field(i).Name, docType)
		}
	}

	if got, want := docType.NumField(), parsed.NumField(); got != want {
		t.Errorf("%s documents %d parameters, %s reads %d", docType, got, parsed.Type(), want)
	}
}
