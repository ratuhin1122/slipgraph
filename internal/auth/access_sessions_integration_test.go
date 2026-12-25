//go:build integration

package auth_test

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"
	"github.com/slipgraph/slipgraph/internal/auth"
)

func TestSessionsThatMustNotAuthenticate(t *testing.T) {
	f := newAccessFixture(t)
	ctx := context.Background()

	t.Run("expired access session", func(t *testing.T) {
		b, s := f.signup(t)
		if _, e := f.db.Admin.Exec(ctx, `UPDATE identity.sessions SET expires_at=now()-interval '1 second' WHERE id=$1`, s.ID); e != nil {
			t.Fatal(e)
		}
		decode[map[string]string](t, b.request("GET", "/auth/session", nil, false), 401)
		decode[map[string]string](t, b.request("GET", "/projects", nil, false), 401)
	})
	t.Run("expired refresh credential", func(t *testing.T) {
		b, s := f.signup(t)
		if _, e := f.db.Admin.Exec(ctx, `UPDATE identity.sessions SET refresh_expires_at=now()-interval '1 second' WHERE id=$1`, s.ID); e != nil {
			t.Fatal(e)
		}
		decode[map[string]string](t, b.request("POST", "/auth/refresh", nil, true), 401)
	})
	t.Run("session used after logout", func(t *testing.T) {
		b, _ := f.signup(t)
		stolen := *b.cookies[auth.AccessCookie]
		decode[interface{}](t, b.request("POST", "/auth/logout", nil, true), 204)
		b.cookies[auth.AccessCookie] = &stolen
		decode[map[string]string](t, b.request("GET", "/auth/session", nil, false), 401)
	})
	t.Run("tampered access cookie", func(t *testing.T) {
		b, _ := f.signup(t)
		value := []byte(b.cookies[auth.AccessCookie].Value)
		value[0] ^= 1
		b.cookies[auth.AccessCookie].Value = string(value)
		decode[map[string]string](t, b.request("GET", "/auth/session", nil, false), 401)
	})
	t.Run("oversized access cookie", func(t *testing.T) {
		b, _ := f.signup(t)
		b.cookies[auth.AccessCookie].Value += "AAAA"
		decode[map[string]string](t, b.request("GET", "/auth/session", nil, false), 401)
	})
	t.Run("refresh credential presented as an access session", func(t *testing.T) {
		b, _ := f.signup(t)
		b.cookies[auth.AccessCookie].Value = b.cookies[auth.RefreshCookie].Value
		decode[map[string]string](t, b.request("GET", "/auth/session", nil, false), 401)
	})
}

func TestCSRFTokenIsBoundToTheSession(t *testing.T) {
	f := newAccessFixture(t)
	first, _ := f.signup(t)
	second, _ := f.signup(t)
	project := map[string]interface{}{"name": "Forged", "description": "", "start": "2030-01-01T00:00:00Z", "launch_due": nil}

	decode[map[string]string](t, first.request("POST", "/projects", project, false), 403)
	own := first.csrf
	first.csrf = "not-a-token"
	decode[map[string]string](t, first.request("POST", "/projects", project, true), 403)
	first.csrf = second.csrf
	decode[map[string]string](t, first.request("POST", "/projects", project, true), 403)
	if got := decode[[]interface{}](t, first.request("GET", "/projects", nil, false), 200); len(got) != 0 {
		t.Fatalf("a rejected request created a project: %v", got)
	}
	first.csrf = own
	decode[map[string]interface{}](t, first.request("POST", "/projects", project, true), 200)
}

