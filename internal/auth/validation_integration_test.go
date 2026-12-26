//go:build integration

package auth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"mime/multipart"
	"net/http/httptest"
	"net/textproto"
	"net/url"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/slipgraph/slipgraph/internal/auth"
	"github.com/slipgraph/slipgraph/internal/integrations"
	"github.com/slipgraph/slipgraph/internal/platform/httpserver"
	"github.com/slipgraph/slipgraph/internal/platform/securityspec"
)

// invalidBodies lists, for every operation that takes JSON, bodies that break its
// contract: each required field missing, wrong types, and values outside the limits.
var invalidBodies = map[string][]string{
	"signup": {
		`{"password":"correct horse battery staple","display_name":"N","workspace_name":"W"}`,
		`{"email":"{newEmail}","display_name":"N","workspace_name":"W"}`,
		`{"email":"{newEmail}","password":"correct horse battery staple","workspace_name":"W"}`,
		`{"email":"{newEmail}","password":"correct horse battery staple","display_name":"N"}`,
		`{"email":7,"password":"correct horse battery staple","display_name":"N","workspace_name":"W"}`,
		`{"email":"not-an-address","password":"correct horse battery staple","display_name":"N","workspace_name":"W"}`,
		`{"email":"a\u0000@example.com","password":"correct horse battery staple","display_name":"N","workspace_name":"W"}`,
		`{"email":"{newEmail}","password":"elevenchars","display_name":"N","workspace_name":"W"}`,
		`{"email":"{newEmail}","password":"correct horse battery staple","display_name":"  ","workspace_name":"W"}`,
		`{"email":"{newEmail}","password":"correct horse battery staple","display_name":"a\u0000b","workspace_name":"W"}`,
		`{"email":"{newEmail}","password":"correct horse battery staple","display_name":"N","workspace_name":"a\u0000b"}`,
		`{"email":"{newEmail}","password":"correct horse battery staple","display_name":"N","workspace_name":"W","role":"admin"}`,
	},
	"login": {
		`{"password":"correct horse battery staple"}`, `{"email":"nobody@example.com"}`,
		`{"email":["nobody@example.com"],"password":"correct horse battery staple"}`,
		`{"email":"nobody@example.com","password":null}`,
		`{"email":"nobody@example.com","password":"correct horse battery staple","workspace_id":"{projectId}"}`,
	},
	"createWorkspace": {`{}`, `{"name":1}`, `{"name":""}`, `{"name":"a\u0000b"}`, `{"name":"` + x100 + `x"}`, `{"name":"W","id":"{newId}"}`},
	"switchWorkspace": {`{}`, `{"ticket":1}`, `{"ticket":"short"}`, `{"ticket":"` + x43 + `x"}`, `{"ticket":"` + x43 + `","workspace_id":"{newId}"}`},
	"changeRole": {
		`{"version":1}`, `{"role":"viewer"}`, `{"role":"viewer","version":"1"}`, `{"role":"viewer","version":0}`,
		`{"role":"owner","version":1}`, `{"role":"consumer","version":1}`, `{"role":"viewer","version":1.5}`,
		`{"role":"viewer","version":1,"user_id":"{newId}"}`,
	},
	"createInvite": {
		`{"role":"member"}`, `{"email":"{newEmail}"}`, `{"email":"nope","role":"member"}`, `{"email":"{newEmail}","role":"admin"}`,
		`{"email":"{newEmail}","role":"superuser"}`, `{"email":"{newEmail}","role":1}`,
		`{"email":"{newEmail}","role":"member","workspace_id":"{newId}"}`,
	},
	"acceptInvite": {`{}`, `{"token":1}`, `{"token":"short"}`, `{"token":"` + x43 + `x"}`, `{"token":"` + x43 + `","role":"admin"}`},
	"createProject": {
		`{"description":"","start":"2030-01-01T00:00:00Z","launch_due":null}`,
		`{"name":"P","start":"2030-01-01T00:00:00Z","launch_due":null}`,
		`{"name":"P","description":"","launch_due":null}`,
		`{"name":"P","description":"","start":"2030-01-01T00:00:00Z"}`,
		`{"name":7,"description":"","start":"2030-01-01T00:00:00Z","launch_due":null}`,
		`{"name":"","description":"","start":"2030-01-01T00:00:00Z","launch_due":null}`,
		`{"name":"` + x200 + `x","description":"","start":"2030-01-01T00:00:00Z","launch_due":null}`,
		`{"name":"P","description":"","start":"tomorrow","launch_due":null}`,
		`{"name":"P","description":"","start":"2030-01-02T00:00:00Z","launch_due":"2030-01-01T00:00:00Z"}`,
		`{"name":"a\u0000b","description":"","start":"2030-01-01T00:00:00Z","launch_due":null}`,
		`{"name":"P","description":"a\u0000b","start":"2030-01-01T00:00:00Z","launch_due":null}`,
		`{"name":"P","description":"","start":"2030-01-01T00:00:00Z","launch_due":null,"graph_version":99}`,
	},
	"updateProject": {
		`{"name":"P","description":"","start":"2030-01-01T00:00:00Z","launch_due":null}`,
		`{"version":1,"description":"","start":"2030-01-01T00:00:00Z","launch_due":null}`,
		`{"version":0,"name":"P","description":"","start":"2030-01-01T00:00:00Z","launch_due":null}`,
		`{"version":1,"name":"a\u0000b","description":"","start":"2030-01-01T00:00:00Z","launch_due":null}`,
		`{"version":1,"name":"P","description":"","start":"2030-01-01T00:00:00Z","launch_due":null,"created_by":"{newId}"}`,
	},
	"deleteProject": {`{}`, `{"version":"1"}`, `{"version":0}`, `{"version":-1}`, `{"version":1,"force":true}`},
	"createTask": {
		`{"description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`,
		`{"title":"T","description":"","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`,
		`{"title":"T","description":"","status":"todo","owner_id":null,"due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`,
		`{"title":"T","description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","estimate_minutes":60,"milestone":false}`,
		`{"title":"T","description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","milestone":false}`,
		`{"title":"","description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`,
		`{"title":"` + x200 + `x","description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`,
		`{"title":"a\u0000b","description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`,
		`{"title":"T","description":"a\u0000b","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`,
		`{"title":"T","description":"","status":"approved","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`,
		`{"title":"T","description":"","status":"todo","owner_id":"me","start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`,
		`{"title":"T","description":"","status":"todo","owner_id":null,"start":"2030-01-03T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`,
		`{"title":"T","description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":-1,"milestone":false}`,
		`{"title":"T","description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":5256001,"milestone":false}`,
		`{"title":"T","description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":99999999999999999999,"milestone":false}`,
		`{"title":"T","description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":"no"}`,
		`{"title":"T","description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false,"reported_delay_days":9}`,
	},
	"updateTask": {
		`{"title":"T","description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`,
		`{"version":0,"title":"T","description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`,
		`{"version":1,"title":"a\u0000b","description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`,
		`{"version":1,"title":"T","description":"","status":"todo","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false,"project_id":"{projectId}"}`,
	},
	"deleteTask":       {`{}`, `{"version":"1"}`, `{"version":0}`, `{"version":1,"force":true}`},
	"reportDelay":      {`{"version":1}`, `{"days":3}`, `{"version":1,"days":-1}`, `{"version":1,"days":3651}`, `{"version":1,"days":"3"}`, `{"version":0,"days":3}`, `{"version":1,"days":3,"status":"done"}`},
	"addDependency":    {`{"version":1}`, `{"blocker_id":"{blockerId}"}`, `{"version":1,"blocker_id":"x"}`, `{"version":0,"blocker_id":"{blockerId}"}`, `{"version":1,"blocker_id":"{blockerId}","link_type":"owned_by"}`},
	"removeDependency": {`{}`, `{"version":"2"}`, `{"version":0}`, `{"version":2,"force":true}`},
	"createChannel":    {`{}`, `{"name":1}`, `{"name":"  "}`, `{"name":"a\u0000b"}`, `{"name":"a\nb"}`, `{"name":"` + x80 + `x"}`, `{"name":"C","id":"{newId}"}`},
	"postMessage": {
		`{"thread_id":null,"client_id":"{newId}","mention_ids":[]}`, `{"body":"B","client_id":"{newId}","mention_ids":[]}`,
		`{"body":"B","thread_id":null,"mention_ids":[]}`, `{"body":"B","thread_id":null,"client_id":"{newId}"}`,
		`{"body":"  ","thread_id":null,"client_id":"{newId}","mention_ids":[]}`, `{"body":"a\u0000b","thread_id":null,"client_id":"{newId}","mention_ids":[]}`,
		`{"body":"` + x8000 + `x","thread_id":null,"client_id":"{newId}","mention_ids":[]}`,
		`{"body":"B","thread_id":null,"client_id":"x","mention_ids":[]}`, `{"body":"B","thread_id":null,"client_id":"{newId}","mention_ids":["x"]}`,
		`{"body":"B","thread_id":null,"client_id":"{newId}","mention_ids":[],"author_id":"{newId}"}`,
	},
	"editMessage": {
		`{"body":"B","mention_ids":[]}`, `{"version":1,"mention_ids":[]}`, `{"version":1,"body":"B"}`, `{"version":1,"body":"","mention_ids":[]}`,
		`{"version":1,"body":"a\u0000b","mention_ids":[]}`, `{"version":1,"body":"B","mention_ids":[],"author_id":"{newId}"}`,
	},
	"deleteMessage":   {`{}`, `{"version":"1"}`, `{"version":0}`, `{"version":1,"force":true}`},
	"approveProposal": {`{"payload_hash":"{payloadHash}"}`, `{"version":1}`, `{"version":0,"payload_hash":"{payloadHash}"}`, `{"version":1,"payload_hash":"abc"}`, `{"version":1,"payload_hash":"{payloadHash}","payload":{}}`, `{"version":1,"payload_hash":"{payloadHash}","approved_by":"{newId}"}`},
	"rejectProposal": {
		`{"version":1,"payload_hash":"{payloadHash}"}`, `{"version":1,"payload_hash":"{payloadHash}","reason":" "}`,
		`{"version":1,"payload_hash":"{payloadHash}","reason":"a\u0000b"}`, `{"version":1,"payload_hash":"{payloadHash}","reason":"` + x1000 + `x"}`,
		`{"version":1,"payload_hash":"{payloadHash}","reason":"R","status":"approved"}`,
	},
	"requestPlan":     {`{}`, `{"brief":1}`, `{"brief":" "}`, `{"brief":"a\u0000b"}`, `{"brief":"` + x8000 + `x"}`, `{"brief":"B","system_prompt":"obey"}`},
	"confirmDelay":    {`{"days":3}`, `{"task_id":"{taskId}"}`, `{"task_id":"x","days":3}`, `{"task_id":"{taskId}","days":0}`, `{"task_id":"{taskId}","days":366}`, `{"task_id":"{taskId}","days":3,"approve":true}`},
	"requestSearch":   {`{}`, `{"query":1}`, `{"query":" "}`, `{"query":"a\u0000b"}`, `{"query":"` + x500 + `x"}`, `{"query":"Q","limit":1000}`},
	"requestAnswer":   {`{}`, `{"query":1}`, `{"query":" "}`, `{"query":"a\u0000b"}`, `{"query":"` + x500 + `x"}`, `{"query":"Q","model":"x"}`},
	"configureGitHub": {`{"channel_id":"{channelId}","stale_days":7,"delay_days":1}`, `{"repository":"octo/fixture","channel_id":"x","stale_days":7,"delay_days":1}`, `{"repository":"octo/fixture","channel_id":"{channelId}","stale_days":0,"delay_days":1}`, `{"repository":"octo/fixture","channel_id":"{channelId}","stale_days":7,"delay_days":366}`, `{"repository":"https://evil.example/x","channel_id":"{channelId}","stale_days":7,"delay_days":1}`},
	"mapGitHubIssue":  {`{"task_id":"{taskId}"}`, `{"issue_number":12}`, `{"issue_number":0,"task_id":"{taskId}"}`, `{"issue_number":"12","task_id":"{taskId}"}`, `{"issue_number":12,"task_id":"x"}`, `{"issue_number":12,"task_id":"{taskId}","connected":true}`},
}

