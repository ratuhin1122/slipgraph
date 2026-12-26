package httpserver

import (
	"io"
	"net/http"
	"testing"

	"github.com/go-chi/chi/v5"
	"github.com/slipgraph/slipgraph/internal/auth"
	"github.com/slipgraph/slipgraph/internal/platform/logging"
	"github.com/slipgraph/slipgraph/internal/platform/securityspec"
)

func TestRegisteredRoutesMatchOpenAPI(t *testing.T) {
	ops, e := securityspec.Load("../../..")
	if e != nil {
		t.Fatal(e)
	}
	expected := map[string]bool{}
	for _, op := range ops {
		expected[op.Method+" "+op.Path] = true
	}
	handler := NewAPI(logging.New(io.Discard, "info"), &auth.HTTP{})
	routes, ok := handler.(chi.Routes)
	if !ok {
		t.Fatal("router inventory unavailable")
	}
	if e := chi.Walk(routes, func(method, path string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		key := method + " " + path
		if !expected[key] {
			t.Errorf("route outside OpenAPI security inventory: %s", key)
		}
		delete(expected, key)
		return nil
	}); e != nil {
		t.Fatal(e)
	}
	for key := range expected {
		t.Errorf("OpenAPI route not registered: %s", key)
	}
}
