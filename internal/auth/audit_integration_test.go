//go:build integration

package auth_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/google/uuid"
	"github.com/slipgraph/slipgraph/internal/auth"
	"github.com/slipgraph/slipgraph/internal/platform/httpserver"
	"github.com/slipgraph/slipgraph/internal/platform/logging"
	"github.com/slipgraph/slipgraph/internal/proposals"
)

// auditRow is what an auditor sees: who did what, and the state on both sides.
func (f *securityFixture) auditRows(t *testing.T, workspace uuid.UUID, object uuid.UUID) []string {
	t.Helper()
	ctx := context.Background()
	if e := f.dispatcher(f.broker).Dispatch(ctx); e != nil {
		t.Fatal(e)
	}
	rows, e := f.db.Admin.Query(ctx, `SELECT a.event_type,a.actor_kind,coalesce(a.payload->'before'->>'status',a.payload->'before'->>'role','-'),coalesce(a.payload->'after'->>'status',a.payload->'after'->>'role',a.payload->'after'->>'locked','-'),a.actor_id FROM app.audit_log a JOIN app.events e ON e.workspace_id=a.workspace_id AND e.id=a.event_id WHERE a.workspace_id=$1 AND e.object_id=$2 ORDER BY a.sequence`, workspace, object)
	if e != nil {
		t.Fatal(e)
	}
	defer rows.Close()
	result := []string{}
	for rows.Next() {
		var event, kind, before, after string
		var actor uuid.UUID
		if e = rows.Scan(&event, &kind, &before, &after, &actor); e != nil {
			t.Fatal(e)
		}
		who := kind
		if actor == f.sessions[0].User.ID {
			who += " A"
		}
		result = append(result, event+" by "+who+": "+before+" > "+after)
	}
	if e = rows.Err(); e != nil {
		t.Fatal(e)
	}
	return result
}

func sameRows(t *testing.T, got []string, want ...string) {
	t.Helper()
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Errorf("audit rows\n%s\nwant\n%s", strings.Join(got, "\n"), strings.Join(want, "\n"))
	}
}

func TestAuditRecordsWhoChangedWhat(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	a := f.users[0]
	workspace := f.sessions[0].WorkspaceID
	decide := func(p proposals.Proposal, action string, extra map[string]interface{}) {
		t.Helper()
		body := map[string]interface{}{"version": p.Version, "payload_hash": p.PayloadHash}
		for k, v := range extra {
			body[k] = v
		}
		if w := a.request("POST", "/proposals/"+p.ID.String()+"/"+action, body, true); w.Code != 200 {
			t.Fatal(w.Code, w.Body)
		}
	}
	t.Run("rejected proposal", func(t *testing.T) {
		p := f.propose(t, f.objects[0].Task)
		decide(p, "reject", map[string]interface{}{"reason": "Too late"})
		sameRows(t, f.auditRows(t, workspace, p.ID), "proposal.created by agent: - > pending", "proposal.rejected by human A: pending > rejected")
	})
	t.Run("expired proposal", func(t *testing.T) {
		p := f.propose(t, f.objects[0].Task)
		if _, e := f.db.Admin.Exec(ctx, `UPDATE app.proposals SET expires_at=now() WHERE id=$1`, p.ID); e != nil {
			t.Fatal(e)
		}
		runner := proposals.Runner{Store: f.ps, Limits: f.limits(), Logger: f.logger}
		if e := runner.Tick(ctx); e != nil {
			t.Fatal(e)
		}
		sameRows(t, f.auditRows(t, workspace, p.ID), "proposal.created by agent: - > pending", "proposal.expired by service: pending > expired")
	})
	t.Run("approved proposal and its task", func(t *testing.T) {
		p := f.objects[0].Proposal
		decide(p, "approve", nil)
		sameRows(t, f.auditRows(t, workspace, p.ID), "proposal.created by agent: - > pending", "proposal.approved by human A: pending > approved", "proposal.executed by human A: approved > executed")
	})
	t.Run("role change", func(t *testing.T) {
		b, s := f.signup(t)
		token := decode[map[string]string](t, a.request("POST", "/invites", map[string]string{"email": s.User.Email, "role": "member"}, true), 200)["token"]
		decode[auth.Session](t, b.request("POST", "/invites/accept", map[string]string{"token": token}, true), 200)
		member := uuid.MustParse(f.memberID(t, s.User.ID))
		if w := a.request("PUT", "/members/"+member.String()+"/role", map[string]interface{}{"role": "viewer", "version": 1}, true); w.Code != 204 {
			t.Fatal(w.Code, w.Body)
		}
		sameRows(t, f.auditRows(t, workspace, member), "member.joined by human: - > member", "member.role_changed by human A: member > viewer")
	})
	t.Run("sign-ins, wrong passwords and lockout", func(t *testing.T) {
		_, s := f.signup(t)
		b := f.anonymous(t)
		try := func(password string, want int) {
			t.Helper()
			f.clearRates(t)
			if w := b.request("POST", "/auth/login", map[string]string{"email": s.User.Email, "password": password}, true); w.Code != want {
				t.Fatalf("status %d, want %d", w.Code, want)
			}
			b.token()
		}
		try(securityPassword, 200)
		try("wrong password 1", 401)
		try("wrong password 2", 401)
		try("wrong password 3", 401)
		try("wrong password 4", 401)
		try("wrong password 5", 401)
		// Attempts against a locked account add nothing, so the log cannot be flooded.
		try("wrong password 6", 401)
		try(securityPassword, 401)
		if e := f.dispatcher(f.broker).Dispatch(ctx); e != nil {
			t.Fatal(e)
		}
		var got string
		if e := f.db.Admin.QueryRow(ctx, `SELECT string_agg(event_type||coalesce(' locked='||(payload->'after'->>'locked'),''),', ' ORDER BY sequence) FROM app.audit_log WHERE workspace_id=$1 AND actor_id=$2 AND event_type LIKE 'auth.login%'`, s.WorkspaceID, s.User.ID).Scan(&got); e != nil {
			t.Fatal(e)
		}
		if got != "auth.login, auth.login_failed locked=false, auth.login_failed locked=false, auth.login_failed locked=false, auth.login_failed locked=false, auth.login_failed locked=true" {
			t.Errorf("sign-in history: %s", got)
		}
	})
	f.auditIsValid(t)
}

