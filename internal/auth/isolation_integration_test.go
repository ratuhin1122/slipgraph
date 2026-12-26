//go:build integration

package auth_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/slipgraph/slipgraph/internal/auth"
	"github.com/slipgraph/slipgraph/internal/chat"
	"github.com/slipgraph/slipgraph/internal/events"
	"github.com/slipgraph/slipgraph/internal/platform/securityspec"
	"github.com/slipgraph/slipgraph/internal/platform/testdb"
)

// view returns everything workspace A's admin can see about the objects that
// workspace B attacks.
func (f *securityFixture) view(t *testing.T) string {
	t.Helper()
	o := f.objects[0]
	var all strings.Builder
	for _, path := range []string{
		"/projects", "/projects/" + o.Project.String(), "/projects/" + o.Project.String() + "/impacts", "/tasks/" + o.Task.String(),
		"/channels", "/channels/" + o.Channel.String() + "/messages", "/members", "/proposals", "/agent-runs/" + o.Run.String(),
		"/briefs/" + o.Brief.String(), "/meetings", "/meetings/" + o.Meeting.String() + "/transcript",
		"/integrations/github", "/integrations/github/events", "/search/" + o.Search.String(),
	} {
		w := f.users[0].request("GET", path, nil, false)
		if w.Code != 200 {
			t.Fatalf("%s: %d %s", path, w.Code, w.Body)
		}
		all.WriteString(path + " " + w.Body.String() + "\n")
	}
	return all.String()
}

func TestOtherWorkspaceCannotReachOrChangeAnything(t *testing.T) {
	f := newSecurityFixture(t)
	a, b := f.objects[0], f.objects[1]
	before := f.view(t)

	t.Run("requests for the other workspace's objects", func(t *testing.T) {
		operations, e := securityspec.Load("../..")
		if e != nil {
			t.Fatal(e)
		}
		for _, op := range operations {
			if op.Scope != "resource" {
				continue
			}
			w := f.users[1].request(op.Method, f.path(op, 0), f.body(op.ID, 0), op.Method != "GET")
			if w.Code != 404 {
				t.Errorf("%s: %d %s", op.ID, w.Code, w.Body)
			}
		}
	})

	// The object in the path belongs to B; only the reference inside is foreign.
	task := func(extra map[string]interface{}) map[string]interface{} {
		body := map[string]interface{}{"title": "Mine", "description": "", "status": "todo", "start": "2030-01-01T00:00:00Z", "due": "2030-01-02T00:00:00Z", "estimate_minutes": 60, "milestone": false}
		for k, v := range extra {
			body[k] = v
		}
		return body
	}
	message := func(body string, thread interface{}, mentions ...string) map[string]interface{} {
		return map[string]interface{}{"body": body, "thread_id": thread, "client_id": uuid.New(), "mention_ids": append([]string{}, mentions...)}
	}
	for _, c := range []struct {
		name, method, path string
		body               interface{}
	}{
		{"foreign task owner on create", "POST", "/projects/" + b.Project.String() + "/tasks", task(map[string]interface{}{"owner_id": a.Member})},
		{"foreign task owner on update", "PUT", "/tasks/" + b.Task.String(), task(map[string]interface{}{"owner_id": a.Member, "version": 1})},
		{"foreign blocker", "POST", "/tasks/" + b.Task.String() + "/dependencies", map[string]interface{}{"version": 1, "blocker_id": a.Blocker}},
		{"foreign blocker removal", "DELETE", "/tasks/" + b.Task.String() + "/dependencies/" + a.Blocker.String(), map[string]interface{}{"version": 1}},
		{"foreign thread", "POST", "/channels/" + b.Channel.String() + "/messages", message("reply", a.Message)},
		{"foreign mention", "POST", "/channels/" + b.Channel.String() + "/messages", message("hello", nil, a.Member.String())},
		{"foreign task link", "POST", "/channels/" + b.Channel.String() + "/messages", message("slipgraph://task/"+a.Task.String(), nil)},
		{"foreign GitHub issue task", "POST", "/integrations/github/links", map[string]interface{}{"issue_number": 12, "task_id": a.Task}},
		{"foreign segment of own meeting", "GET", "/meetings/" + b.Meeting.String() + "/segments/" + a.Segment.String(), nil},
		{"foreign thread listing", "GET", "/channels/" + b.Channel.String() + "/messages?thread_id=" + a.Message.String(), nil},
	} {
		t.Run(c.name, func(t *testing.T) {
			w := f.users[1].request(c.method, c.path, c.body, c.method != "GET")
			if w.Code != 404 {
				t.Fatalf("status %d, want 404: %s", w.Code, w.Body)
			}
		})
	}

	t.Run("recording download", func(t *testing.T) {
		path := "/meetings/" + a.Meeting.String() + "/media"
		ranged := map[string]string{"Range": "bytes=0-3"}
		own := matrixRaw(f.users[0], "GET", path, nil, "http://localhost:5173", "", ranged)
		if own.Code != 206 || own.Body.String() != "RIFF" {
			t.Fatalf("own recording: %d %q", own.Code, own.Body)
		}
		foreign := matrixRaw(f.users[1], "GET", path, nil, "http://localhost:5173", "", ranged)
		if foreign.Code != 404 || strings.Contains(foreign.Body.String(), "RIFF") {
			t.Fatalf("foreign recording: %d", foreign.Code)
		}
	})

	if after := f.view(t); after != before {
		t.Fatalf("workspace A changed\nbefore:\n%s\nafter:\n%s", before, after)
	}
}

