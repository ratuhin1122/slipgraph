//go:build integration

package auth_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/slipgraph/slipgraph/internal/audit"
	"github.com/slipgraph/slipgraph/internal/chat"
	"github.com/slipgraph/slipgraph/internal/llm"
	"github.com/slipgraph/slipgraph/internal/proposals"
)

// count runs a tenant-scoped count as the test administrator.
func (f *securityFixture) count(t *testing.T, query string, args ...interface{}) (n int) {
	t.Helper()
	if e := f.db.Admin.QueryRow(context.Background(), query, append([]interface{}{f.sessions[0].WorkspaceID}, args...)...).Scan(&n); e != nil {
		t.Fatal(e)
	}
	return n
}

func (f *securityFixture) auditIsValid(t *testing.T) {
	t.Helper()
	if result := decode[audit.Result](t, f.users[0].request("GET", "/audit/verify", nil, false), 200); !result.Valid {
		t.Fatal("audit chain is broken")
	}
}

// A double click approves once, and the work is applied once.
func TestDoubleSubmittedApprovalAppliesOnce(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	o := f.objects[0]
	path := "/proposals/" + o.Proposal.ID.String()
	body := map[string]interface{}{"version": 1, "payload_hash": o.Proposal.PayloadHash}
	first, second := httptest.NewRecorder(), httptest.NewRecorder()
	other, _ := f.join(t, "member")
	var wg sync.WaitGroup
	wg.Add(2)
	go func() { defer wg.Done(); first = f.users[0].request("POST", path+"/approve", body, true) }()
	go func() { defer wg.Done(); second = other.request("POST", path+"/approve", body, true) }()
	wg.Wait()
	if first.Code+second.Code != 200+409 {
		t.Fatalf("simultaneous approvals: %d and %d", first.Code, second.Code)
	}
	if w := f.users[0].request("POST", path+"/approve", body, true); w.Code != 409 {
		t.Fatalf("repeated approval: %d", w.Code)
	}
	// Two workers pass over the outbox at the same time, then once more.
	errs := make([]error, 2)
	wg.Add(2)
	go func() { defer wg.Done(); errs[0] = f.dispatcher(f.broker).Dispatch(ctx) }()
	go func() { defer wg.Done(); errs[1] = f.dispatcher(f.broker).Dispatch(ctx) }()
	wg.Wait()
	if e := errors.Join(errs[0], errs[1], f.dispatcher(f.broker).Dispatch(ctx)); e != nil {
		t.Fatal(e)
	}
	if w := f.users[0].request("POST", path+"/approve", body, true); w.Code != 409 {
		t.Fatalf("approval after execution: %d", w.Code)
	}
	if status := f.status(t, path); status != "executed" {
		t.Fatalf("proposal is %q", status)
	}
	if task := decode[struct{ Version int }](t, f.users[0].request("GET", "/tasks/"+o.Task.String(), nil, false), 200); task.Version != 2 {
		t.Fatalf("task changed %d times", task.Version-1)
	}
	const rows = `SELECT count(*) FROM app.audit_log a JOIN app.events e ON e.workspace_id=a.workspace_id AND e.id=a.event_id WHERE a.workspace_id=$1 AND e.object_id=$2 AND a.event_type=$3`
	if approved, executed := f.count(t, rows, o.Proposal.ID, "proposal.approved"), f.count(t, rows, o.Proposal.ID, "proposal.executed"); approved != 1 || executed != 1 {
		t.Fatalf("%d approval and %d execution audit rows", approved, executed)
	}
	f.auditIsValid(t)
}

// Losing every delivery receipt makes the outbox deliver everything again.
func TestRedeliveredEventsRepeatNothing(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	o := f.objects[0]
	path := "/proposals/" + o.Proposal.ID.String()
	if w := f.users[0].request("POST", path+"/approve", map[string]interface{}{"version": 1, "payload_hash": o.Proposal.PayloadHash}, true); w.Code != 200 {
		t.Fatal(w.Code, w.Body)
	}
	// The fixture delivered its own events without the audit consumer.
	if _, e := f.db.Admin.Exec(ctx, `UPDATE app.events SET published_at=NULL`); e != nil {
		t.Fatal(e)
	}
	if e := f.dispatcher(f.broker).Dispatch(ctx); e != nil {
		t.Fatal(e)
	}
	if e := f.dispatcher(f.broker).Dispatch(ctx); e != nil {
		t.Fatal(e)
	}
	type totals struct{ tasks, taskVersions, proposals, messages, notifications, assessments, events, audits int }
	measure := func() totals {
		t.Helper()
		return totals{
			f.count(t, `SELECT count(*) FROM app.tasks WHERE workspace_id=$1`),
			f.count(t, `SELECT sum(version) FROM app.tasks WHERE workspace_id=$1`),
			f.count(t, `SELECT count(*) FROM app.proposals WHERE workspace_id=$1`),
			f.count(t, `SELECT count(*) FROM app.messages WHERE workspace_id=$1`),
			f.count(t, `SELECT count(*) FROM app.links WHERE workspace_id=$1 AND link_type='mentions'`),
			f.count(t, `SELECT count(*) FROM app.risk_assessments WHERE workspace_id=$1`),
			f.count(t, `SELECT count(*) FROM app.events WHERE workspace_id=$1`),
			f.count(t, `SELECT count(*) FROM app.audit_log WHERE workspace_id=$1`),
		}
	}
	before := measure()
	if before.audits != before.events {
		t.Fatalf("%d events but %d audit rows", before.events, before.audits)
	}
	if _, e := f.db.Admin.Exec(ctx, `DELETE FROM app.delivery_receipts`); e != nil {
		t.Fatal(e)
	}
	if _, e := f.db.Admin.Exec(ctx, `UPDATE app.events SET published_at=NULL`); e != nil {
		t.Fatal(e)
	}
	if e := f.dispatcher(f.broker).Dispatch(ctx); e != nil {
		t.Fatal(e)
	}
	if after := measure(); after != before {
		t.Fatalf("redelivery repeated work\nbefore %+v\nafter  %+v", before, after)
	}
	if n := f.count(t, `SELECT count(*) FROM app.events WHERE workspace_id=$1 AND published_at IS NULL`); n != 0 {
		t.Fatalf("%d events not redelivered", n)
	}
	f.auditIsValid(t)
}

