//go:build integration

package auth_test

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/slipgraph/slipgraph/internal/auth"
	"github.com/slipgraph/slipgraph/internal/chat"
	"github.com/slipgraph/slipgraph/internal/events"
	"github.com/slipgraph/slipgraph/internal/llm"
	"github.com/slipgraph/slipgraph/internal/platform/database"
	"github.com/slipgraph/slipgraph/internal/platform/httpserver"
	"github.com/slipgraph/slipgraph/internal/platform/logging"
	"github.com/slipgraph/slipgraph/internal/policy"
	"github.com/slipgraph/slipgraph/internal/proposals"
	"github.com/slipgraph/slipgraph/internal/realtime"
)

// scrape is what Prometheus receives from the private listener.
func (f *securityFixture) scrape(t *testing.T) string {
	t.Helper()
	w := httptest.NewRecorder()
	httpserver.NewMetrics(f.logger).ServeHTTP(w, httptest.NewRequest("GET", "/metrics", nil))
	if w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	return w.Body.String()
}

func shows(t *testing.T, metrics string, lines ...string) {
	t.Helper()
	for _, line := range lines {
		if !strings.Contains(metrics, "\n"+line) {
			t.Errorf("metric missing: %s", line)
		}
	}
}

func TestMetricsShowRequestsQueuesJobsAndModels(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	user, o := f.users[0], f.objects[0]
	if w := user.request("GET", "/metrics", nil, false); w.Code != 404 {
		t.Fatalf("metrics are public: status %d", w.Code)
	}
	if w := user.request("GET", "/tasks/"+o.Task.String(), nil, false); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	if w := user.request("GET", "/tasks/"+f.objects[1].Task.String(), nil, false); w.Code != 404 {
		t.Fatal(w.Code, w.Body)
	}
	if e := f.dispatcher(f.broker).Dispatch(ctx); e != nil {
		t.Fatal(e)
	}
	if _, e := f.db.Admin.Exec(ctx, `UPDATE app.agent_runs SET status='completed' WHERE status='queued'`); e != nil {
		t.Fatal(e)
	}
	backlog := events.Backlog{Pool: f.db.Pool, Sessions: f.identity, Logger: f.logger}

	// One run waits in each workspace; one of them has waited for an hour.
	for i, session := range f.sessions[:2] {
		run, e := f.ps.Enqueue(ctx, session, "reschedule_task", []uuid.UUID{f.objects[i].Task})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = f.db.Admin.Exec(ctx, `UPDATE app.agent_runs SET started_at=now()-interval '1 hour' WHERE id=$1 AND workspace_id=$2`, run, f.sessions[0].WorkspaceID); e != nil {
			t.Fatal(e)
		}
	}
	if e := backlog.Measure(ctx); e != nil {
		t.Fatal(e)
	}
	shows(t, f.scrape(t), `slipgraph_queue_depth{queue="agent"} 2`, `slipgraph_queue_oldest_seconds{queue="agent"} 360`, `slipgraph_queue_depth{queue="events"} 2`, `slipgraph_queue_measured_timestamp_seconds 1.`)

	answer := `{"task_id":"` + o.Task.String() + `","version":1,"start":"2030-01-01T00:00:00Z","due":"2030-01-03T00:00:00Z"}`
	model := modelFunc(func(context.Context, llm.Request) (llm.Response, error) {
		return llm.Response{JSON: []byte(answer), InputTokens: 10, OutputTokens: 10}, nil
	})
	runner := proposals.Runner{Store: f.ps, Provider: model, Limits: f.limits(), Logger: f.logger}
	if e := runner.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	broken := f.dispatcher(f.broker)
	broken.Consumers = append(broken.Consumers, events.Consumer{Name: "broken-v1", Handle: func(context.Context, database.TenantTx, policy.Actor, uuid.UUID) error {
		return errors.New("secret-detail")
	}})
	if e := broken.Dispatch(ctx); e == nil {
		t.Fatal("the failing consumer was not reported")
	}
	if e := f.dispatcher(f.broker).Dispatch(ctx); e != nil {
		t.Fatal(e)
	}
	if e := backlog.Measure(ctx); e != nil {
		t.Fatal(e)
	}
	metrics := f.scrape(t)
	shows(t, metrics,
		`slipgraph_http_requests_total{method="GET",route="/tasks/{taskId}",status="200"}`,
		`slipgraph_http_requests_total{method="GET",route="/tasks/{taskId}",status="404"}`,
		`slipgraph_http_requests_total{method="GET",route="unmatched",status="404"}`,
		`slipgraph_http_request_duration_seconds_count{method="GET",route="/tasks/{taskId}"}`,
		`slipgraph_queue_depth{queue="agent"} 0`,
		`slipgraph_queue_depth{queue="events"} 0`,
		`slipgraph_jobs_total{job="agent",result="ok"}`,
		`slipgraph_jobs_total{job="agent",result="failed"}`,
		`slipgraph_jobs_total{job="event/audit-v1",result="ok"}`,
		`slipgraph_jobs_total{job="event/broken-v1",result="failed"}`,
		`slipgraph_model_request_duration_seconds_count{operation="agent",result="ok"}`,
		`slipgraph_model_tokens_total{direction="input",operation="agent"}`,
		`slipgraph_model_cost_microusd_total{operation="agent"}`,
	)
	for _, private := range []string{f.sessions[0].WorkspaceID.String(), f.sessions[0].User.ID.String(), f.sessions[0].User.Email, o.Task.String(), "secret-detail"} {
		if strings.Contains(metrics, private) {
			t.Errorf("metrics contain %q", private)
		}
	}
}