func TestLoginLockoutThroughHTTP(t *testing.T) {
	f := newAccessFixture(t)
	_, victim := f.signup(t)
	_, bystander := f.signup(t)
	b := f.anonymous(t)
	wrong := map[string]string{"email": victim.User.Email, "password": "not the right password"}
	right := map[string]string{"email": victim.User.Email, "password": securityPassword}

	unknown := b.request("POST", "/auth/login", map[string]string{"email": "nobody@example.com", "password": "not the right password"}, true)
	first := b.request("POST", "/auth/login", wrong, true)
	if unknown.Code != 401 || first.Code != 401 || unknown.Body.String() != first.Body.String() {
		t.Fatalf("login reveals whether an account exists: %d %s / %d %s", unknown.Code, unknown.Body, first.Code, first.Body)
	}
	decode[map[string]string](t, b.request("POST", "/auth/login", wrong, true), 401)
	decode[map[string]string](t, b.request("POST", "/auth/login", wrong, true), 401)
	decode[map[string]string](t, b.request("POST", "/auth/login", wrong, true), 401)
	decode[map[string]string](t, b.request("POST", "/auth/login", wrong, true), 401)
	decode[map[string]string](t, b.request("POST", "/auth/login", right, true), 401)

	other := f.anonymous(t)
	decode[auth.Session](t, other.request("POST", "/auth/login", map[string]string{"email": bystander.User.Email, "password": securityPassword}, true), 200)

	if _, e := f.db.Admin.Exec(context.Background(), `UPDATE identity.credentials SET locked_until=now()-interval '1 second' WHERE user_id=$1`, victim.User.ID); e != nil {
		t.Fatal(e)
	}
	decode[auth.Session](t, b.request("POST", "/auth/login", right, true), 200)
}

func TestSignupRateLimitTellsTheClientWhenToRetry(t *testing.T) {
	f := newAccessFixture(t)
	f.clearRates(t)
	b := f.anonymous(t)
	invalid := map[string]string{"email": "not-an-address", "password": securityPassword, "display_name": "A", "workspace_name": "A"}
	decode[map[string]string](t, b.request("POST", "/auth/signup", invalid, true), 400)
	decode[map[string]string](t, b.request("POST", "/auth/signup", invalid, true), 400)
	decode[map[string]string](t, b.request("POST", "/auth/signup", invalid, true), 400)
	decode[map[string]string](t, b.request("POST", "/auth/signup", invalid, true), 400)
	decode[map[string]string](t, b.request("POST", "/auth/signup", invalid, true), 400)
	limited := b.request("POST", "/auth/signup", invalid, true)
	if limited.Code != 429 || limited.Header().Get("Retry-After") != "60" {
		t.Fatalf("sixth signup: %d, Retry-After %q", limited.Code, limited.Header().Get("Retry-After"))
	}
}

func TestInvitationsAreSingleUseAndPersonal(t *testing.T) {
	f := newAccessFixture(t)
	admin := f.users[0]
	invited, s := f.signup(t)
	stranger, _ := f.signup(t)
	token := decode[map[string]string](t, admin.request("POST", "/invites", map[string]string{"email": s.User.Email, "role": "viewer"}, true), 200)["token"]

	decode[map[string]string](t, stranger.request("POST", "/invites/accept", map[string]string{"token": token}, true), 404)
	decode[map[string]string](t, invited.request("POST", "/invites/accept", map[string]string{"token": "short"}, true), 400)
	decode[map[string]string](t, invited.request("POST", "/invites/accept", map[string]string{"token": "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"}, true), 404)

	joined := decode[auth.Session](t, invited.request("POST", "/invites/accept", map[string]string{"token": token}, true), 200)
	if joined.WorkspaceID != f.sessions[0].WorkspaceID || joined.Role != "viewer" {
		t.Fatalf("joined %s as %s", joined.WorkspaceID, joined.Role)
	}
	invited.token()
	decode[map[string]string](t, invited.request("POST", "/invites/accept", map[string]string{"token": token}, true), 404)

	late, l := f.signup(t)
	expired := decode[map[string]string](t, admin.request("POST", "/invites", map[string]string{"email": l.User.Email, "role": "member"}, true), 200)["token"]
	if _, e := f.db.Admin.Exec(context.Background(), `UPDATE identity.invites SET expires_at=now()-interval '1 second' WHERE email=$1`, l.User.Email); e != nil {
		t.Fatal(e)
	}
	decode[map[string]string](t, late.request("POST", "/invites/accept", map[string]string{"token": expired}, true), 404)

	decode[map[string]string](t, admin.request("POST", "/invites", map[string]string{"email": "boss@example.com", "role": "admin"}, true), 400)
}