// A model that fails and then answers yields one proposal, and the finished job
// cannot be run again.
func TestRetriedAgentRunProposesOnce(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	o := f.objects[0]
	calls := 0
	provider := modelFunc(func(context.Context, llm.Request) (llm.Response, error) {
		calls++
		if calls < 3 {
			return llm.Response{}, llm.Retryable{}
		}
		return llm.Response{JSON: json.RawMessage(`{"task_id":"` + o.Task.String() + `","version":1,"start":"2030-01-01T00:00:00Z","due":"2030-01-04T00:00:00Z"}`), InputTokens: 10, OutputTokens: 10}, nil
	})
	run, e := f.ps.Enqueue(ctx, f.sessions[0], "reschedule_task", []uuid.UUID{o.Task})
	if e != nil {
		t.Fatal(e)
	}
	runner := proposals.Runner{Store: f.ps, Provider: provider, Limits: f.limits(), Logger: f.logger}
	if e = runner.Process(ctx, f.actors[0], run); e != nil {
		t.Fatal(e)
	}
	if e = runner.Process(ctx, f.actors[0], run); e == nil {
		t.Fatal("finished run accepted again")
	}
	if calls != 3 {
		t.Fatalf("model called %d times, want 3", calls)
	}
	// A later worker pass takes the fixture's other jobs but not this one.
	if e = runner.Tick(ctx); e != nil {
		t.Fatal(e)
	}
	if n := f.count(t, `SELECT steps FROM app.agent_runs WHERE workspace_id=$1 AND id=$2`, run); n != 3 {
		t.Fatalf("the finished run took %d steps, want 3", n)
	}
	if n := f.count(t, `SELECT count(*) FROM app.proposals WHERE workspace_id=$1 AND created_by_agent=$2`, run); n != 1 {
		t.Fatalf("%d proposals, want 1", n)
	}
	if status := f.status(t, "/agent-runs/"+run.String()); status != "completed" {
		t.Fatalf("status %q", status)
	}
}

// Two workers that pick up the same job do its work, and pay for it, once.
func TestTwoWorkersRunAJobOnce(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	o := f.objects[0]
	var mu sync.Mutex
	calls := 0
	provider := modelFunc(func(context.Context, llm.Request) (llm.Response, error) {
		mu.Lock()
		calls++
		mu.Unlock()
		time.Sleep(200 * time.Millisecond)
		return llm.Response{JSON: json.RawMessage(`{"task_id":"` + o.Task.String() + `","version":1,"start":"2030-01-01T00:00:00Z","due":"2030-01-04T00:00:00Z"}`), InputTokens: 10, OutputTokens: 10}, nil
	})
	run, e := f.ps.Enqueue(ctx, f.sessions[0], "reschedule_task", []uuid.UUID{o.Task})
	if e != nil {
		t.Fatal(e)
	}
	errs := make([]error, 2)
	var wg sync.WaitGroup
	for i := range errs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			runner := proposals.Runner{Store: f.ps, Provider: provider, Limits: f.limits(), Logger: f.logger}
			errs[i] = runner.Process(ctx, f.actors[0], run)
		}()
	}
	wg.Wait()
	if (errs[0] == nil) == (errs[1] == nil) {
		t.Fatalf("want exactly one success: %v / %v", errs[0], errs[1])
	}
	if n := f.count(t, `SELECT count(*) FROM app.proposals WHERE workspace_id=$1 AND created_by_agent=$2`, run); n != 1 || calls != 1 {
		t.Fatalf("%d proposals from %d model calls, want 1 from 1", n, calls)
	}
}

// Resending a message after a lost response returns the original message and
// notifies the mentioned person once.
func TestResentMessageIsStoredOnce(t *testing.T) {
	f := newAccessFixture(t)
	o := f.objects[0]
	member, s := f.join(t, "member")
	path := "/channels/" + o.Channel.String() + "/messages"
	body := map[string]interface{}{"body": "Please look", "thread_id": nil, "client_id": "018f0000-0000-7000-8000-00000000000a", "mention_ids": []string{f.memberID(t, s.User.ID)}}
	first := decode[chat.Message](t, f.users[0].request("POST", path, body, true), 200)
	again := decode[chat.Message](t, f.users[0].request("POST", path, body, true), 200)
	if again.ID != first.ID {
		t.Fatal("the message was stored twice")
	}
	// The same key from someone else must not return or replace the first message.
	if w := member.request("POST", path, body, true); w.Code != 409 {
		t.Fatalf("another person's reuse of the key: %d %s", w.Code, w.Body)
	}
	if n := f.count(t, `SELECT count(*) FROM app.events WHERE workspace_id=$1 AND object_id=$2`, first.ID); n != 1 {
		t.Fatalf("%d events, want 1", n)
	}
	if n := f.count(t, `SELECT count(*) FROM app.links WHERE workspace_id=$1 AND from_object=$2 AND link_type='mentions'`, first.ID); n != 1 {
		t.Fatalf("%d mentions, want 1", n)
	}
}
