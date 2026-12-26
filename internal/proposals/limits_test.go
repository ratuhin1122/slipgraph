package proposals_test

import (
	"regexp"
	"strings"
	"testing"

	"github.com/slipgraph/slipgraph/internal/proposals"
)

const (
	noID       = "00000000-0000-0000-0000-000000000000"
	reschedule = `{"task_id":"018f0000-0000-7000-8000-000000000001","version":1,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z"}`
	dependency = `{"task_id":"018f0000-0000-7000-8000-000000000001","version":1,"blocker_id":"018f0000-0000-7000-8000-000000000002"}`
	assignee   = `{"task_id":"018f0000-0000-7000-8000-000000000001","version":1,"owner_id":"018f0000-0000-7000-8000-000000000003"}`
	createTask = `{"project_id":"018f0000-0000-7000-8000-000000000001","title":"Title","description":"","owner_id":"018f0000-0000-7000-8000-000000000003","start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`
	decision   = `{"title":"Title","details":"Details","evidence":{"segment_id":"018f0000-0000-7000-8000-000000000001","start_ms":0,"end_ms":1000,"quote":"Quote"}}`
	meeting    = `{"task":` + createTask + `,"evidence":{"segment_id":"018f0000-0000-7000-8000-000000000001","start_ms":0,"end_ms":1000,"quote":"Quote"}}`
	plan       = `{"name":"Name","description":"About","start":"2030-01-01T00:00:00Z","launch_due":"2030-02-01T00:00:00Z","tasks":[{"key":"a","title":"First","description":"","start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false},{"key":"b","title":"Second","description":"","start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}],"dependencies":[{"task_key":"b","blocker_key":"a"}]}`
	planTask   = `,{"key":"KEY","title":"More","description":"","start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`
	// Task then blocker, for twelve tasks a to l.
	sixty    = `ba ca cb da db dc ea eb ec ed fa fb fc fd fe ga gb gc gd ge gf ha hb hc hd he hf hg ia ib ic id ie if ig ih ja jb jc jd je jf jg jh ji ka kb kc kd ke kf kg kh ki kj la lb lc ld le`
	eighteen = `c,d,e,f,g,h,i,j,k,l,m,n,o,p,q,r,s,t`
)

func dependencies(pairs string) string {
	return `"dependencies":[` + strings.TrimSuffix(regexp.MustCompile(`(\w)(\w) ?`).ReplaceAllString(pairs, `{"task_key":"$1","blocker_key":"$2"},`), ",") + "]"
}

func moreTasks(keys string) string {
	list := strings.ReplaceAll(planTask, "KEY", strings.ReplaceAll(keys, ",", strings.Replace(planTask, `,{"key":"KEY`, "", 1)+`,{"key":"`))
	return `"milestone":false}` + list + `],"dependencies"`
}