func TestMetricsCountOpenWebsockets(t *testing.T) {
	f := newSecurityFixture(t)
	ctx := context.Background()
	httpAuth, e := auth.NewHTTP(f.identity, "http://localhost:5173", false)
	if e != nil {
		t.Fatal(e)
	}
	gateway := realtime.New(ctx, httpAuth, &chat.Store{Auth: f.identity}, f.broker)
	server := httptest.NewServer(httpserver.NewRealtimeAPI(f.logger, httpAuth, gateway))
	t.Cleanup(server.Close)
	r := &http.Request{Header: http.Header{"Origin": {"http://localhost:5173"}}}
	for _, cookie := range f.users[0].cookies {
		r.AddCookie(cookie)
	}
	conn, _, e := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/realtime", &websocket.DialOptions{HTTPHeader: r.Header})
	if e != nil {
		t.Fatal(e)
	}
	t.Cleanup(func() { _ = conn.CloseNow() })
	if _, _, e = conn.Read(ctx); e != nil {
		t.Fatal(e)
	}
	shows(t, f.scrape(t), "slipgraph_websocket_connections 1\n")
	gateway.Shutdown()
	shows(t, f.scrape(t), "slipgraph_websocket_connections 0\n")
}

// An operator can follow one request from the user's response header to the log, and
// see what kind of fault it hit, without the log revealing what was requested.
func TestRequestLogExplainsFailures(t *testing.T) {
	f := newAccessFixture(t)
	httpAuth, e := auth.NewHTTP(f.identity, "http://localhost:5173", false)
	if e != nil {
		t.Fatal(e)
	}
	var log bytes.Buffer
	user := *f.users[0]
	user.handler = httpserver.NewAPI(logging.New(&log, "info"), httpAuth)
	task := f.objects[0].Task.String()
	ok := user.request("GET", "/tasks/"+task, nil, false)
	if _, e = f.db.Admin.Exec(context.Background(), `REVOKE SELECT ON app.tasks FROM slipgraph_app`); e != nil {
		t.Fatal(e)
	}
	failed := user.request("GET", "/tasks/"+task, nil, false)
	if ok.Code != 200 || failed.Code != 500 {
		t.Fatalf("status %d and %d", ok.Code, failed.Code)
	}
	for _, want := range []string{
		`"level":"INFO","msg":"request","request_id":"` + ok.Header().Get("X-Request-ID") + `","method":"GET","route":"/tasks/{taskId}","status":200,`,
		`"level":"ERROR","msg":"request","request_id":"` + failed.Header().Get("X-Request-ID") + `","method":"GET","route":"/tasks/{taskId}","status":500,`,
		`"failure":"database_42501"`,
	} {
		if !strings.Contains(log.String(), want) {
			t.Errorf("log has no %s\n%s", want, log.String())
		}
	}
	if strings.Contains(log.String(), task) || strings.Contains(log.String(), "REDACTED") {
		t.Errorf("log reveals the request or hides a field:\n%s", log.String())
	}
}