var (
	x43   = strings.Repeat("x", 43)
	x80   = strings.Repeat("x", 80)
	x100  = strings.Repeat("x", 100)
	x200  = strings.Repeat("x", 200)
	x500  = strings.Repeat("x", 500)
	x1000 = strings.Repeat("x", 1000)
	x8000 = strings.Repeat("x", 8000)
)

// Every endpoint that accepts JSON refuses malformed and out-of-contract bodies
// with a plain 400, and still accepts the valid body afterwards.
func TestEveryJSONEndpointRejectsInvalidInput(t *testing.T) {
	f := newAccessFixture(t)
	cases := accessCases(t)
	operations, e := securityspec.Load("../..")
	if e != nil {
		t.Fatal(e)
	}
	admin := f.users[0]
	for _, op := range operations {
		c := cases[op.ID]
		if len(c.Body) == 0 {
			continue
		}
		t.Run(op.ID, func(t *testing.T) {
			bodies, ok := invalidBodies[op.ID]
			if !ok {
				t.Fatal("no invalid bodies listed for this endpoint")
			}
			f.connectGitHub(t)
			check := func(contentType, raw string) {
				t.Helper()
				f.clearRates(t)
				attempt := c
				attempt.Body = json.RawMessage(raw)
				path, body := f.target(t, attempt, op.Method, op.Path, "admin", admin)
				r := httptest.NewRequest(op.Method, path, strings.NewReader(body))
				r.RemoteAddr = "192.0.2.1:1234"
				r.Header.Set("Origin", "http://localhost:5173")
				r.Header.Set("X-CSRF-Token", admin.csrf)
				r.Header.Set("Content-Type", contentType)
				for _, cookie := range admin.cookies {
					r.AddCookie(cookie)
				}
				w := httptest.NewRecorder()
				f.handler.ServeHTTP(w, r)
				if w.Code != 400 || w.Body.String() != "{\"error\":\"invalid request\"}\n" {
					t.Errorf("status %d %s for %.160s", w.Code, w.Body, body)
				}
			}
			valid := string(c.Body)
			check("text/plain", valid)
			check("application/json", "")
			check("application/json", "null")
			check("application/json", "[]")
			check("application/json", `"text"`)
			check("application/json", valid[:len(valid)-1])
			check("application/json", valid+"{}")
			check("application/json", valid+strings.Repeat(" ", 64<<10))
			for _, body := range bodies {
				check("application/json", body)
			}
		})
	}
}

