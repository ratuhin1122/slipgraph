package policy_test

import (
	"context"
	"testing"

	"github.com/slipgraph/slipgraph/internal/policy"
	"pgregory.net/rapid"
)

var actions = []policy.Action{policy.IntegrationRead, policy.IntegrationManage, policy.IntegrationReceive, policy.SearchRead, policy.SearchAsk, policy.SearchIndex, policy.MeetingRead, policy.MeetingWrite, policy.MeetingTranscribe, policy.DecisionWrite, policy.ProposalRead, policy.ProposalDecide, policy.ProposalExecute, policy.AgentRequest, policy.AgentRun, policy.ChannelRead, policy.ChannelCreate, policy.MessagePost, policy.MessageEdit, policy.MessageDelete, policy.RealtimeConnect, policy.RealtimeSubscribe, policy.PresenceRead, policy.TypingWrite, policy.ChatFanout, policy.HealthRead, policy.AuthPublic, policy.SessionRead, policy.SessionWrite, policy.WorkspaceCreate, policy.WorkspaceRead, policy.MemberRead, policy.MemberInvite, policy.MemberRoleChange, policy.ProjectRead, policy.ProjectWrite, policy.TaskRead, policy.TaskWrite, policy.RiskRead, policy.RiskCompute, policy.AuditAppend, policy.AuditVerify, policy.EventConsume}

func drawAction(t *rapid.T) policy.Action { return rapid.SampledFrom(actions).Draw(t, "action") }

func drawResource(t *rapid.T) policy.Resource {
	return policy.Resource{WorkspaceID: "home", OwnerID: rapid.SampledFrom([]string{"", "me", "someone"}).Draw(t, "owner")}
}

// Nobody, in any role, may do anything in a workspace that is not their own.
func TestNoRoleReachesAnotherWorkspace(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		role := rapid.SampledFrom([]policy.Role{policy.Admin, policy.Member, policy.Viewer, policy.Consumer}).Draw(t, "role")
		resource := drawResource(t)
		resource.WorkspaceID = rapid.StringMatching("[a-z]{0,8}").Filter(func(s string) bool { return s != "home" }).Draw(t, "workspace")
		if policy.Can(context.Background(), policy.Actor{ID: "me", WorkspaceID: "home", Role: role}, drawAction(t), resource) {
			t.Fatal("allowed")
		}
	})
}

// A weaker role never has a right that a stronger one lacks.
func TestRightsGrowWithTheRole(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		action, resource := drawAction(t), drawResource(t)
		can := func(role policy.Role) bool {
			return policy.Can(context.Background(), policy.Actor{ID: "me", WorkspaceID: "home", Role: role}, action, resource)
		}
		if can(policy.Viewer) && !can(policy.Member) || can(policy.Member) && !can(policy.Admin) {
			t.Fatal("weaker role allowed more")
		}
	})
}

// Unknown actions and roles, incomplete actors and cancelled requests get nothing.
func TestUnknownIsRefused(t *testing.T) {
	rapid.Check(t, func(t *rapid.T) {
		me := policy.Actor{ID: "me", WorkspaceID: "home", Role: policy.Admin}
		action, resource := drawAction(t), drawResource(t)
		unknown := policy.Action(rapid.StringMatching("[a-z]{1,10}:[a-z]{1,10}x").Draw(t, "unknown action"))
		if policy.Can(context.Background(), me, unknown, resource) {
			t.Fatal("unknown action allowed")
		}
		stranger := me
		stranger.Role = policy.Role(rapid.StringMatching("[a-z]{0,6}x").Draw(t, "unknown role"))
		if policy.Can(context.Background(), stranger, action, resource) {
			t.Fatal("unknown role allowed")
		}
		if policy.Can(context.Background(), policy.Actor{WorkspaceID: "home", Role: policy.Admin}, action, resource) {
			t.Fatal("actor without an identity allowed")
		}
		nowhere := policy.Resource{OwnerID: resource.OwnerID}
		if policy.Can(context.Background(), policy.Actor{ID: "me", Role: policy.Admin}, action, nowhere) {
			t.Fatal("actor without a workspace allowed")
		}
		ended, cancel := context.WithCancel(context.Background())
		cancel()
		if policy.Can(ended, me, action, resource) {
			t.Fatal("cancelled request allowed")
		}
	})
}

// Public actions are for callers without a session, outside any workspace.
func TestPublicActionsAreOnlyForAnonymousCallers(t *testing.T) {
	member := policy.Actor{ID: "me", WorkspaceID: "home", Role: policy.Member}
	for _, c := range []struct {
		name      string
		actor     policy.Actor
		workspace string
		want      bool
	}{
		{"anonymous", policy.Actor{}, "", true},
		{"anonymous naming a workspace", policy.Actor{}, "home", false},
		{"signed in", member, "home", false},
		{"signed in without a workspace", member, "", false},
	} {
		t.Run(c.name, func(t *testing.T) {
			if got := policy.MayAttempt(context.Background(), c.actor, policy.HealthRead, c.workspace); got != c.want {
				t.Fatalf("allowed=%v, want %v", got, c.want)
			}
		})
	}
}
