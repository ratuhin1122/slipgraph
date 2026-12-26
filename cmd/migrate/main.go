package main

import (
	"context"
	"database/sql"
	"errors"
	"os"
	"strconv"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/slipgraph/slipgraph/internal/platform/config"
	"github.com/slipgraph/slipgraph/internal/platform/logging"
)

var errUsage = errors.New("usage: migrate [up | down-to VERSION]")

// run applies all migrations, or with "down-to VERSION" removes every migration after
// that version. Going down deletes the data those migrations hold: back up first.
func run(args []string) int {
	logger := logging.New(os.Stdout, "info")
	target := int64(-1)
	switch {
	case len(args) == 0, len(args) == 1 && args[0] == "up":
	case len(args) == 2 && args[0] == "down-to":
		version, err := strconv.ParseInt(args[1], 10, 64)
		if err != nil || version < 0 {
			println(errUsage.Error())
			return 2
		}
		target = version
	default:
		println(errUsage.Error())
		return 2
	}
	cfg, err := config.Load(":8080")
	if err != nil {
		logger.Error("startup failed", logging.Failure(err))
		return 1
	}
	db, err := sql.Open("pgx", cfg.DatabaseURL)
	if err != nil {
		logger.Error("startup failed", logging.Failure(err))
		return 1
	}
	defer func() { _ = db.Close() }()
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	// Migration bookkeeping is infrastructure metadata, isolated from tenant tables.
	provider, err := goose.NewProvider(goose.DialectPostgres, db, os.DirFS("db/migrations"), goose.WithTableName("migrations.goose_db_version"), goose.WithDisableGlobalRegistry(true))
	if err == nil && target < 0 {
		_, err = provider.Up(ctx)
	} else if err == nil {
		_, err = provider.DownTo(ctx, target)
	}
	if err != nil {
		logger.Error("startup failed", logging.Failure(err))
		return 1
	}
	logger.Info("stopped")
	return 0
}
func main() { os.Exit(run(os.Args[1:])) }
