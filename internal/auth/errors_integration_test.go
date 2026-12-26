//go:build integration

package auth_test

import (
	"context"
	"errors"
	"io/fs"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/redis/go-redis/v9"
	"github.com/slipgraph/slipgraph/internal/audit"
	"github.com/slipgraph/slipgraph/internal/events"
	"github.com/slipgraph/slipgraph/internal/llm"
	"github.com/slipgraph/slipgraph/internal/meetings"
	"github.com/slipgraph/slipgraph/internal/platform/securityspec"
	"github.com/slipgraph/slipgraph/internal/proposals"
	"github.com/slipgraph/slipgraph/internal/realtime"
	"github.com/slipgraph/slipgraph/internal/risk"
	"github.com/slipgraph/slipgraph/internal/search"
)

const internalError = "{\"error\":\"internal error\"}\n"

type modelFunc func(context.Context, llm.Request) (llm.Response, error)

func (f modelFunc) Complete(ctx context.Context, r llm.Request) (llm.Response, error) {
	return f(ctx, r)
}

type transcribeFunc func(context.Context, meetings.Recording) ([]meetings.Segment, error)

func (f transcribeFunc) Transcribe(ctx context.Context, r meetings.Recording) ([]meetings.Segment, error) {
	return f(ctx, r)
}

func (f *securityFixture) limits() proposals.Limits {
	l := proposals.DefaultLimits()
	l.DailyTokens, l.DailyCostMicroUSD = 100000000, 1000000000
	return l
}

func (f *securityFixture) searcher(p llm.Provider) *search.Runner {
	return &search.Runner{Store: f.ss, Embedder: llm.MockEmbedder{}, Provider: p, Logger: f.logger, DailyTokens: 100000000, DailyCostMicroUSD: 1000000000, CostPerToken: 1}
}

// dispatcher runs the worker's consumers in the worker's order.
func (f *securityFixture) dispatcher(broker *realtime.Broker) *events.Dispatcher {
	return &events.Dispatcher{Pool: f.db.Pool, Sessions: f.identity, Logger: f.logger, Consumers: []events.Consumer{
		{Name: "search-index-v1", Handle: f.ss.Consume}, {Name: "audit-v1", Handle: audit.Consume}, {Name: "risk-v1", Handle: risk.Consume},
		{Name: "chat-fanout-v1", Handle: broker.Consume}, {Name: "proposal-executor-v1", Handle: f.ps.Consume},
	}}
}

func (f *securityFixture) status(t *testing.T, path string) string {
	t.Helper()
	return decode[struct{ Status string }](t, f.users[0].request("GET", path, nil, false), 200).Status
}

// With the database gone, every endpoint gives the same uninformative error. In
// particular it never claims that the user is signed out.
func TestDatabaseOutageGivesSafeErrors(t *testing.T) {
	f := newSecurityFixture(t)
	operations, e := securityspec.Load("../..")
	if e != nil {
		t.Fatal(e)
	}
	f.db.Pool.Close()
	needsNoDatabase := map[string]int{"getHealth": 200, "receiveGitHub": 404}
	for _, op := range operations {
		t.Run(op.ID, func(t *testing.T) {
			w := f.users[0].request(op.Method, f.path(op, 0), f.body(op.ID, 0), op.Method != "GET")
			if want, ok := needsNoDatabase[op.ID]; ok {
				if w.Code != want {
					t.Fatalf("status %d, want %d", w.Code, want)
				}
				return
			}
			if w.Code != 500 || w.Body.String() != internalError {
				t.Fatalf("status %d: %s", w.Code, w.Body)
			}
			if len(w.Result().Cookies()) != 0 {
				t.Fatal("outage changed the user's cookies")
			}
		})
	}
}

