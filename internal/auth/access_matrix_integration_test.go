//go:build integration

package auth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/slipgraph/slipgraph/internal/auth"
	"github.com/slipgraph/slipgraph/internal/chat"
	"github.com/slipgraph/slipgraph/internal/platform/securityspec"
	"github.com/slipgraph/slipgraph/internal/proposals"
	"github.com/slipgraph/slipgraph/internal/tasks"
)

// accessFixture adds a member and a viewer to workspace A of the shared fixture.
// Workspace B's admin is the "other workspace" caller.
type accessFixture struct {
	*securityFixture
	callers map[string]*browser
	members map[string]auth.Session
}

func newAccessFixture(t *testing.T) *accessFixture {
	t.Helper()
	f := &accessFixture{securityFixture: newSecurityFixture(t)}
	member, memberSession := f.join(t, "member")
	viewer, viewerSession := f.join(t, "viewer")
	f.callers = map[string]*browser{"admin": f.users[0], "member": member, "viewer": viewer, "other_workspace": f.users[1]}
	f.members = map[string]auth.Session{"admin": f.sessions[0], "member": memberSession, "viewer": viewerSession, "other_workspace": f.sessions[1]}
	return f
}

func (f *accessFixture) anonymous(t *testing.T) *browser {
	t.Helper()
	b := &browser{handler: f.handler, cookies: map[string]*http.Cookie{}, t: t}
	b.token()
	return b
}

// clearRates keeps the many setup requests from tripping limits that have their
// own dedicated tests.
func (f *accessFixture) clearRates(t *testing.T) {
	t.Helper()
	if _, e := f.db.Admin.Exec(context.Background(), `DELETE FROM identity.sessions WHERE kind='rate'`); e != nil {
		t.Fatal(e)
	}
}

// connectGitHub restores both workspaces' connections, which the disconnect
// operation removes, so the order of operations cannot change an outcome.
func (f *accessFixture) connectGitHub(t *testing.T) {
	t.Helper()
	tag, e := f.db.Admin.Exec(context.Background(), `UPDATE app.github_connections SET connected=true`)
	if e != nil || tag.RowsAffected() != 2 {
		t.Fatalf("restored %d connections: %v", tag.RowsAffected(), e)
	}
}

func (f *accessFixture) signup(t *testing.T) (*browser, auth.Session) {
	t.Helper()
	f.clearRates(t)
	b := f.anonymous(t)
	email := uuid.NewString() + "@example.com"
	s := decode[auth.Session](t, b.request("POST", "/auth/signup", map[string]string{"email": email, "password": securityPassword, "display_name": "Person", "workspace_name": "Own"}, true), 200)
	b.token()
	return b, s
}

// join signs a new person up and has them accept an invitation to workspace A.
func (f *accessFixture) join(t *testing.T, role string) (*browser, auth.Session) {
	t.Helper()
	b, s := f.signup(t)
	token := decode[map[string]string](t, f.users[0].request("POST", "/invites", map[string]string{"email": s.User.Email, "role": role}, true), 200)["token"]
	s = decode[auth.Session](t, b.request("POST", "/invites/accept", map[string]string{"token": token}, true), 200)
	b.token()
	return b, s
}

func (f *accessFixture) memberID(t *testing.T, user uuid.UUID) string {
	t.Helper()
	for _, m := range decode[[]auth.Member](t, f.users[0].request("GET", "/members", nil, false), 200) {
		if m.UserID == user {
			return m.ID.String()
		}
	}
	t.Fatal("member not listed")
	return ""
}

type accessCase struct {
	ID         string          `json:"operation_id"`
	Body       json.RawMessage `json:"body"`
	Throwaway  bool            `json:"throwaway"`
	Upload     bool            `json:"upload"`
	Linked     bool            `json:"linked"`
	Admin      int             `json:"admin"`
	Member     int             `json:"member"`
	Viewer     int             `json:"viewer"`
	Anonymous  int             `json:"anonymous"`
	OtherSpace int             `json:"other_workspace"`
}

func accessCases(t *testing.T) map[string]accessCase {
	t.Helper()
	data, e := os.ReadFile("../../api/endpoint-access.json")
	if e != nil {
		t.Fatal(e)
	}
	var rows []accessCase
	if e = json.Unmarshal(data, &rows); e != nil {
		t.Fatal(e)
	}
	cases := map[string]accessCase{}
	for _, row := range rows {
		cases[row.ID] = row
	}
	return cases
}