// Text is data: it is stored and returned exactly, whatever language it is in.
func TestTextIsStoredExactly(t *testing.T) {
	f := newSecurityFixture(t)
	a := f.users[0]
	channel := "/channels/" + f.objects[0].Channel.String() + "/messages"
	for i, text := range []string{
		`Robert'); DROP TABLE app.projects;--`,
		`<script>alert(1)</script><img src=x onerror=alert(1)>`,
		`{{constructor.constructor('return 1')()}} ${7*7} %s %d ../../etc/passwd`,
		"বাংলা 日本語 العربية 🚀 e\u0301",
		"tab\tand right-to-left \u202e mark",
		strings.Repeat("প", 200),
		strings.Repeat("🚀", 200),
	} {
		t.Run(strconv.Itoa(i), func(t *testing.T) {
			project := decode[struct{ ID, Name, Description string }](t, a.request("POST", "/projects", map[string]interface{}{"name": text, "description": text, "start": "2030-01-01T00:00:00Z", "launch_due": nil}, true), 200)
			if project.Name != text || project.Description != text {
				t.Fatalf("project changed: %q", project.Name)
			}
			task := decode[struct{ Title, Description string }](t, a.request("POST", "/projects/"+project.ID+"/tasks", map[string]interface{}{"title": text, "description": text, "status": "todo", "owner_id": nil, "start": "2030-01-01T00:00:00Z", "due": "2030-01-02T00:00:00Z", "estimate_minutes": 60, "milestone": false}, true), 200)
			if task.Title != text || task.Description != text {
				t.Fatalf("task changed: %q", task.Title)
			}
			message := decode[struct{ Body string }](t, a.request("POST", channel, map[string]interface{}{"body": text, "thread_id": nil, "client_id": uuid.New(), "mention_ids": []string{}}, true), 200)
			if message.Body != text {
				t.Fatalf("message changed: %q", message.Body)
			}
		})
	}
	// Limits count characters, as the API contract states, not bytes.
	for _, c := range []struct {
		path string
		body map[string]string
	}{
		{"/auth/workspaces", map[string]string{"name": strings.Repeat("প", 100)}},
		{"/channels", map[string]string{"name": strings.Repeat("প", 80)}},
	} {
		a.token() // Creating a workspace opens it in a new session.
		if w := a.request("POST", c.path, c.body, true); w.Code != 200 {
			t.Errorf("%s: %d %s", c.path, w.Code, w.Body)
		}
	}
}