// The application cannot rewrite history, and someone with full control of the
// database cannot do it unnoticed.
func TestAuditTamperingIsDetected(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	workspace := f.sessions[0].WorkspaceID
	if _, e := f.db.Admin.Exec(ctx, `UPDATE app.events SET published_at=NULL`); e != nil {
		t.Fatal(e)
	}
	if e := f.dispatcher(f.broker).Dispatch(ctx); e != nil {
		t.Fatal(e)
	}
	for _, query := range []string{`UPDATE app.audit_log SET event_type='x'`, `DELETE FROM app.audit_log`, `TRUNCATE app.audit_log`, `ALTER TABLE app.audit_log DISABLE TRIGGER ALL`} {
		if _, e := f.db.Pool.Exec(ctx, query); e == nil {
			t.Errorf("the application role ran %q", query)
		}
	}
	name := "slipgraph.exe"
	cli := filepath.Join(t.TempDir(), name)
	if out, e := exec.Command("go", "build", "-o", cli, "../../cmd/slipgraph").CombinedOutput(); e != nil {
		t.Fatalf("%v %s", e, out)
	}
	verify := func() (string, bool) {
		t.Helper()
		command := exec.Command(cli, "audit", "verify")
		command.Env = append(os.Environ(), "APP_ENV=test", "DATABASE_URL="+f.db.DSN, "REDIS_URL=redis://localhost:6379/0", "AUTH_KEY="+strings.Repeat("11", 32), "SLIPGRAPH_SESSION="+f.users[0].cookies[auth.AccessCookie].Value)
		var stdout, stderr bytes.Buffer
		command.Stdout, command.Stderr = &stdout, &stderr
		e := command.Run()
		var result struct{ Valid bool }
		if json.Unmarshal(stdout.Bytes(), &result) != nil || result.Valid != (e == nil) {
			t.Fatalf("verify: %v %s %s", e, stdout.String(), stderr.String())
		}
		return stdout.String(), result.Valid
	}
	if out, valid := verify(); !valid {
		t.Fatalf("untouched log reported as invalid: %s", out)
	}
	for _, c := range []struct{ name, query string }{
		{"changed event", `UPDATE app.audit_log SET event_type='nothing.happened' WHERE workspace_id=$1 AND sequence=2`},
		{"changed actor", `UPDATE app.audit_log SET actor_id=gen_random_uuid() WHERE workspace_id=$1 AND sequence=2`},
		{"changed details", `UPDATE app.audit_log SET payload='{"after":{}}' WHERE workspace_id=$1 AND sequence=2`},
		{"changed time", `UPDATE app.audit_log SET created_at=created_at-interval '1 day' WHERE workspace_id=$1 AND sequence=2`},
		{"removed row", `DELETE FROM app.audit_log WHERE workspace_id=$1 AND sequence=2`},
	} {
		t.Run(c.name, func(t *testing.T) {
			tx, e := f.db.Admin.Begin(ctx)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = tx.Exec(ctx, `CREATE TEMP TABLE kept ON COMMIT PRESERVE ROWS AS SELECT * FROM app.audit_log WHERE workspace_id=$1 AND sequence=2`, workspace); e != nil {
				t.Fatal(e)
			}
			if _, e = tx.Exec(ctx, `ALTER TABLE app.audit_log DISABLE TRIGGER ALL`); e != nil {
				t.Fatal(e)
			}
			if _, e = tx.Exec(ctx, c.query, workspace); e != nil {
				t.Fatal(e)
			}
			if e = tx.Commit(ctx); e != nil {
				t.Fatal(e)
			}
			if out, valid := verify(); valid {
				t.Errorf("tampering not detected: %s", out)
			}
			for _, restore := range []string{`DELETE FROM app.audit_log a USING kept k WHERE a.workspace_id=k.workspace_id AND a.sequence=k.sequence`, `INSERT INTO app.audit_log SELECT * FROM kept`, `DROP TABLE kept`, `ALTER TABLE app.audit_log ENABLE TRIGGER ALL`} {
				if _, e = f.db.Admin.Exec(ctx, restore); e != nil {
					t.Fatal(e)
				}
			}
			if out, valid := verify(); !valid {
				t.Fatalf("restored log is invalid: %s", out)
			}
		})
	}
}

