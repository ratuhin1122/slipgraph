package securityspec

import (
	"encoding/json"
	"os"
	"testing"
)

// TestEveryOpenAPIOperationHasExpectedAccessForEveryRole needs no Docker, so an
// endpoint added without an access decision fails the fastest CI job.
func TestEveryOpenAPIOperationHasExpectedAccessForEveryRole(t *testing.T) {
	operations, e := Load("../../..")
	if e != nil {
		t.Fatal(e)
	}
	data, e := os.ReadFile("../../../api/endpoint-access.json")
	if e != nil {
		t.Fatal(e)
	}
	var rows []map[string]interface{}
	if e = json.Unmarshal(data, &rows); e != nil {
		t.Fatal(e)
	}
	byID := map[string]map[string]interface{}{}
	for _, row := range rows {
		id, _ := row["operation_id"].(string)
		if byID[id] != nil {
			t.Errorf("duplicate access row: %s", id)
		}
		byID[id] = row
	}
	for _, op := range operations {
		for _, role := range []string{"admin", "member", "viewer", "anonymous", "other_workspace"} {
			if status, ok := byID[op.ID][role].(float64); !ok || status < 200 {
				t.Errorf("%s has no expected status for %s", op.ID, role)
			}
		}
		delete(byID, op.ID)
	}
	for id := range byID {
		t.Errorf("access row for an operation that no longer exists: %s", id)
	}
}