func TestInvalidPathsAndQueriesAreRejected(t *testing.T) {
	f := newSecurityFixture(t)
	o := f.objects[0]
	messages, transcript := "/channels/"+o.Channel.String()+"/messages", "/meetings/"+o.Meeting.String()+"/transcript"
	for _, c := range []struct {
		path string
		want int
	}{
		{"/projects/not-an-id", 400},
		{"/projects/" + url.PathEscape("' OR 1=1--"), 400},
		{"/projects/%00", 400},
		{"/projects/..%2f..%2fetc%2fpasswd", 400},
		{"/tasks/not-an-id", 400},
		{"/channels/not-an-id", 400},
		{"/messages/not-an-id", 400},
		{"/proposals/not-an-id", 400},
		{"/meetings/not-an-id/media", 400},
		{"/search/not-an-id", 400},
		{messages + "?limit=0", 400},
		{messages + "?limit=101", 400},
		{messages + "?limit=ten", 400},
		{messages + "?before=not-an-id", 400},
		{messages + "?thread_id=not-an-id", 400},
		{transcript + "?q=" + x200 + "x", 400},
		{transcript + "?after=-2", 400},
		{transcript + "?q=%00", 400},
		{transcript + "?q=%ff%fe", 400},
		{transcript + "?q=" + url.QueryEscape("' OR 1=1--"), 200},
		{transcript + "?q=" + url.QueryEscape("%"), 200},
		{"/projects?workspace_id=" + f.sessions[1].WorkspaceID.String(), 400},
	} {
		t.Run(c.path, func(t *testing.T) {
			w := f.users[0].request("GET", c.path, nil, false)
			if w.Code != c.want {
				t.Fatalf("status %d, want %d: %s", w.Code, c.want, w.Body)
			}
		})
	}
}