// target creates untouched resources in workspace A for one request, so a
// successful request by one role can never change the outcome for the next.
func (f *accessFixture) target(t *testing.T, c accessCase, method, path, role string, caller *browser) (string, string) {
	t.Helper()
	ctx := context.Background()
	template := path + string(c.Body)
	o := f.objects[0]
	admin := f.sessions[0]
	start := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	values := map[string]string{"newEmail": uuid.NewString() + "@example.com", "newId": uuid.NewString(), "channelId": o.Channel.String(), "meetingId": o.Meeting.String(), "segmentId": o.Segment.String(), "runId": o.Run.String(), "briefId": o.Brief.String(), "requestId": o.Search.String(), "proposalId": o.Proposal.ID.String(), "payloadHash": o.Proposal.PayloadHash, "routingToken": "invalid", "callerEmail": "nobody@example.com", "projectId": o.Project.String()}
	ts := &tasks.Store{Auth: f.identity}
	if method != "GET" && strings.Contains(template, "{projectId}") {
		p, e := ts.CreateProject(ctx, admin, tasks.ProjectInput{Name: "Target", Start: start})
		if e != nil {
			t.Fatal(e)
		}
		values["projectId"] = p.ID.String()
	}
	if strings.Contains(template, "{taskId}") || strings.Contains(template, "{payloadHash}") {
		p, e := ts.CreateProject(ctx, admin, tasks.ProjectInput{Name: "Target", Start: start})
		if e != nil {
			t.Fatal(e)
		}
		input := tasks.TaskInput{Title: "Target", Status: "todo", Start: start, Due: start.Add(24 * time.Hour), EstimateMinutes: 60}
		task, e := ts.CreateTask(ctx, admin, p.ID, input)
		if e != nil {
			t.Fatal(e)
		}
		blocker, e := ts.CreateTask(ctx, admin, p.ID, input)
		if e != nil {
			t.Fatal(e)
		}
		if c.Linked {
			if _, e = ts.AddDependency(ctx, admin, task.ID, blocker.ID, 1); e != nil {
				t.Fatal(e)
			}
		}
		values["taskId"], values["blockerId"] = task.ID.String(), blocker.ID.String()
		if strings.Contains(template, "{payloadHash}") {
			proposal := f.propose(t, task.ID)
			values["proposalId"], values["payloadHash"] = proposal.ID.String(), proposal.PayloadHash
		}
	}
	if strings.Contains(template, "{messageId}") {
		// Only authors may edit or delete, so roles that can post own the target.
		author := admin
		if role == "member" {
			author = f.members["member"]
		}
		m, e := (&chat.Store{Auth: f.identity}).Post(ctx, author, o.Channel, chat.Input{Body: "Target", ClientID: uuid.New()})
		if e != nil {
			t.Fatal(e)
		}
		values["messageId"] = m.ID.String()
	}
	if strings.Contains(template, "{memberId}") {
		_, s := f.join(t, "member")
		values["memberId"] = f.memberID(t, s.User.ID)
	}
	if strings.Contains(template, "{inviteForStranger}") {
		values["inviteForStranger"] = decode[map[string]string](t, f.users[0].request("POST", "/invites", map[string]string{"email": "stranger@example.com", "role": "member"}, true), 200)["token"]
	}
	if role != "anonymous" && strings.Contains(template, "{callerEmail}") {
		values["callerEmail"] = decode[auth.Session](t, caller.request("GET", "/auth/session", nil, false), 200).User.Email
	}
	if role != "anonymous" && strings.Contains(template, "{ownTicket}") {
		values["ownTicket"] = decode[[]auth.Workspace](t, caller.request("GET", "/auth/workspaces", nil, false), 200)[0].SwitchToken
	}
	pairs := []string{}
	for k, v := range values {
		pairs = append(pairs, "{"+k+"}", v)
	}
	r := strings.NewReplacer(pairs...)
	path = r.Replace(path)
	if c.ID == "completeGitHub" {
		path += "?code=invalid&state=" + strings.Repeat("x", 43)
	}
	return path, r.Replace(string(c.Body))
}

