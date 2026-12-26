//go:build integration

// Package testdb creates an isolated real Postgres database for each integration test.
package testdb

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/redis/go-redis/v9"
	"github.com/slipgraph/slipgraph/internal/platform/database"
	"github.com/testcontainers/testcontainers-go"
	"github.com/testcontainers/testcontainers-go/wait"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

type Fixture struct {
	Pool     *pgxpool.Pool
	Admin    *pgx.Conn
	DSN      string
	AdminDSN string
	OwnerDSN string
}

// server is one migrated Postgres per test program. Each test gets its own copy of
// the migrated database, so tests share nothing but the running server. The
// testcontainers reaper removes the containers when the program ends.
type server struct {
	address   string
	passwords map[string]string
}

func (s server) dsn(role, name string) string {
	return fmt.Sprintf("postgres://%s:%s@%s/%s?sslmode=disable", role, s.passwords[strings.TrimPrefix(role, "slipgraph_")], s.address, name)
}

var (
	postgres    = sync.OnceValues(startPostgres)
	redisServer = sync.OnceValues(startRedis)
)

func start(ctx context.Context, request testcontainers.ContainerRequest) (string, error) {
	container, err := testcontainers.GenericContainer(ctx, testcontainers.GenericContainerRequest{ContainerRequest: request, Started: true})
	if err != nil {
		return "", err
	}
	host, err := container.Host(ctx)
	if err != nil {
		return "", err
	}
	port, err := container.MappedPort(ctx, request.ExposedPorts[0])
	if err != nil {
		return "", err
	}
	return host + ":" + port.Port(), nil
}

// unflushed skips waiting for the disk. Only a crash of the whole machine could lose
// data, and these databases do not outlive the test program.
var unflushed = []string{"postgres", "-c", "fsync=off", "-c", "synchronous_commit=off", "-c", "full_page_writes=off"}

func startPostgres() (server, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	s := server{passwords: map[string]string{"postgres": uuid.NewString(), "owner": uuid.NewString(), "app": uuid.NewString()}}
	root, err := os.Getwd()
	if err != nil {
		return s, err
	}
	for {
		if _, err := os.Stat(filepath.Join(root, "go.mod")); err == nil {
			break
		}
		parent := filepath.Dir(root)
		if parent == root {
			return s, errors.New("repository root not found")
		}
		root = parent
	}
	files := []testcontainers.ContainerFile{{HostFilePath: filepath.Join(root, "deploy/postgres-init.sh"), ContainerFilePath: "/docker-entrypoint-initdb.d/10-roles.sh", FileMode: 0o644}}
	for _, name := range []string{"owner", "app"} {
		files = append(files, testcontainers.ContainerFile{Reader: strings.NewReader(s.passwords[name]), ContainerFilePath: "/run/" + name + "/" + name + "_password", FileMode: 0o444})
	}
	s.address, err = start(ctx, testcontainers.ContainerRequest{Image: "pgvector/pgvector:pg16", Cmd: unflushed, ExposedPorts: []string{"5432/tcp"}, Env: map[string]string{"POSTGRES_PASSWORD": s.passwords["postgres"], "POSTGRES_DB": "slipgraph", "POSTGRES_USER": "postgres"}, Files: files, WaitingFor: wait.ForLog("database system is ready to accept connections").WithOccurrence(2).WithStartupTimeout(2 * time.Minute)})
	if err != nil {
		return s, err
	}
	owner, err := sql.Open("pgx", s.dsn("slipgraph_owner", "slipgraph"))
	if err != nil {
		return s, err
	}
	defer func() { _ = owner.Close() }()
	provider, err := goose.NewProvider(goose.DialectPostgres, owner, os.DirFS(filepath.Join(root, "db/migrations")), goose.WithTableName("migrations.goose_db_version"), goose.WithDisableGlobalRegistry(true))
	if err != nil {
		return s, err
	}
	_, err = provider.Up(ctx)
	return s, err
}

func startRedis() (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	return start(ctx, testcontainers.ContainerRequest{Image: "redis:7-alpine", ExposedPorts: []string{"6379/tcp"}, WaitingFor: wait.ForListeningPort("6379/tcp")})
}

// Redis returns a client of the shared Redis server. Every key and topic starts with
// a random workspace ID, so tests cannot meet there.
func Redis(t *testing.T) *redis.Client {
	t.Helper()
	address, err := redisServer()
	if err != nil {
		t.Fatal(err)
	}
	client := redis.NewClient(&redis.Options{Addr: address})
	t.Cleanup(func() { _ = client.Close() })
	return client
}

func New(t *testing.T) *Fixture {
	t.Helper()
	s, err := postgres()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	name := "test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	manage := func(ctx context.Context, statements ...string) error {
		connection, err := pgx.Connect(ctx, s.dsn("postgres", "postgres"))
		if err != nil {
			return err
		}
		defer func() { _ = connection.Close(ctx) }()
		for _, statement := range statements {
			if _, err := connection.Exec(ctx, statement); err != nil {
				return err
			}
		}
		return nil
	}
	// A copy has everything except the database's own grants, set in postgres-init.sh.
	if err := manage(ctx, "CREATE DATABASE "+name+" TEMPLATE slipgraph", "REVOKE ALL ON DATABASE "+name+" FROM PUBLIC", "GRANT CONNECT ON DATABASE "+name+" TO slipgraph_owner, slipgraph_app"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		cleanup, cancel := context.WithTimeout(context.Background(), 30*time.Second)
		defer cancel()
		if err := manage(cleanup, "DROP DATABASE "+name+" WITH (FORCE)"); err != nil {
			t.Error(err)
		}
	})
	pool, err := database.Open(ctx, s.dsn("slipgraph_app", name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	admin, err := pgx.Connect(ctx, s.dsn("postgres", name))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = admin.Close(context.Background()) })
	return &Fixture{Pool: pool, Admin: admin, DSN: s.dsn("slipgraph_app", name), AdminDSN: s.dsn("postgres", name), OwnerDSN: s.dsn("slipgraph_owner", name)}
}