// A lookup that fails halfway through a request is a server error, not a verdict on
// the user: nobody is signed out, and everything works again afterwards.
func TestFailedLookupDoesNotSignAnyoneOut(t *testing.T) {
	f := newSecurityFixture(t)
	ctx := context.Background()
	user := f.users[0]
	login := map[string]string{"email": f.sessions[0].User.Email, "password": securityPassword}
	if _, e := f.db.Admin.Exec(ctx, `REVOKE SELECT ON app.members FROM slipgraph_app`); e != nil {
		t.Fatal(e)
	}
	for _, c := range []struct {
		name, method, path string
		body               interface{}
	}{
		{"open a page", "GET", "/projects", nil},
		{"sign in", "POST", "/auth/login", login},
		{"refresh", "POST", "/auth/refresh", nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := user.request(c.method, c.path, c.body, c.method != "GET")
			if w.Code != 500 || w.Body.String() != internalError {
				t.Errorf("status %d: %s", w.Code, w.Body)
			}
			if len(w.Result().Cookies()) != 0 {
				t.Error("the user's cookies changed")
			}
		})
	}
	if _, e := f.db.Admin.Exec(ctx, `GRANT SELECT ON app.members TO slipgraph_app`); e != nil {
		t.Fatal(e)
	}
	if w := user.request("GET", "/projects", nil, false); w.Code != 200 {
		t.Fatalf("session lost: %d %s", w.Code, w.Body)
	}
	if w := user.request("POST", "/auth/refresh", nil, true); w.Code != 200 {
		t.Fatalf("refresh lost: %d %s", w.Code, w.Body)
	}
}

// state fingerprints every tenant row, account, membership and invitation.
func (f *accessFixture) state(t *testing.T) string {
	t.Helper()
	ctx := context.Background()
	var query, state string
	if e := f.db.Admin.QueryRow(ctx, `SELECT string_agg(format('SELECT %L AS name, count(*)::text||coalesce(md5(string_agg(x::text,'''' ORDER BY x::text)),'''') AS digest FROM %I.%I x',table_name,table_schema,table_name),' UNION ALL ') FROM information_schema.tables WHERE table_type='BASE TABLE' AND (table_schema='app' OR (table_schema='identity' AND table_name IN ('users','memberships','invites')))`).Scan(&query); e != nil {
		t.Fatal(e)
	}
	if e := f.db.Admin.QueryRow(ctx, `SELECT string_agg(name||' '||digest,E'\n' ORDER BY name) FROM (`+query+`) q`).Scan(&state); e != nil {
		t.Fatal(e)
	}
	files := 0
	if e := filepath.WalkDir(os.Getenv("MEDIA_ROOT"), func(_ string, d fs.DirEntry, e error) error {
		if e == nil && !d.IsDir() {
			files++
		}
		return e
	}); e != nil {
		t.Fatal(e)
	}
	return state + strings.Repeat("\nrecording", files)
}

// Every change writes its event last. Failing that write must undo all of it.
func TestFailedWritesLeaveNothingBehind(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	cases := accessCases(t)
	operations, e := securityspec.Load("../..")
	if e != nil {
		t.Fatal(e)
	}
	exec := func(query string) {
		t.Helper()
		if _, e := f.db.Admin.Exec(ctx, query); e != nil {
			t.Fatal(e)
		}
	}
	exec(`CREATE FUNCTION public.fail_write() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN RAISE EXCEPTION 'disk full on db.internal'; END $$`)
	exec(`CREATE TRIGGER zz_fail BEFORE INSERT ON app.events FOR EACH ROW EXECUTE FUNCTION public.fail_write()`)
	exec(`ALTER TABLE app.events DISABLE TRIGGER zz_fail`)
	for _, op := range operations {
		c := cases[op.ID]
		if op.Method == "GET" || c.Admin >= 400 {
			continue
		}
		t.Run(op.ID, func(t *testing.T) {
			f.clearRates(t)
			f.connectGitHub(t)
			caller := f.caller(t, c, "admin")
			path, body := f.target(t, c, op.Method, op.Path, "admin", caller)
			f.clearRates(t)
			before := f.state(t)
			exec(`ALTER TABLE app.events ENABLE TRIGGER zz_fail`)
			var w *httptest.ResponseRecorder
			if c.Upload {
				w = uploadRecording(caller, f.objects[0].Project, "audio/wav", recordingBytes(), true, nil)
			} else {
				w = caller.raw(op.Method, path, body)
			}
			exec(`ALTER TABLE app.events DISABLE TRIGGER zz_fail`)
			if w.Code != 500 || w.Body.String() != internalError {
				t.Errorf("status %d: %s", w.Code, w.Body)
			}
			if after := f.state(t); after != before {
				t.Errorf("partial write\nbefore:\n%s\nafter:\n%s", before, after)
			}
		})
	}
}

