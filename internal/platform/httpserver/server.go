package httpserver

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"net"
	"net/http"
	"time"

	"github.com/go-chi/chi/v5"
	"github.com/google/uuid"
	"github.com/slipgraph/slipgraph/internal/auth"
	"github.com/slipgraph/slipgraph/internal/chat"
	"github.com/slipgraph/slipgraph/internal/integrations"
	"github.com/slipgraph/slipgraph/internal/meetings"
	"github.com/slipgraph/slipgraph/internal/platform/contract"
	"github.com/slipgraph/slipgraph/internal/platform/logging"
	"github.com/slipgraph/slipgraph/internal/platform/metrics"
	"github.com/slipgraph/slipgraph/internal/policy"
	"github.com/slipgraph/slipgraph/internal/proposals"
	"github.com/slipgraph/slipgraph/internal/realtime"
	"github.com/slipgraph/slipgraph/internal/search"
	"github.com/slipgraph/slipgraph/internal/tasks"
)

type Probe func(context.Context) error
type taskEndpoints = tasks.HTTP
type chatEndpoints = chat.HTTP
type proposalEndpoints = proposals.HTTP
type searchEndpoints = search.HTTP
type meetingEndpoints = meetings.HTTP
type integrationEndpoints = integrations.HTTP
type Handler struct {
	*integrationEndpoints
	*taskEndpoints
	*chatEndpoints
	*proposalEndpoints
	*meetingEndpoints
	*searchEndpoints
	*realtime.Gateway
	*auth.HTTP
	probes []Probe
}

var _ contract.ServerInterface = (*Handler)(nil)

func (h *Handler) GetHealth(w http.ResponseWriter, r *http.Request) {
	ctx, cancel := context.WithTimeout(r.Context(), 2*time.Second)
	defer cancel()
	if !policy.Can(ctx, policy.Actor{}, policy.HealthRead, policy.Resource{}) {
		auth.JSON(w, 503, contract.Health{Status: contract.Unavailable})
		return
	}
	for _, probe := range h.probes {
		if err := probe(ctx); err != nil {
			auth.JSON(w, 503, contract.Health{Status: contract.Unavailable})
			return
		}
	}
	auth.JSON(w, 200, contract.Health{Status: contract.Ok})
}
func New(logger *slog.Logger, probes ...Probe) http.Handler {
	r := chi.NewRouter()
	r.Use(Middleware(logger))
	h := &Handler{probes: probes}
	r.Get("/healthz", h.GetHealth)
	return r
}

// NewMetrics serves operational totals on a listener of its own, which must stay on
// the private network. It is not part of the public API and holds no tenant data.
func NewMetrics(logger *slog.Logger) http.Handler {
	r := chi.NewRouter()
	r.Use(Middleware(logger))
	r.Get("/metrics", func(w http.ResponseWriter, r *http.Request) {
		if !policy.Can(r.Context(), policy.Actor{}, policy.HealthRead, policy.Resource{}) {
			auth.Error(w, auth.ErrForbidden)
			return
		}
		metrics.Handler().ServeHTTP(w, r)
	})
	return r
}
func NewAPI(logger *slog.Logger, identity *auth.HTTP, probes ...Probe) http.Handler {
	return NewRealtimeAPI(logger, identity, nil, probes...)
}
func NewRealtimeAPI(logger *slog.Logger, identity *auth.HTTP, gateway *realtime.Gateway, probes ...Probe) http.Handler {
	cfg, _ := integrations.GitHubFromEnv()
	return NewIntegratedAPI(logger, identity, gateway, integrations.NewGitHub(identity.Service, cfg), probes...)
}
func NewIntegratedAPI(logger *slog.Logger, identity *auth.HTTP, gateway *realtime.Gateway, github *integrations.GitHub, probes ...Probe) http.Handler {
	r := chi.NewRouter()
	r.Use(Middleware(logger))
	h := &Handler{integrationEndpoints: &integrations.HTTP{Store: github, Identity: identity}, searchEndpoints: &search.HTTP{Store: &search.Store{Auth: identity.Service}, Identity: identity}, meetingEndpoints: &meetings.HTTP{Store: meetings.DefaultStore(identity.Service), Identity: identity, Uploads: make(chan struct{}, 4)}, proposalEndpoints: &proposals.HTTP{Store: &proposals.Store{Auth: identity.Service}, Identity: identity}, Gateway: gateway, chatEndpoints: &chat.HTTP{Store: &chat.Store{Auth: identity.Service}, Identity: identity}, HTTP: identity, taskEndpoints: &tasks.HTTP{Store: &tasks.Store{Auth: identity.Service}, Identity: identity}, probes: probes}
	return contract.HandlerFromMux(h, r)
}

