package database

import (
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// breaking matches changes that break the version still running during a deploy.
var breaking = regexp.MustCompile(`(?i)\b(DROP\s+(TABLE|COLUMN|VIEW|FUNCTION|SCHEMA|TYPE)|RENAME|TRUNCATE|SET\s+NOT\s+NULL|ALTER\s+COLUMN\s+\w+\s+(SET\s+DATA\s+)?TYPE|REVOKE)\b`)

func expandOnly(name, sql string) bool {
	up, _, _ := strings.Cut(sql, "-- +goose Down")
	return strings.Contains(name, "_contract_") || !breaking.MatchString(up)
}

// A deploy migrates while the old version still runs, so migrations only add. Removing
// things needs a later release and a file named NNNNN_contract_*.sql.
func TestNewMigrationsOnlyAdd(t *testing.T) {
	files, e := filepath.Glob("../../../db/migrations/*.sql")
	if e != nil || len(files) < 10 {
		t.Fatal(len(files), e)
	}
	for _, file := range files {
		name := filepath.Base(file)
		data, e := os.ReadFile(file)
		if e != nil {
			t.Fatal(e)
		}
		if !strings.Contains(string(data), "-- +goose Down") {
			t.Errorf("%s cannot be undone", name)
		}
		// The first ten were written before the first versioned release.
		if name >= "00011" && !expandOnly(name, string(data)) {
			t.Errorf("%s breaks the running version; see docs/ROLLBACK.md", name)
		}
	}
}

func TestExpandOnlyRecognizesBreakingChanges(t *testing.T) {
	for _, c := range []struct {
		name, sql string
		want      bool
	}{
		{"00011_a.sql", "CREATE TABLE app.x(id uuid);\nALTER TABLE app.tasks ADD COLUMN note text;\n-- +goose Down\nDROP TABLE app.x;", true},
		{"00011_a.sql", "ALTER TABLE app.tasks DROP COLUMN title;", false},
		{"00011_a.sql", "alter table app.tasks rename column title to name;", false},
		{"00011_a.sql", "ALTER TABLE app.tasks ALTER COLUMN title TYPE varchar(10);", false},
		{"00011_a.sql", "ALTER TABLE app.tasks ALTER COLUMN owner SET NOT NULL;", false},
		{"00012_contract_a.sql", "ALTER TABLE app.tasks DROP COLUMN title;", true},
	} {
		t.Run(c.sql, func(t *testing.T) {
			if got := expandOnly(c.name, c.sql); got != c.want {
				t.Fatalf("expandOnly is %v, want %v", got, c.want)
			}
		})
	}
}
