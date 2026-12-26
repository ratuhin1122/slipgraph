package events

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/slipgraph/slipgraph/internal/platform/database"
	"github.com/slipgraph/slipgraph/internal/platform/logging"
	"github.com/slipgraph/slipgraph/internal/platform/metrics"
	"github.com/slipgraph/slipgraph/internal/policy"
)

// Backlog measures waiting work for the queue metrics. It reads each workspace through
// its own authorized service session and publishes only totals.
type Backlog struct {
	Pool     *pgxpool.Pool
	Sessions SessionSource
	Logger   *slog.Logger
}

// Measure publishes nothing unless every workspace could be read, so a partial count
// never looks like a shrinking queue.
func (b *Backlog) Measure(ctx context.Context) error {
	actors, err := b.Sessions.ConsumerSessions(ctx)
	if err != nil {
		return err
	}
	total := map[string]metrics.Queue{"events": {}, "agent": {}, "search": {}, "search_index": {}, "meetings": {}}
	for _, actor := range actors {
		if !policy.Can(ctx, actor, policy.EventConsume, policy.Resource{WorkspaceID: actor.WorkspaceID}) {
			return errors.New("consumer authorization failed")
		}
		workspace, err := uuid.Parse(actor.WorkspaceID)
		if err != nil {
			return err
		}
		err = database.WithTenant(ctx, b.Pool, workspace, func(tx database.TenantTx) error {
			if err := b.Sessions.AuthorizeConsumer(ctx, tx, actor); err != nil {
				return err
			}
			rows, err := tx.Query(ctx, `SELECT queue,count(*),coalesce(extract(epoch FROM clock_timestamp()-min(due)),0)::float8 FROM (
 SELECT 'events' queue,created_at due FROM app.events WHERE workspace_id=$1 AND published_at IS NULL
 UNION ALL SELECT 'agent',started_at FROM app.agent_runs WHERE workspace_id=$1 AND status='queued'
 UNION ALL SELECT 'search',created_at FROM app.search_requests WHERE workspace_id=$1 AND status='queued'
 UNION ALL SELECT 'search_index',retry_at FROM app.search_index_jobs WHERE workspace_id=$1 AND generation>processed_generation AND retry_at<=clock_timestamp()
 UNION ALL SELECT 'meetings',created_at FROM app.meetings WHERE workspace_id=$1 AND status='queued') waiting GROUP BY queue`, tx.WorkspaceID())
			if err != nil {
				return err
			}
			defer rows.Close()
			for rows.Next() {
				var name string
				var queue metrics.Queue
				if err := rows.Scan(&name, &queue.Depth, &queue.OldestSeconds); err != nil {
					return err
				}
				queue.Depth += total[name].Depth
				queue.OldestSeconds = max(queue.OldestSeconds, total[name].OldestSeconds)
				total[name] = queue
			}
			return rows.Err()
		})
		if err != nil {
			return err
		}
	}
	metrics.Queues(total)
	return nil
}

func (b *Backlog) Run(ctx context.Context) {
	ticker := time.NewTicker(15 * time.Second)
	defer ticker.Stop()
	for {
		if err := b.Measure(ctx); err != nil && ctx.Err() == nil {
			b.Logger.ErrorContext(ctx, "queue measurement failed", logging.Failure(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}
