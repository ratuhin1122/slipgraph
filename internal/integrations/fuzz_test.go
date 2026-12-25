package integrations_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/slipgraph/slipgraph/internal/integrations"
)

// A signature proves who sent a webhook, not that its content is sound.
func FuzzParseGitHubWebhook(f *testing.F) {
	now := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	repo := `"repository":{"id":123,"full_name":"octo/fixture"}`
	f.Add("ping", []byte(`{`+repo+`,"zen":"Z","hook":{"config":{"secret":"PRIVATE"}}}`))
	f.Add("pull_request", []byte(`{`+repo+`,"pull_request":{"number":1,"title":"T","state":"open","updated_at":"2030-01-01T00:00:00Z"}}`))
	f.Add("pull_request", []byte(`{`+repo+`,"pull_request":{"number":1,"title":"a\u0000b","state":"open","updated_at":"2030-01-01T00:00:00Z"}}`))
	f.Add("issues", []byte(`{`+repo+`,"issue":{"number":1,"title":"T","state":"closed","updated_at":"2030-01-01T00:00:00Z"}}`))
	f.Add("check_run", []byte(`{`+repo+`,"check_run":{"conclusion":"failure","completed_at":"2030-01-01T00:00:00Z","pull_requests":[{"number":1}]}}`))
	f.Add("pull_request", []byte(`null`))
	f.Fuzz(func(t *testing.T, event string, body []byte) {
		_, stored, e := integrations.ParseGitHubWebhook(event, body, now)
		if e != nil {
			if stored != nil {
				t.Fatal("refused delivery still returned evidence")
			}
			return
		}
		if !json.Valid(stored) || strings.Contains(strings.ReplaceAll(string(stored), `\\`, ""), `\u0000`) {
			t.Fatalf("accepted evidence that cannot be stored: %s", stored)
		}
	})
}

func TestStoredWebhookEvidenceDropsUnknownFields(t *testing.T) {
	now := time.Date(2030, 1, 2, 0, 0, 0, 0, time.UTC)
	_, ping, e := integrations.ParseGitHubWebhook("ping", []byte(`{"repository":{"id":1,"full_name":"o/r"},"zen":"Z","hook":{"config":{"secret":"PRIVATE"}}}`), now)
	if e != nil || string(ping) != `{}` {
		t.Fatalf("ping: %s %v", ping, e)
	}
	_, pull, e := integrations.ParseGitHubWebhook("pull_request", []byte(`{"repository":{"id":1,"full_name":"o/r"},"token":"PRIVATE","pull_request":{"number":1,"title":"T","state":"open","updated_at":"2030-01-01T00:00:00Z"}}`), now)
	if e != nil || strings.Contains(string(pull), "PRIVATE") {
		t.Fatalf("pull request: %s %v", pull, e)
	}
}