// Belonging to both workspaces does not merge them: only the signed-in one is visible.
func TestMemberOfBothWorkspacesSeesOnlyTheCurrentOne(t *testing.T) {
	f := newAccessFixture(t)
	person, own := f.signup(t)
	mine := decode[struct {
		ID string `json:"id"`
	}](t, person.request("POST", "/projects", map[string]interface{}{"name": "Mine", "description": "", "start": "2030-01-01T00:00:00Z", "launch_due": nil}, true), 200)
	token := decode[map[string]string](t, f.users[0].request("POST", "/invites", map[string]string{"email": own.User.Email, "role": "member"}, true), 200)["token"]
	joined := decode[auth.Session](t, person.request("POST", "/invites/accept", map[string]string{"token": token}, true), 200)
	person.token()
	if joined.WorkspaceID != f.sessions[0].WorkspaceID {
		t.Fatal("accepting an invitation did not open the inviting workspace")
	}
	shared := "/projects/" + f.objects[0].Project.String()
	decode[json.RawMessage](t, person.request("GET", shared, nil, false), 200)
	decode[map[string]string](t, person.request("GET", "/projects/"+mine.ID, nil, false), 404)

	old := &browser{handler: f.handler, cookies: map[string]*http.Cookie{}, csrf: person.csrf, t: t}
	for name, cookie := range person.cookies {
		old.cookies[name] = cookie
	}
	ticket := ""
	for _, w := range decode[[]auth.Workspace](t, person.request("GET", "/auth/workspaces", nil, false), 200) {
		if w.ID == own.WorkspaceID {
			ticket = w.SwitchToken
		}
	}
	decode[auth.Session](t, person.request("POST", "/auth/workspace-switch", map[string]string{"ticket": ticket}, true), 200)
	person.token()
	decode[json.RawMessage](t, person.request("GET", "/projects/"+mine.ID, nil, false), 200)
	decode[map[string]string](t, person.request("GET", shared, nil, false), 404)
	// The session for the previous workspace ended with the switch.
	decode[map[string]string](t, old.request("GET", shared, nil, false), 401)
}