// Each case changes one thing in a payload that is accepted as it stands.
func TestPayloadLimits(t *testing.T) {
	for _, c := range []struct {
		name, kind, payload, old, new string
		ok                            bool
	}{
		{"reschedule", "reschedule_task", reschedule, "", "", true},
		{"reschedule no task", "reschedule_task", reschedule, "018f0000-0000-7000-8000-000000000001", noID, false},
		{"reschedule version 0", "reschedule_task", reschedule, `"version":1`, `"version":0`, false},
		{"reschedule same day", "reschedule_task", reschedule, "2030-01-02", "2030-01-01", true},
		{"reschedule due first", "reschedule_task", reschedule, "2030-01-02", "2029-12-31", false},
		{"reschedule start 1970", "reschedule_task", reschedule, `"start":"2030`, `"start":"1970`, true},
		{"reschedule start 1969", "reschedule_task", reschedule, `"start":"2030`, `"start":"1969`, false},
		{"reschedule due 9999", "reschedule_task", reschedule, `"due":"2030`, `"due":"9999`, true},
		{"reschedule start seconds", "reschedule_task", reschedule, "2030-01-01T00:00:00Z", "2030-01-01T00:00:30Z", false},
		{"reschedule due seconds", "reschedule_task", reschedule, "2030-01-02T00:00:00Z", "2030-01-02T00:00:30Z", false},

		{"dependency", "add_dependency", dependency, "", "", true},
		{"dependency no task", "add_dependency", dependency, "018f0000-0000-7000-8000-000000000001", noID, false},
		{"dependency no blocker", "add_dependency", dependency, "018f0000-0000-7000-8000-000000000002", noID, false},
		{"dependency on itself", "add_dependency", dependency, "018f0000-0000-7000-8000-000000000002", "018f0000-0000-7000-8000-000000000001", false},
		{"dependency version 0", "add_dependency", dependency, `"version":1`, `"version":0`, false},

		{"assignee", "change_assignee", assignee, "", "", true},
		{"assignee nobody", "change_assignee", assignee, `"018f0000-0000-7000-8000-000000000003"`, "null", true},
		{"assignee empty owner", "change_assignee", assignee, "018f0000-0000-7000-8000-000000000003", noID, false},
		{"assignee no task", "change_assignee", assignee, "018f0000-0000-7000-8000-000000000001", noID, false},
		{"assignee version 0", "change_assignee", assignee, `"version":1`, `"version":0`, false},

		{"task", "create_task", createTask, "", "", true},
		{"task no owner", "create_task", createTask, `"018f0000-0000-7000-8000-000000000003"`, "null", true},
		{"task empty owner", "create_task", createTask, "018f0000-0000-7000-8000-000000000003", noID, false},
		{"task no project", "create_task", createTask, "018f0000-0000-7000-8000-000000000001", noID, false},
		{"task blank title", "create_task", createTask, `"Title"`, `"  "`, false},
		{"task start seconds", "create_task", createTask, "2030-01-01T00:00:00Z", "2030-01-01T00:00:30Z", false},
		{"task no estimate", "create_task", createTask, `"estimate_minutes":60`, `"estimate_minutes":0`, false},

		{"decision", "record_decision", decision, "", "", true},
		{"decision blank title", "record_decision", decision, `"Title"`, `"  "`, false},
		{"decision title 200", "record_decision", decision, "Title", strings.Repeat("a", 200), true},
		{"decision title 201", "record_decision", decision, "Title", strings.Repeat("a", 201), false},
		{"decision details 4000", "record_decision", decision, "Details", strings.Repeat("a", 4000), true},
		{"decision details 4001", "record_decision", decision, "Details", strings.Repeat("a", 4001), false},
		{"decision NUL", "record_decision", decision, "Details", `a\u0000`, false},
		{"evidence no segment", "record_decision", decision, "018f0000-0000-7000-8000-000000000001", noID, false},
		{"evidence before the start", "record_decision", decision, `"start_ms":0`, `"start_ms":-1`, false},
		{"evidence without length", "record_decision", decision, `"end_ms":1000`, `"end_ms":0`, false},
		{"evidence blank quote", "record_decision", decision, `"Quote"`, `"  "`, false},
		{"evidence quote 1000", "record_decision", decision, "Quote", strings.Repeat("a", 1000), true},
		{"evidence quote 1001", "record_decision", decision, "Quote", strings.Repeat("a", 1001), false},
		{"evidence NUL", "record_decision", decision, "Quote", `a\u0000`, false},

		{"meeting task", "meeting_task", meeting, "", "", true},
		{"meeting task blank title", "meeting_task", meeting, `"Title"`, `"  "`, false},
		{"meeting task blank quote", "meeting_task", meeting, `"Quote"`, `"  "`, false},

		{"plan", "create_plan", plan, "", "", true},
		{"plan blank name", "create_plan", plan, `"Name"`, `"  "`, false},
		{"plan name 200", "create_plan", plan, "Name", strings.Repeat("a", 200), true},
		{"plan name 201", "create_plan", plan, "Name", strings.Repeat("a", 201), false},
		{"plan description 4001", "create_plan", plan, "About", strings.Repeat("a", 4001), false},
		{"plan start seconds", "create_plan", plan, `"start":"2030-01-01T00:00:00Z","launch`, `"start":"2030-01-01T00:00:30Z","launch`, false},
		{"plan launch before start", "create_plan", plan, "2030-02-01", "2029-12-31", false},
		{"plan no launch", "create_plan", plan, `"2030-02-01T00:00:00Z"`, "null", true},
		{"plan empty key", "create_plan", plan, `"key":"b"`, `"key":""`, false},
		{"plan repeated key", "create_plan", plan, `"key":"b"`, `"key":"a"`, false},
		{"plan blank task title", "create_plan", plan, `"Second"`, `"  "`, false},
		{"plan task before the plan", "create_plan", plan, `"First","description":"","start":"2030-01-01`, `"First","description":"","start":"2029-12-31`, false},
		{"plan task due seconds", "create_plan", plan, `"First","description":"","start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z"`, `"First","description":"","start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:30Z"`, false},
		{"plan task no estimate", "create_plan", plan, `"estimate_minutes":60,"milestone":false},`, `"estimate_minutes":0,"milestone":false},`, false},
		{"plan repeated dependency", "create_plan", plan, `{"task_key":"b","blocker_key":"a"}`, `{"task_key":"b","blocker_key":"a"},{"task_key":"b","blocker_key":"a"}`, false},
		{"plan loop", "create_plan", plan, `{"task_key":"b","blocker_key":"a"}`, `{"task_key":"b","blocker_key":"a"},{"task_key":"a","blocker_key":"b"}`, false},
		{"plan unknown blocker", "create_plan", plan, `"blocker_key":"a"`, `"blocker_key":"z"`, false},
		{"plan 20 tasks", "create_plan", plan, `"milestone":false}],"dependencies"`, moreTasks(eighteen), true},
		{"plan 21 tasks", "create_plan", plan, `"milestone":false}],"dependencies"`, moreTasks(eighteen + ",u"), false},
	} {
		t.Run(c.name, func(t *testing.T) {
			payload := strings.Replace(c.payload, c.old, c.new, 1)
			if c.old != "" && payload == c.payload {
				t.Fatal("the case changes nothing")
			}
			if _, _, e := proposals.Decode(c.kind, []byte(payload)); (e == nil) != c.ok {
				t.Fatalf("accepted=%v (%v), want %v\n%s", e == nil, e, c.ok, payload)
			}
		})
	}
}

func TestPlanDependencyLimit(t *testing.T) {
	twelve := strings.Replace(plan, `"milestone":false}],"dependencies"`, moreTasks("c,d,e,f,g,h,i,j,k,l"), 1)
	for _, c := range []struct {
		name, pairs string
		ok          bool
	}{{"60", sixty, true}, {"61", sixty + " lf", false}} {
		t.Run(c.name, func(t *testing.T) {
			payload := strings.Replace(twelve, `"dependencies":[{"task_key":"b","blocker_key":"a"}]`, dependencies(c.pairs), 1)
			if _, _, e := proposals.Decode("create_plan", []byte(payload)); (e == nil) != c.ok {
				t.Fatalf("accepted=%v, want %v\n%s", e == nil, c.ok, payload)
			}
		})
	}
}

func TestAPlanNeedsATask(t *testing.T) {
	if _, _, e := proposals.Decode("create_plan", []byte(`{"name":"Name","description":"","start":"2030-01-01T00:00:00Z","launch_due":null,"tasks":[],"dependencies":[]}`)); e == nil {
		t.Fatal("empty plan accepted")
	}
}
