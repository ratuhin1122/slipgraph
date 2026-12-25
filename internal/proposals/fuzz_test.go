package proposals_test

import (
	"bytes"
	"strings"
	"testing"

	"github.com/slipgraph/slipgraph/internal/proposals"
)

// Model output is untrusted. Whatever arrives, Decode either refuses it or returns
// a payload that Postgres can store and that decodes to itself, because the approval
// hash covers exactly those bytes.
func FuzzDecodeAgentOutput(f *testing.F) {
	id, other := "018f0000-0000-7000-8000-000000000001", "018f0000-0000-7000-8000-000000000002"
	task := `{"project_id":"` + id + `","title":"T","description":"","owner_id":null,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}`
	evidence := `{"segment_id":"` + id + `","start_ms":0,"end_ms":1000,"quote":"we agreed"}`
	f.Add("reschedule_task", []byte(`{"task_id":"`+id+`","version":1,"start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z"}`))
	f.Add("add_dependency", []byte(`{"task_id":"`+id+`","version":1,"blocker_id":"`+other+`"}`))
	f.Add("change_assignee", []byte(`{"task_id":"`+id+`","version":1,"owner_id":null}`))
	f.Add("create_task", []byte(task))
	f.Add("create_task", []byte(strings.Replace(task, `"T"`, `"a\u0000b"`, 1)))
	f.Add("meeting_task", []byte(`{"task":`+task+`,"evidence":`+evidence+`}`))
	f.Add("record_decision", []byte(`{"title":"D","details":"","evidence":`+evidence+`}`))
	f.Add("record_decision", []byte(`{"title":"a\u0000b","details":"c\u0000d","evidence":`+evidence+`}`))
	f.Add("create_plan", []byte(`{"name":"P","description":"","start":"2030-01-01T00:00:00Z","launch_due":null,"tasks":[{"key":"a","title":"A","description":"","start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}],"dependencies":[]}`))
	f.Add("delay_detection", []byte(`{}`))
	f.Add("unknown", []byte(`{}`))
	f.Fuzz(func(t *testing.T, kind string, data []byte) {
		_, canonical, e := proposals.Decode(kind, data)
		if e != nil {
			return
		}
		if strings.Contains(strings.ReplaceAll(string(canonical), `\\`, ""), `\u0000`) {
			t.Fatalf("accepted text that cannot be stored: %s", canonical)
		}
		_, again, e := proposals.Decode(kind, canonical)
		if e != nil || !bytes.Equal(again, canonical) {
			t.Fatalf("payload is not stable: %v\n%s\n%s", e, canonical, again)
		}
	})
}

func TestSeedPayloadsAreAccepted(t *testing.T) {
	for _, c := range []struct{ kind, data string }{
		{"record_decision", `{"title":"D","details":"","evidence":{"segment_id":"018f0000-0000-7000-8000-000000000001","start_ms":0,"end_ms":1000,"quote":"we agreed"}}`},
		{"create_plan", `{"name":"P","description":"","start":"2030-01-01T00:00:00Z","launch_due":null,"tasks":[{"key":"a","title":"A","description":"","start":"2030-01-01T00:00:00Z","due":"2030-01-02T00:00:00Z","estimate_minutes":60,"milestone":false}],"dependencies":[]}`},
	} {
		if _, _, e := proposals.Decode(c.kind, []byte(c.data)); e != nil {
			t.Errorf("%s: %v", c.kind, e)
		}
	}
}