// Redis only carries live notifications. Losing it must not delay the audit log or
// approved work, even behind a backlog of undelivered notifications.
func TestRedisOutageOnlyDelaysNotifications(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	o := f.objects[0]
	for range 30 {
		f.clearRates(t)
		w := f.users[0].request("POST", "/channels/"+o.Channel.String()+"/messages", map[string]interface{}{"body": "Hello", "thread_id": nil, "client_id": uuid.New(), "mention_ids": []string{}}, true)
		if w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	path := "/proposals/" + o.Proposal.ID.String()
	if w := f.users[0].request("POST", path+"/approve", map[string]interface{}{"version": 1, "payload_hash": o.Proposal.PayloadHash}, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	down := redis.NewClient(&redis.Options{Addr: "127.0.0.1:1", MaxRetries: -1, DialTimeout: 200 * time.Millisecond})
	t.Cleanup(func() { _ = down.Close() })
	count := func(query string) (n int) {
		t.Helper()
		if e := f.db.Admin.QueryRow(ctx, query, f.sessions[0].WorkspaceID).Scan(&n); e != nil {
			t.Fatal(e)
		}
		return n
	}
	if e := f.dispatcher(&realtime.Broker{Redis: down}).Dispatch(ctx); e == nil {
		t.Fatal("the outage was not reported")
	}
	if status := f.status(t, path); status != "executed" {
		t.Fatalf("approved proposal is %q while Redis is down", status)
	}
	const messages = `SELECT count(*) FROM app.audit_log WHERE workspace_id=$1 AND event_type='message.created'`
	const executed = `SELECT count(*) FROM app.audit_log WHERE workspace_id=$1 AND event_type='proposal.executed'`
	if n := count(messages); n != 30 {
		t.Fatalf("%d of 30 messages audited while Redis is down", n)
	}
	// Notifications are kept, then delivered without repeating anything else.
	if e := f.dispatcher(f.broker).Dispatch(ctx); e != nil {
		t.Fatal(e)
	}
	if n := count(`SELECT count(*) FROM app.events WHERE workspace_id=$1 AND published_at IS NULL`); n != 0 {
		t.Fatalf("%d events still waiting after Redis recovered", n)
	}
	if m, x := count(messages), count(executed); m != 30 || x != 1 {
		t.Fatalf("recovery repeated work: %d message and %d execution records", m, x)
	}
}

// Whatever a model returns, a bad answer ends the run and proposes nothing.
func TestBadModelResponsesChangeNothing(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	o := f.objects[0]
	good := `{"task_id":"` + o.Task.String() + `","version":1,"start":"2030-01-01T00:00:00Z","due":"2030-01-03T00:00:00Z"}`
	answer := func(text string) modelFunc {
		return func(context.Context, llm.Request) (llm.Response, error) {
			return llm.Response{JSON: []byte(text), InputTokens: 10, OutputTokens: 10}, nil
		}
	}
	before := f.view(t)
	for _, c := range []struct {
		name  string
		model modelFunc
	}{
		{"timeout", func(ctx context.Context, _ llm.Request) (llm.Response, error) {
			<-ctx.Done()
			return llm.Response{}, ctx.Err()
		}},
		{"unavailable", func(context.Context, llm.Request) (llm.Response, error) {
			return llm.Response{}, errors.New("dial tcp 10.0.0.9: key sk-secret refused")
		}},
		{"empty", answer("")},
		{"not JSON", answer("Sure! Here is your plan.")},
		{"cut off", answer(good[:40])},
		{"second document", answer(good + good)},
		{"wrong type", answer(strings.Replace(good, `"version":1`, `"version":"1"`, 1))},
		{"unknown field", answer(strings.Replace(good, `{`, `{"approved_by":"me",`, 1))},
		{"unknown task", answer(strings.Replace(good, o.Task.String(), "018f0000-0000-7000-8000-000000000001", 1))},
		{"other workspace's task", answer(strings.Replace(good, o.Task.String(), f.objects[1].Task.String(), 1))},
		{"stale version", answer(strings.Replace(good, `"version":1`, `"version":9`, 1))},
		{"too large", answer(good + strings.Repeat(" ", 32768))},
		{"negative usage", func(context.Context, llm.Request) (llm.Response, error) {
			return llm.Response{JSON: []byte(good), InputTokens: -1}, nil
		}},
	} {
		t.Run(c.name, func(t *testing.T) {
			f.clearRates(t)
			run, e := f.ps.Enqueue(ctx, f.sessions[0], "reschedule_task", []uuid.UUID{o.Task})
			if e != nil {
				t.Fatal(e)
			}
			limits := f.limits()
			limits.Timeout = 200 * time.Millisecond
			runner := proposals.Runner{Store: f.ps, Provider: c.model, Limits: limits, Logger: f.logger}
			if e = runner.Process(ctx, f.actors[0], run); e == nil {
				t.Fatal("bad response accepted")
			}
			w := f.users[0].request("GET", "/agent-runs/"+run.String(), nil, false)
			if w.Code != 200 || !strings.Contains(w.Body.String(), `"status":"failed"`) || strings.Contains(w.Body.String(), "sk-secret") {
				t.Fatalf("%d %s", w.Code, w.Body)
			}
		})
	}
	t.Run("answer to a question", func(t *testing.T) {
		request, e := f.ss.Request(ctx, f.sessions[0], "Backend API", "ask")
		if e != nil {
			t.Fatal(e)
		}
		if e = f.searcher(answer(`{"claims":"all good"}`)).Process(ctx, f.actors[0], request.ID); e == nil {
			t.Fatal("bad answer accepted")
		}
		if status := f.status(t, "/search/"+request.ID.String()); status != "failed" {
			t.Fatalf("status %q", status)
		}
	})
	if after := f.view(t); after != before {
		t.Fatalf("bad model output changed the workspace\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// A worker that dies mid-job leaves the job leased. Once the lease ends the job is
// reported as failed, with no partial result, and the user can simply try again.
func TestCrashedWorkerJobsFailCleanly(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	o := f.objects[0]
	crash := func(job func()) {
		t.Helper()
		defer func() {
			if recover() == nil {
				t.Fatal("the worker did not crash")
			}
		}()
		job()
	}
	dead := modelFunc(func(context.Context, llm.Request) (llm.Response, error) { panic("worker killed") })
	expire := func(table string, id uuid.UUID) {
		t.Helper()
		if tag, e := f.db.Admin.Exec(ctx, "UPDATE app."+table+" SET lease_until=now()-interval '1 second' WHERE id=$1", id); e != nil || tag.RowsAffected() != 1 {
			t.Fatal(tag, e)
		}
	}
	t.Run("agent run", func(t *testing.T) {
		run, e := f.ps.Enqueue(ctx, f.sessions[0], "reschedule_task", []uuid.UUID{o.Task})
		if e != nil {
			t.Fatal(e)
		}
		runner := proposals.Runner{Store: f.ps, Provider: dead, Limits: f.limits(), Logger: f.logger}
		crash(func() { _ = runner.Process(ctx, f.actors[0], run) })
		if status := f.status(t, "/agent-runs/"+run.String()); status != "running" {
			t.Fatalf("status %q", status)
		}
		expire("agent_runs", run)
		runner.Provider = nil
		if e = runner.Tick(ctx); e != nil {
			t.Fatal(e)
		}
		if status := f.status(t, "/agent-runs/"+run.String()); status != "failed" {
			t.Fatalf("status %q", status)
		}
		if page := decode[proposals.Page](t, f.users[0].request("GET", "/proposals", nil, false), 200); len(page.Items) != 1 {
			t.Fatalf("%d proposals, want 1", len(page.Items))
		}
	})
	t.Run("transcription", func(t *testing.T) {
		meeting := decode[meetings.Meeting](t, uploadRecording(f.users[0], o.Project, "audio/wav", recordingBytes(), true, nil), 200)
		runner := meetings.Runner{Store: f.ms, Probe: durationProbe{duration: 2000}, Proposals: f.ps, Logger: f.logger, Transcriber: transcribeFunc(func(context.Context, meetings.Recording) ([]meetings.Segment, error) { panic("worker killed") })}
		crash(func() { _ = runner.Process(ctx, f.actors[0], meeting.ID) })
		expire("meetings", meeting.ID)
		runner.Transcriber = nil
		if e := runner.Tick(ctx); e != nil {
			t.Fatal(e)
		}
		path := "/meetings/" + meeting.ID.String()
		if status := f.status(t, path); status != "failed" {
			t.Fatalf("status %q", status)
		}
		if page := decode[meetings.SegmentPage](t, f.users[0].request("GET", path+"/transcript", nil, false), 200); len(page.Items) != 0 {
			t.Fatal("partial transcript saved")
		}
	})
	t.Run("question", func(t *testing.T) {
		request, e := f.ss.Request(ctx, f.sessions[0], "Backend API", "ask")
		if e != nil {
			t.Fatal(e)
		}
		crash(func() { _ = f.searcher(dead).Process(ctx, f.actors[0], request.ID) })
		expire("search_requests", request.ID)
		if e = f.searcher(llm.Demo{}).Tick(ctx); e != nil {
			t.Fatal(e)
		}
		if status := f.status(t, "/search/"+request.ID.String()); status != "failed" {
			t.Fatalf("status %q", status)
		}
		again, e := f.ss.Request(ctx, f.sessions[0], "Backend API", "ask")
		if e != nil {
			t.Fatal(e)
		}
		if e = f.searcher(llm.Demo{}).Process(ctx, f.actors[0], again.ID); e != nil {
			t.Fatal(e)
		}
		if status := f.status(t, "/search/"+again.ID.String()); status != "complete" {
			t.Fatalf("status %q", status)
		}
	})
}

// A database error while applying an approved proposal is temporary: the approval
// survives and is applied exactly once when the database recovers.
func TestDatabaseErrorDoesNotDiscardAnApproval(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	o := f.objects[0]
	path := "/proposals/" + o.Proposal.ID.String()
	if w := f.users[0].request("POST", path+"/approve", map[string]interface{}{"version": 1, "payload_hash": o.Proposal.PayloadHash}, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	for _, c := range []struct{ name, fail, recover string }{
		{"while checking the approver", `REVOKE SELECT ON app.members FROM slipgraph_app`, `GRANT SELECT ON app.members TO slipgraph_app`},
		{"while changing the task", `REVOKE UPDATE ON app.tasks FROM slipgraph_app`, `GRANT UPDATE ON app.tasks TO slipgraph_app`},
	} {
		t.Run(c.name, func(t *testing.T) {
			if _, e := f.db.Admin.Exec(ctx, c.fail); e != nil {
				t.Fatal(e)
			}
			e := f.dispatcher(f.broker).Dispatch(ctx)
			if _, restore := f.db.Admin.Exec(ctx, c.recover); restore != nil {
				t.Fatal(restore)
			}
			if e == nil {
				t.Fatal("the database error was not reported")
			}
			if status := f.status(t, path); status != "approved" {
				t.Fatalf("proposal is %q after a temporary error", status)
			}
		})
	}
	if e := f.dispatcher(f.broker).Dispatch(ctx); e != nil {
		t.Fatal(e)
	}
	task := decode[struct {
		Due     time.Time
		Version int
	}](t, f.users[0].request("GET", "/tasks/"+o.Task.String(), nil, false), 200)
	if status := f.status(t, path); status != "executed" || task.Version != 2 || !task.Due.Equal(time.Date(2030, 1, 3, 0, 0, 0, 0, time.UTC)) {
		t.Fatalf("proposal %q, task %+v", status, task)
	}
}

// A fault confined to one workspace must not stop the others' jobs. Workers visit
// workspace A first.
func TestOneWorkspacesFaultDoesNotStopOthers(t *testing.T) {
	f := newSecurityFixture(t)
	ctx := context.Background()
	run, e := f.ps.Enqueue(ctx, f.sessions[1], "reschedule_task", []uuid.UUID{f.objects[1].Task})
	if e != nil {
		t.Fatal(e)
	}
	request, e := f.ss.Request(ctx, f.sessions[1], "Backend API", "ask")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = f.db.Admin.Exec(ctx, `CREATE FUNCTION public.fail_workspace() RETURNS trigger LANGUAGE plpgsql AS $$ BEGIN IF current_setting('app.workspace_id',true)='`+f.sessions[0].WorkspaceID.String()+`' THEN RAISE EXCEPTION 'corrupt row'; END IF; RETURN NULL; END $$`); e != nil {
		t.Fatal(e)
	}
	if _, e = f.db.Admin.Exec(ctx, `CREATE TRIGGER zz_fail BEFORE UPDATE ON app.agent_runs FOR EACH STATEMENT EXECUTE FUNCTION public.fail_workspace()`); e != nil {
		t.Fatal(e)
	}
	if _, e = f.db.Admin.Exec(ctx, `CREATE TRIGGER zz_fail BEFORE UPDATE ON app.search_requests FOR EACH STATEMENT EXECUTE FUNCTION public.fail_workspace()`); e != nil {
		t.Fatal(e)
	}
	b := f.users[1]
	model := modelFunc(func(context.Context, llm.Request) (llm.Response, error) {
		return llm.Response{JSON: []byte(`{"task_id":"` + f.objects[1].Task.String() + `","version":1,"start":"2030-01-01T00:00:00Z","due":"2030-01-03T00:00:00Z"}`), InputTokens: 10, OutputTokens: 10}, nil
	})
	runner := proposals.Runner{Store: f.ps, Provider: model, Limits: f.limits(), Logger: f.logger}
	if e = runner.Tick(ctx); e == nil {
		t.Error("the agent worker did not report the fault")
	}
	if status := decode[struct{ Status string }](t, b.request("GET", "/agent-runs/"+run.String(), nil, false), 200).Status; status != "completed" {
		t.Errorf("workspace B's agent run is %q", status)
	}
	if e = f.searcher(llm.Demo{}).Tick(ctx); e == nil {
		t.Error("the search worker did not report the fault")
	}
	if status := decode[struct{ Status string }](t, b.request("GET", "/search/"+request.ID.String(), nil, false), 200).Status; status != "complete" {
		t.Errorf("workspace B's question is %q", status)
	}
}

// embedFunc runs before each embedding call, standing for whatever happens meanwhile.
type embedFunc func()

func (embedFunc) Model() string { return llm.MockEmbedder{}.Model() }
func (f embedFunc) Embed(ctx context.Context, texts []string) ([][]float32, error) {
	f()
	return llm.MockEmbedder{}.Embed(ctx, texts)
}

// Editing an item while it is being indexed must not hide it from search until the
// abandoned attempt's lease runs out.
func TestItemEditedDuringIndexingIsFoundAtOnce(t *testing.T) {
	f := newSecurityFixture(t)
	ctx := context.Background()
	user, task := f.users[0], f.objects[0].Task.String()
	dispatcher := f.dispatcher(f.broker)
	if e := dispatcher.Dispatch(ctx); e != nil {
		t.Fatal(e)
	}
	if e := f.searcher(nil).Tick(ctx); e != nil {
		t.Fatal(e)
	}
	edit := func(version int, title string) {
		body := map[string]interface{}{"title": title, "description": "", "status": "todo", "owner_id": nil, "start": "2030-01-01T00:00:00Z", "due": "2030-01-02T00:00:00Z", "estimate_minutes": 60, "milestone": false, "version": version}
		if w := user.request("PUT", "/tasks/"+task, body, true); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
		if e := dispatcher.Dispatch(ctx); e != nil {
			t.Fatal(e)
		}
	}
	edit(1, "First title")
	var once sync.Once
	interrupted := f.searcher(nil)
	interrupted.Embedder = embedFunc(func() { once.Do(func() { edit(2, "Zebra crossing") }) })
	if e := interrupted.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	if e := f.searcher(nil).Tick(ctx); e != nil {
		t.Fatal(e)
	}
	request := decode[struct{ ID string }](t, user.request("POST", "/search", map[string]string{"query": "Zebra crossing"}, true), 202)
	if e := f.searcher(nil).Tick(ctx); e != nil {
		t.Fatal(e)
	}
	if w := user.request("GET", "/search/"+request.ID, nil, false); !strings.Contains(w.Body.String(), "Zebra crossing") {
		t.Fatalf("the edited task is not found: %s", w.Body)
	}
}