func TestLiveUpdatesStayInsideTheWorkspace(t *testing.T) {
	f := newSecurityFixture(t)
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	server := httptest.NewServer(f.handler)
	t.Cleanup(server.Close)
	dispatch := func() {
		t.Helper()
		d := events.Dispatcher{Pool: f.db.Pool, Sessions: f.identity, Logger: f.logger, Consumers: []events.Consumer{{Name: "isolation-fanout", Handle: f.broker.Consume}}}
		if e := d.Dispatch(ctx); e != nil {
			t.Fatal(e)
		}
	}
	open := func(user *browser) *websocket.Conn {
		t.Helper()
		r := &http.Request{Header: http.Header{"Origin": {"http://localhost:5173"}}}
		for _, cookie := range user.cookies {
			r.AddCookie(cookie)
		}
		conn, _, e := websocket.Dial(ctx, "ws"+strings.TrimPrefix(server.URL, "http")+"/realtime", &websocket.DialOptions{HTTPHeader: r.Header})
		if e != nil {
			t.Fatal(e)
		}
		t.Cleanup(func() { _ = conn.CloseNow() })
		return conn
	}
	send := func(conn *websocket.Conn, frame string) {
		t.Helper()
		if e := conn.Write(ctx, websocket.MessageText, []byte(frame)); e != nil {
			t.Fatal(e)
		}
	}
	// until returns every frame received up to and including the one containing want.
	until := func(conn *websocket.Conn, want string) string {
		t.Helper()
		wait, stop := context.WithTimeout(ctx, 10*time.Second)
		defer stop()
		seen := ""
		for !strings.Contains(seen, want) {
			_, data, e := conn.Read(wait)
			if e != nil {
				t.Fatalf("waiting for %s after %q: %v", want, seen, e)
			}
			seen += string(data) + "\n"
		}
		return seen
	}
	post := func(index int, body string) string {
		t.Helper()
		m := decode[chat.Message](t, f.users[index].request("POST", "/channels/"+f.objects[index].Channel.String()+"/messages", map[string]interface{}{"body": body, "thread_id": nil, "client_id": uuid.New(), "mention_ids": []string{}}, true), 200)
		return m.ID.String()
	}

	dispatch() // Deliver the fixture's own events before anyone listens.
	channelA, channelB := f.objects[0].Channel.String(), f.objects[1].Channel.String()
	socketA, socketB := open(f.users[0]), open(f.users[1])
	until(socketA, `"ready"`)
	until(socketB, `"ready"`)
	send(socketA, `{"type":"subscribe","channel_id":"`+channelA+`"}`)
	send(socketB, `{"type":"subscribe","channel_id":"`+channelB+`"}`)
	until(socketA, `"subscribed"`)
	until(socketB, `"subscribed"`)

	send(socketA, `{"type":"typing","channel_id":"`+channelA+`","active":true}`)
	secret := post(0, "A only")
	dispatch()
	until(socketA, secret)
	marker := post(1, "B only")
	dispatch()
	seen := until(socketB, marker)
	if strings.Contains(seen, secret) || strings.Contains(seen, channelA) || strings.Contains(seen, "A only") {
		t.Fatalf("workspace B received workspace A activity: %s", seen)
	}

	send(socketB, `{"type":"subscribe","channel_id":"`+channelB+`","workspace_id":"`+f.sessions[0].WorkspaceID.String()+`"}`)
	until(socketB, `"invalid_frame"`)
}

func TestRuntimeDatabaseRoleHasNoPrivilegedAccess(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	for _, c := range []struct{ name, query, want string }{
		{"connects as the application role", `SELECT current_user::text`, "slipgraph_app"},
		{"superuser", `SELECT rolsuper::text FROM pg_roles WHERE rolname='slipgraph_app'`, "false"},
		{"bypasses RLS", `SELECT rolbypassrls::text FROM pg_roles WHERE rolname='slipgraph_app'`, "false"},
		{"creates roles", `SELECT rolcreaterole::text FROM pg_roles WHERE rolname='slipgraph_app'`, "false"},
		{"creates databases", `SELECT rolcreatedb::text FROM pg_roles WHERE rolname='slipgraph_app'`, "false"},
		{"belongs to other roles", `SELECT count(*)::text FROM pg_auth_members m JOIN pg_roles r ON r.oid=m.member WHERE r.rolname='slipgraph_app'`, "0"},
		{"owns relations", `SELECT count(*)::text FROM pg_class WHERE relowner='slipgraph_app'::regrole`, "0"},
		{"owns schemas", `SELECT count(*)::text FROM pg_namespace WHERE nspowner='slipgraph_app'::regrole`, "0"},
		{"tenant tables exist", `SELECT (count(*)>0)::text FROM pg_class WHERE relnamespace='app'::regnamespace AND relkind IN ('r','p')`, "true"},
		{"tenant tables without enabled and forced RLS", `SELECT count(*)::text FROM pg_class WHERE relnamespace='app'::regnamespace AND relkind IN ('r','p') AND NOT (relrowsecurity AND relforcerowsecurity)`, "0"},
	} {
		t.Run(c.name, func(t *testing.T) {
			var got string
			if e := db.Pool.QueryRow(ctx, c.query).Scan(&got); e != nil || got != c.want {
				t.Fatalf("got %q, want %q: %v", got, c.want, e)
			}
		})
	}
}