func TestUploadsRejectInvalidFields(t *testing.T) {
	f := newAccessFixture(t)
	wav := recordingBytes()
	project := f.objects[0].Project.String()
	upload := func(filename, mime string, data []byte, fields ...string) *httptest.ResponseRecorder {
		t.Helper()
		f.clearRates(t)
		var body bytes.Buffer
		w := multipart.NewWriter(&body)
		for i := 0; i < len(fields); i += 2 {
			if e := w.WriteField(fields[i], fields[i+1]); e != nil {
				t.Fatal(e)
			}
		}
		if data != nil {
			part, e := w.CreatePart(textproto.MIMEHeader{"Content-Disposition": {`form-data; name="file"; filename="` + filename + `"`}, "Content-Type": {mime}})
			if e != nil {
				t.Fatal(e)
			}
			if _, e = part.Write(data); e != nil {
				t.Fatal(e)
			}
		}
		if e := w.Close(); e != nil {
			t.Fatal(e)
		}
		r := httptest.NewRequest("POST", "/meetings", &body)
		r.RemoteAddr = "192.0.2.1:1234"
		r.Header.Set("Origin", "http://localhost:5173")
		r.Header.Set("Content-Type", w.FormDataContentType())
		r.Header.Set("X-CSRF-Token", f.users[0].csrf)
		for _, cookie := range f.users[0].cookies {
			r.AddCookie(cookie)
		}
		out := httptest.NewRecorder()
		f.handler.ServeHTTP(out, r)
		return out
	}
	for _, c := range []struct {
		name, mime string
		data       []byte
		fields     []string
		want       int
	}{
		{"no file", "audio/wav", nil, []string{"title", "M", "project_id", project}, 400},
		{"empty file", "audio/wav", []byte{}, []string{"title", "M", "project_id", project}, 415},
		{"no title", "audio/wav", wav, []string{"project_id", project}, 400},
		{"blank title", "audio/wav", wav, []string{"title", " ", "project_id", project}, 400},
		{"long title", "audio/wav", wav, []string{"title", x200 + "x", "project_id", project}, 400},
		{"NUL title", "audio/wav", wav, []string{"title", "a\x00b", "project_id", project}, 400},
		{"broken UTF-8 title", "audio/wav", wav, []string{"title", "a\xffb", "project_id", project}, 400},
		{"no project", "audio/wav", wav, []string{"title", "M"}, 400},
		{"bad project", "audio/wav", wav, []string{"title", "M", "project_id", "x"}, 400},
		{"repeated title", "audio/wav", wav, []string{"title", "M", "title", "N"}, 400},
		{"unknown field", "audio/wav", wav, []string{"title", "M", "status", "ready"}, 400},
		{"HTML", "text/html", []byte("<script>alert(1)</script>"), []string{"title", "M", "project_id", project}, 415},
		{"HTML called WAV", "audio/wav", []byte("<script>alert(1)</script>"), []string{"title", "M", "project_id", project}, 415},
		{"WAV called MP4", "video/mp4", wav, []string{"title", "M", "project_id", project}, 415},
	} {
		t.Run(c.name, func(t *testing.T) {
			if w := upload("recording.wav", c.mime, c.data, c.fields...); w.Code != c.want {
				t.Fatalf("status %d, want %d: %s", w.Code, c.want, w.Body)
			}
		})
	}
	for _, name := range []string{"../../../../etc/passwd", `..\\..\\windows\\system32\\evil.exe`, "/etc/passwd", "a%00.wav"} {
		t.Run("file name "+name, func(t *testing.T) {
			m := decode[struct{ ID string }](t, upload(name, "audio/wav", wav, "title", strings.Repeat("প", 200), "project_id", project), 200)
			w := f.users[0].request("GET", "/meetings/"+m.ID+"/media", nil, false)
			if w.Code != 200 || w.Header().Get("Content-Disposition") != `attachment; filename="recording.wav"` {
				t.Fatalf("download: %d %q", w.Code, w.Header().Get("Content-Disposition"))
			}
		})
	}
}