type recorder struct {
	http.ResponseWriter
	status  int
	failure error
}

// Failed keeps the cause of a 500 response for the request log.
func (w *recorder) Failed(err error) { w.failure = err }

func (w *recorder) WriteHeader(code int) {
	if w.status != 0 {
		return
	}
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}
func (w *recorder) Write(b []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(b)
}
func (w *recorder) Hijack() (net.Conn, *bufio.ReadWriter, error) {
	conn, rw, err := http.NewResponseController(w.ResponseWriter).Hijack()
	if err == nil {
		w.status = 101
	}
	return conn, rw, err
}
func (w *recorder) Unwrap() http.ResponseWriter { return w.ResponseWriter }
func Middleware(logger *slog.Logger) func(http.Handler) http.Handler {
	limiter := newIPLimiter()
	return func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			id, err := uuid.NewV7()
			if err != nil {
				http.Error(w, "request ID unavailable", http.StatusServiceUnavailable)
				return
			}
			r = r.WithContext(logging.WithRequestID(r.Context(), id.String()))
			w.Header().Set("X-Request-ID", id.String())
			w.Header().Set("Content-Security-Policy", "default-src 'none'; frame-ancestors 'none'; base-uri 'none'; form-action 'none'")
			w.Header().Set("Strict-Transport-Security", "max-age=63072000; includeSubDomains")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			w.Header().Set("X-Frame-Options", "DENY")
			w.Header().Set("Cross-Origin-Resource-Policy", "same-origin")
			w.Header().Set("Cross-Origin-Opener-Policy", "same-origin")
			w.Header().Set("Referrer-Policy", "no-referrer")
			w.Header().Set("Permissions-Policy", "camera=(), microphone=(), geolocation=()")
			w.Header().Set("Cache-Control", "no-store")
			rw := &recorder{ResponseWriter: w}
			start := time.Now()
			defer func() {
				if recover() != nil {
					logger.ErrorContext(r.Context(), "panic recovered", "request_id", id.String())
					if rw.status == 0 {
						rw.Header().Set("Content-Type", "application/json")
						rw.WriteHeader(http.StatusInternalServerError)
						_ = json.NewEncoder(rw).Encode(map[string]string{"error": "internal error"})
					}
				}
				status := rw.status
				if status == 0 {
					status = http.StatusOK
				}
				route := ""
				if match := chi.RouteContext(r.Context()); match != nil {
					route = match.RoutePattern()
				}
				duration := time.Since(start)
				metrics.Request(r.Method, route, status, duration)
				attributes := []any{"request_id", id.String(), "method", r.Method, logging.Route(route), "status", status, "duration_ms", duration.Milliseconds()}
				if rw.failure != nil {
					logger.ErrorContext(r.Context(), "request", append(attributes, logging.Failure(rw.failure))...)
					return
				}
				logger.InfoContext(r.Context(), "request", attributes...)
			}()
			if !limiter.allow(r.RemoteAddr) {
				w.Header().Set("Retry-After", "1")
				auth.JSON(rw, 429, map[string]string{"error": "too many attempts"})
				return
			}

			next.ServeHTTP(rw, r)
		})
	}
}
