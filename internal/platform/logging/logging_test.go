package logging

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"
)

func TestRedaction(t *testing.T) {
	var out bytes.Buffer
	logger := New(&out, "info")
	logger.Info("password=message-secret", "password", "password-secret", "database_url", "postgres://url-secret", "error", errors.New("token=error-secret"), "nested", slog.GroupValue(slog.String("token", "group-secret")))
	for _, secret := range []string{"message-secret", "password-secret", "url-secret", "error-secret", "group-secret"} {
		if strings.Contains(out.String(), secret) {
			t.Fatalf("leaked %s", secret)
		}
	}
	if !strings.Contains(out.String(), "[REDACTED]") {
		t.Fatal("missing redaction")
	}
}

func TestAllowedKeysCannotSmuggleSecretValues(t *testing.T) {
	var out bytes.Buffer
	l := New(&out, "info")
	for _, key := range []string{"workspace_id", "request_id", "run_id", "method", "status", "input_tokens", "output_tokens", "cost_microusd", "duration_ms", "event_id", "route", "job", "failure", "service", "event", "time", "level"} {
		l.Info("request", key, "CANARY-SECRET", "nested", slog.GroupValue(slog.String(key, "CANARY-SECRET")))
	}
	if strings.Contains(out.String(), "CANARY-SECRET") {
		t.Fatal("allow-listed key leaked untyped secret")
	}
}

// Error text can quote passwords, addresses and content. Only its kind is logged.
type quotaError struct{ error }

func (quotaError) QuotaExhausted() {}

func TestFailureNamesTheKindAndNothingElse(t *testing.T) {
	for _, c := range []struct {
		name string
		err  error
		want string
	}{
		{"unknown", errors.New("token=CANARY"), `"failure":"other"`},
		{"database", fmt.Errorf("save CANARY: %w", &pgconn.PgError{Code: "23505", Message: "CANARY", Detail: "Key (email)=(CANARY)"}), `"failure":"database_23505"`},
		{"timeout", fmt.Errorf("CANARY: %w", context.DeadlineExceeded), `"failure":"timeout"`},
		{"canceled", fmt.Errorf("CANARY: %w", context.Canceled), `"failure":"canceled"`},
		{"quota", fmt.Errorf("CANARY: %w", quotaError{errors.New("CANARY")}), `"failure":"limited"`},
		{"network", &net.OpError{Op: "dial", Net: "tcp", Err: errors.New("CANARY")}, `"failure":"network"`},
	} {
		t.Run(c.name, func(t *testing.T) {
			var out bytes.Buffer
			New(&out, "info").Error("consumer failed", Job("agent"), Failure(c.err))
			if !strings.Contains(out.String(), `"msg":"consumer failed","job":"agent",`+c.want) || strings.Contains(out.String(), "CANARY") {
				t.Fatal(out.String())
			}
		})
	}
}