func TestRoleEscalationIsRefused(t *testing.T) {
	f := newAccessFixture(t)
	admin := f.users[0]
	member, memberSession := f.join(t, "member")
	viewer, viewerSession := f.join(t, "viewer")
	memberPath := "/members/" + f.memberID(t, memberSession.User.ID) + "/role"
	viewerPath := "/members/" + f.memberID(t, viewerSession.User.ID) + "/role"
	adminPath := "/members/" + f.memberID(t, f.sessions[0].User.ID) + "/role"
	foreign := f.sessions[1].WorkspaceID.String()

	decode[map[string]string](t, member.request("PUT", memberPath, map[string]interface{}{"role": "admin", "version": 1}, true), 403)
	decode[map[string]string](t, viewer.request("PUT", viewerPath, map[string]interface{}{"role": "admin", "version": 1}, true), 403)
	decode[map[string]string](t, member.request("PUT", viewerPath, map[string]interface{}{"role": "admin", "version": 1}, true), 403)
	decode[map[string]string](t, admin.request("PUT", adminPath, map[string]interface{}{"role": "viewer", "version": 1}, true), 403)
	decode[map[string]string](t, admin.request("PUT", memberPath, map[string]interface{}{"role": "owner", "version": 1}, true), 400)
	decode[map[string]string](t, admin.request("PUT", memberPath, map[string]interface{}{"role": "admin", "version": 1, "workspace_id": foreign}, true), 400)
	decode[map[string]string](t, viewer.request("GET", "/projects?workspace_id="+foreign, nil, false), 400)

	if s := decode[auth.Session](t, member.request("GET", "/auth/session", nil, false), 200); s.Role != "member" {
		t.Fatalf("member became %s", s.Role)
	}
	if s := decode[auth.Session](t, viewer.request("GET", "/auth/session", nil, false), 200); s.Role != "viewer" {
		t.Fatalf("viewer became %s", s.Role)
	}

	// Demotion applies to a session that is already open.
	project := map[string]interface{}{"name": "Plan", "description": "", "start": time.Date(2030, 1, 1, 0, 0, 0, 0, time.UTC), "launch_due": nil}
	decode[map[string]interface{}](t, member.request("POST", "/projects", project, true), 200)
	decode[interface{}](t, admin.request("PUT", memberPath, map[string]interface{}{"role": "viewer", "version": 1}, true), 204)
	decode[map[string]string](t, member.request("POST", "/projects", project, true), 403)
	decode[map[string]string](t, admin.request("PUT", "/members/"+uuid.NewString()+"/role", map[string]interface{}{"role": "viewer", "version": 1}, true), 404)
}

func TestPasswordResetTokensAreSingleUseExpiringAndPersonal(t *testing.T) {
	// There is no HTTP endpoint for reset, so the service entry point is the boundary.
	f := newAccessFixture(t)
	ctx := context.Background()
	b, s := f.signup(t)
	_, stranger := f.signup(t)
	token, e := f.identity.IssueReset(ctx, s.User)
	if e != nil {
		t.Fatal(e)
	}
	if e = f.identity.ResetPassword(ctx, stranger, token, "a stolen long password"); e != auth.ErrNotFound {
		t.Fatalf("another person's token: %v", e)
	}
	if e = f.identity.ResetPassword(ctx, s, "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA", "a guessed long password"); e != auth.ErrNotFound {
		t.Fatalf("wrong token: %v", e)
	}
	if e = f.identity.ResetPassword(ctx, s, token, "a different long password"); e != nil {
		t.Fatal(e)
	}
	decode[map[string]string](t, b.request("GET", "/auth/session", nil, false), 401)
	if e = f.identity.ResetPassword(ctx, s, token, "yet another long password"); e == nil {
		t.Fatal("reset token used twice")
	}
	fresh := f.anonymous(t)
	decode[map[string]string](t, fresh.request("POST", "/auth/login", map[string]string{"email": s.User.Email, "password": securityPassword}, true), 401)
	decode[auth.Session](t, fresh.request("POST", "/auth/login", map[string]string{"email": s.User.Email, "password": "a different long password"}, true), 200)
}