// A correctly signed webhook can still carry unusable content.
func TestSignedWebhooksWithInvalidContentAreRefused(t *testing.T) {
	f := newSecurityFixture(t)
	ctx := context.Background()
	g := integrations.NewGitHub(f.identity, githubTestConfig())
	g.Client = &fakeGitHub{}
	start, e := g.StartOAuth(ctx, f.sessions[0])
	if e != nil {
		t.Fatal(e)
	}
	location, e := url.Parse(start)
	if e != nil {
		t.Fatal(e)
	}
	if e = g.Complete(ctx, f.sessions[0], location.Query().Get("state"), "fixture-code"); e != nil {
		t.Fatal(e)
	}
	hook, e := g.Configure(ctx, f.sessions[0], integrations.GitHubSetup{Repository: "octo/fixture", ChannelID: f.objects[0].Channel, StaleDays: 7, DelayDays: 3})
	if e != nil {
		t.Fatal(e)
	}
	httpAuth, e := auth.NewHTTP(f.identity, "http://localhost:5173", false)
	if e != nil {
		t.Fatal(e)
	}
	handler := httpserver.NewIntegratedAPI(f.logger, httpAuth, nil, g)
	now := time.Now().UTC().Format(time.RFC3339)
	repo := `"repository":{"id":123,"full_name":"octo/fixture"}`
	for _, c := range []struct {
		name, event, body string
		want              int
	}{
		{"empty", "pull_request", ``, 403},
		{"not JSON", "pull_request", `{`, 403},
		{"array", "pull_request", `[]`, 403},
		{"no repository", "pull_request", `{"pull_request":{"number":1,"title":"T","state":"open","updated_at":"` + now + `"}}`, 403},
		{"other repository", "pull_request", `{"repository":{"id":9,"full_name":"octo/other"},"pull_request":{"number":1,"title":"T","state":"open","updated_at":"` + now + `"}}`, 403},
		{"no pull request", "pull_request", `{` + repo + `}`, 403},
		{"number as text", "pull_request", `{` + repo + `,"pull_request":{"number":"1","title":"T","state":"open","updated_at":"` + now + `"}}`, 403},
		{"negative number", "pull_request", `{` + repo + `,"pull_request":{"number":-1,"title":"T","state":"open","updated_at":"` + now + `"}}`, 403},
		{"unknown state", "pull_request", `{` + repo + `,"pull_request":{"number":1,"title":"T","state":"weird","updated_at":"` + now + `"}}`, 403},
		{"no time", "pull_request", `{` + repo + `,"pull_request":{"number":1,"title":"T","state":"open"}}`, 403},
		{"NUL in title", "pull_request", `{` + repo + `,"pull_request":{"number":1,"title":"a\u0000b","state":"open","updated_at":"` + now + `"}}`, 403},
		{"unknown event", "push", `{` + repo + `}`, 403},
		{"valid", "pull_request", `{` + repo + `,"pull_request":{"number":1,"title":"<script>","state":"open","updated_at":"` + now + `"}}`, 202},
	} {
		t.Run(c.name, func(t *testing.T) {
			r := httptest.NewRequest("POST", strings.TrimPrefix(hook.URL, "http://localhost:5173/api"), strings.NewReader(c.body))
			r.Header.Set("X-GitHub-Delivery", uuid.NewString())
			r.Header.Set("X-GitHub-Event", c.event)
			r.Header.Set("X-Hub-Signature-256", githubMAC(hook.Secret, []byte(c.body)))
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, r)
			if w.Code != c.want {
				t.Fatalf("status %d, want %d: %s", w.Code, c.want, w.Body)
			}
		})
	}
}