func (f *accessFixture) propose(t *testing.T, task uuid.UUID) proposals.Proposal {
	t.Helper()
	ctx := context.Background()
	start := time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC)
	run, e := f.ps.Enqueue(ctx, f.sessions[0], "reschedule_task", []uuid.UUID{task})
	if e != nil {
		t.Fatal(e)
	}
	data, e := json.Marshal(proposals.RescheduleTask{TaskID: task, Version: 1, Start: start, Due: start.Add(48 * time.Hour)})
	if e != nil {
		t.Fatal(e)
	}
	limits := proposals.DefaultLimits()
	limits.DailyTokens, limits.DailyCostMicroUSD = 100000000, 10000000000
	runner := proposals.Runner{Store: f.ps, Provider: &fixtureProvider{fixture: data}, Limits: limits, Logger: f.logger}
	if e = runner.Process(ctx, f.actors[0], run); e != nil {
		t.Fatal(e)
	}
	page, e := f.ps.List(ctx, f.sessions[0], nil)
	if e != nil {
		t.Fatal(e)
	}
	return page.Items[0]
}

func (b *browser) raw(method, path, body string) *httptest.ResponseRecorder {
	b.t.Helper()
	r := httptest.NewRequest(method, path, bytes.NewReader([]byte(body)))
	r.RemoteAddr = "192.0.2.1:1234"
	r.Header.Set("Origin", "http://localhost:5173")
	r.Header.Set("X-CSRF-Token", b.csrf)
	r.Header.Set("Content-Type", "application/json")
	for _, c := range b.cookies {
		r.AddCookie(c)
	}
	w := httptest.NewRecorder()
	b.handler.ServeHTTP(w, r)
	return w
}

// TestEveryEndpointForEveryRole sends a valid request to every OpenAPI operation as
// every kind of caller. Expected statuses are literals in api/endpoint-access.json.
func TestEveryEndpointForEveryRole(t *testing.T) {
	f := newAccessFixture(t)
	operations, e := securityspec.Load("../..")
	if e != nil {
		t.Fatal(e)
	}
	cases := accessCases(t)
	for _, op := range operations {
		c, ok := cases[op.ID]
		if !ok {
			t.Errorf("%s has no expected access in api/endpoint-access.json", op.ID)
			continue
		}
		for _, expected := range []struct {
			role   string
			status int
		}{{"anonymous", c.Anonymous}, {"other_workspace", c.OtherSpace}, {"viewer", c.Viewer}, {"member", c.Member}, {"admin", c.Admin}} {
			t.Run(op.ID+"/"+expected.role, func(t *testing.T) {
				f.clearRates(t)
				f.connectGitHub(t)
				caller := f.caller(t, c, expected.role)
				path, body := f.target(t, c, op.Method, op.Path, expected.role, caller)
				var w *httptest.ResponseRecorder
				if c.Upload {
					w = uploadRecording(caller, f.objects[0].Project, "audio/wav", recordingBytes(), true, nil)
				} else {
					w = caller.raw(op.Method, path, body)
				}
				if w.Code != expected.status {
					t.Fatalf("status %d, want %d: %s", w.Code, expected.status, w.Body)
				}
				if expected.role == "other_workspace" && strings.Contains(w.Body.String(), f.sessions[0].WorkspaceID.String()) {
					t.Fatal("response names the other workspace")
				}
			})
		}
	}
}

// caller returns the shared session for a role, or a new person where the request
// replaces or ends the session.
func (f *accessFixture) caller(t *testing.T, c accessCase, role string) *browser {
	t.Helper()
	if role == "anonymous" {
		return f.anonymous(t)
	}
	if !c.Throwaway {
		return f.callers[role]
	}
	if role == "member" || role == "viewer" {
		b, _ := f.join(t, role)
		return b
	}
	b, s := f.signup(t)
	if role == "admin" {
		// Workspace A gains a second administrator through the public role change.
		token := decode[map[string]string](t, f.users[0].request("POST", "/invites", map[string]string{"email": s.User.Email, "role": "member"}, true), 200)["token"]
		decode[auth.Session](t, b.request("POST", "/invites/accept", map[string]string{"token": token}, true), 200)
		b.token()
		w := f.users[0].request("PUT", "/members/"+f.memberID(t, s.User.ID)+"/role", map[string]interface{}{"role": "admin", "version": 1}, true)
		if w.Code != 204 {
			t.Fatalf("promote: %d %s", w.Code, w.Body)
		}
	}
	return b
}