// Passwords, sessions, invitations and integration credentials must not reach the
// log, the outbox or the audit table, whether requests succeed or fail.
func TestSecretsStayOutOfLogsAndAudit(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()
	httpAuth, e := auth.NewHTTP(f.identity, "http://localhost:5173", false)
	if e != nil {
		t.Fatal(e)
	}
	var log bytes.Buffer
	handler := httpserver.NewAPI(logging.New(&log, "debug"), httpAuth)
	f.clearRates(t)
	b := &browser{handler: handler, cookies: map[string]*http.Cookie{}, t: t}
	b.token()
	secrets := []string{securityPassword, "wrong password CANARY"}
	remember := func() {
		for _, c := range b.cookies {
			secrets = append(secrets, c.Value)
		}
		secrets = append(secrets, b.csrf)
	}
	email := uuid.NewString() + "@example.com"
	decode[auth.Session](t, b.request("POST", "/auth/signup", map[string]string{"email": email, "password": securityPassword, "display_name": "Person", "workspace_name": "Own"}, true), 200)
	b.token()
	remember()
	secrets = append(secrets, decode[map[string]string](t, b.request("POST", "/invites", map[string]string{"email": "guest@example.com", "role": "member"}, true), 200)["token"])
	decode[map[string]string](t, b.request("POST", "/invites/accept", map[string]string{"token": strings.Repeat("CANARY-", 6) + "x"}, true), 404)
	decode[[]interface{}](t, b.request("GET", "/projects?token=CANARY-QUERY", nil, false), 200)
	decode[auth.Session](t, b.request("POST", "/auth/refresh", nil, true), 200)
	b.token()
	remember()
	decode[map[string]string](t, b.request("POST", "/auth/login", map[string]string{"email": email, "password": "wrong password CANARY"}, true), 401)
	secrets = append(secrets, "CANARY", email)
	if e = f.dispatcher(f.broker).Dispatch(ctx); e != nil {
		t.Fatal(e)
	}
	var stored string
	if e = f.db.Admin.QueryRow(ctx, `SELECT coalesce(string_agg(payload::text,' '),'') FROM (SELECT payload FROM app.events UNION ALL SELECT payload FROM app.audit_log) p`).Scan(&stored); e != nil {
		t.Fatal(e)
	}
	if log.Len() == 0 || stored == "" {
		t.Fatal("nothing was recorded")
	}
	for i, secret := range secrets {
		if secret == "" {
			t.Fatalf("secret %d is empty", i)
		}
		if strings.Contains(log.String(), secret) {
			t.Errorf("secret %d is in the log", i)
		}
		if strings.Contains(stored, secret) {
			t.Errorf("secret %d is in the events or audit log", i)
		}
	}
}
