//go:build integration

package database_test

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"testing"

	"github.com/slipgraph/slipgraph/internal/platform/testdb"
)

// schema describes every table, column, constraint, index, policy, trigger, function,
// view and grant, so a migration that does not undo or redo everything is noticed.
const schema = `SELECT coalesce(string_agg(line,E'\n' ORDER BY line),'') FROM (
 SELECT 'column '||table_schema||'.'||table_name||'.'||column_name||' '||udt_name||' '||is_nullable||' '||coalesce(column_default,'') line FROM information_schema.columns WHERE table_schema IN ('app','identity')
 UNION ALL SELECT 'constraint '||conrelid::regclass||' '||pg_get_constraintdef(c.oid) FROM pg_constraint c JOIN pg_namespace n ON n.oid=c.connamespace WHERE n.nspname IN ('app','identity')
 UNION ALL SELECT 'index '||indexdef FROM pg_indexes WHERE schemaname IN ('app','identity')
 UNION ALL SELECT 'policy '||schemaname||'.'||tablename||' '||policyname||' '||cmd||' '||roles::text||' '||coalesce(qual,'')||' '||coalesce(with_check,'') FROM pg_policies
 UNION ALL SELECT 'rls '||c.oid::regclass||' '||relrowsecurity||' '||relforcerowsecurity||' '||coalesce(relacl::text,'') FROM pg_class c JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN ('app','identity') AND relkind IN ('r','v')
 UNION ALL SELECT 'trigger '||pg_get_triggerdef(t.oid) FROM pg_trigger t JOIN pg_class c ON c.oid=t.tgrelid JOIN pg_namespace n ON n.oid=c.relnamespace WHERE n.nspname IN ('app','identity') AND NOT tgisinternal
 UNION ALL SELECT 'function '||pg_get_functiondef(p.oid)||' '||coalesce(proacl::text,'') FROM pg_proc p JOIN pg_namespace n ON n.oid=p.pronamespace WHERE n.nspname IN ('app','identity')
) lines`

// Every migration can be undone and applied again, one by one and all together, using
// the program that operators run.
func TestMigrationsGoDownAndUpAgain(t *testing.T) {
	db := testdb.New(t)
	ctx := context.Background()
	root, e := filepath.Abs("../../..")
	if e != nil {
		t.Fatal(e)
	}
	program := filepath.Join(t.TempDir(), "migrate.exe")
	build := exec.Command("go", "build", "-o", program, "./cmd/migrate")
	build.Dir = root
	if out, e := build.CombinedOutput(); e != nil {
		t.Fatalf("%v %s", e, out)
	}
	migrate := func(args ...string) {
		t.Helper()
		command := exec.Command(program, args...)
		command.Dir = root
		command.Env = append(os.Environ(), "APP_ENV=test", "DATABASE_URL="+db.OwnerDSN, "REDIS_URL=redis://localhost:6379/0")
		if out, e := command.CombinedOutput(); e != nil {
			t.Fatalf("migrate %v: %v %s", args, e, out)
		}
	}
	read := func(query string) (text string) {
		t.Helper()
		if e := db.Admin.QueryRow(ctx, query).Scan(&text); e != nil {
			t.Fatal(e)
		}
		return text
	}
	want := read(schema)
	for _, version := range []string{"9", "8", "7", "6", "5", "4", "3", "2", "1"} {
		migrate("down-to", version)
		migrate("up")
		if got := read(schema); got != want {
			t.Fatalf("schema differs after returning from version %s\ngot:\n%s\nwant:\n%s", version, got, want)
		}
	}
	migrate("down-to", "0")
	if got := read(`SELECT count(*)::text FROM information_schema.tables WHERE table_schema IN ('app','identity')`); got != "0" {
		t.Fatalf("%s tables remain with no migration applied", got)
	}
	migrate("up")
	if got := read(schema); got != want {
		t.Fatalf("schema differs after a full cycle\ngot:\n%s\nwant:\n%s", got, want)
	}

	// Undoing the newest migration leaves everyone else's data alone.
	if _, e = db.Admin.Exec(ctx, `WITH o AS (INSERT INTO app.objects(id,workspace_id,type,created_by) VALUES('018f0000-0000-7000-8000-000000000001','018f0000-0000-7000-8000-000000000001','workspace','018f0000-0000-7000-8000-000000000002')) INSERT INTO app.workspaces(id,workspace_id,name) VALUES('018f0000-0000-7000-8000-000000000001','018f0000-0000-7000-8000-000000000001','Kept')`); e != nil {
		t.Fatal(e)
	}
	migrate("down-to", "9")
	migrate("up")
	if got := read(`SELECT string_agg(name,',') FROM app.workspaces`); got != "Kept" {
		t.Fatalf("workspaces after rollback: %q", got)
	}
}
