package events

import (
	"context"
	"errors"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/slipgraph/slipgraph/internal/platform/database"
	"github.com/slipgraph/slipgraph/internal/platform/logging"
	"github.com/slipgraph/slipgraph/internal/platform/metrics"
	"github.com/slipgraph/slipgraph/internal/policy"
	"log/slog"
	"time"
)

// SessionSource is implemented only by auth; scopes come from authenticated
// service sessions, never from an inbound event's body or a Redis channel name.
type SessionSource interface {
	ConsumerSessions(context.Context) ([]policy.Actor, error)
	Prune(context.Context) error
	AuthorizeConsumer(context.Context, database.TenantTx, policy.Actor) error
}
type Consumer struct {
	Name   string
	Handle func(context.Context, database.TenantTx, policy.Actor, uuid.UUID) error
}
type Dispatcher struct {
	Pool      *pgxpool.Pool
	Sessions  SessionSource
	Consumers []Consumer
	Logger    *slog.Logger
}

func (d *Dispatcher) Dispatch(ctx context.Context) error {
	actors, err := d.Sessions.ConsumerSessions(ctx)
	if err != nil {
		return err
	}
	var failures []error
	for _, actor := range actors {
		if !policy.Can(ctx, actor, policy.EventConsume, policy.Resource{WorkspaceID: actor.WorkspaceID}) {
			return errors.New("consumer authorization failed")
		}
		workspace, err := uuid.Parse(actor.WorkspaceID)
		if err != nil {
			return err
		}
		if err := d.dispatchWorkspace(ctx, actor, workspace); err != nil {
			failures = append(failures, err)
		}
	}
	return errors.Join(failures...)
}

// maxFailures ends a consumer's turn for one pass. A single bad event is stepped
// over; an outage does not repeat a slow failure for every waiting event.
const maxFailures = 3

// dispatchWorkspace offers waiting events, oldest first, to every consumer that has
// not received them. Each consumer runs in a savepoint: a failure undoes only its own
// work, and the event stays unpublished until that consumer succeeds.
func (d *Dispatcher) dispatchWorkspace(ctx context.Context, actor policy.Actor, workspace uuid.UUID) error {
	failed := map[string]int{}
	var failures []error
	var afterTime time.Time
	var afterID uuid.UUID
	for batch := 0; batch < 10; batch++ {
		processed := false
		err := database.WithTenant(ctx, d.Pool, workspace, func(tx database.TenantTx) error {
			if err := d.Sessions.AuthorizeConsumer(ctx, tx, actor); err != nil {
				return err
			}
			active, suspended := []string{}, []string{}
			for _, consumer := range d.Consumers {
				if failed[consumer.Name] < maxFailures {
					active = append(active, consumer.Name)
				} else {
					suspended = append(suspended, consumer.Name)
				}
			}
			// Events that wait only for a suspended consumer are left for the next pass.
			rows, err := tx.Query(ctx, `SELECT e.id,e.created_at FROM app.events e WHERE e.workspace_id=$1 AND e.published_at IS NULL AND (e.created_at,e.id)>($2,$3) AND (EXISTS(SELECT 1 FROM unnest($4::text[]) c WHERE NOT EXISTS(SELECT 1 FROM app.delivery_receipts r WHERE r.workspace_id=$1 AND r.event_id=e.id AND r.consumer=c)) OR NOT EXISTS(SELECT 1 FROM unnest($5::text[]) c WHERE NOT EXISTS(SELECT 1 FROM app.delivery_receipts r WHERE r.workspace_id=$1 AND r.event_id=e.id AND r.consumer=c))) ORDER BY e.created_at,e.id LIMIT 25 FOR UPDATE OF e SKIP LOCKED`, workspace, afterTime, afterID, active, suspended)
			if err != nil {
				return err
			}
			var ids []uuid.UUID
			for rows.Next() {
				var eventID uuid.UUID
				if err := rows.Scan(&eventID, &afterTime); err != nil {
					rows.Close()
					return err
				}
				ids = append(ids, eventID)
				afterID = eventID
			}
			err = rows.Err()
			rows.Close()
			if err != nil {
				return err
			}
			processed = len(ids) > 0
			for _, eventID := range ids {
				complete := true
				for _, consumer := range d.Consumers {
					var received bool
					if err := tx.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM app.delivery_receipts WHERE workspace_id=$1 AND event_id=$2 AND consumer=$3)`, workspace, eventID, consumer.Name).Scan(&received); err != nil {
						return err
					}
					if received {
						continue
					}
					if failed[consumer.Name] >= maxFailures {
						complete = false
						continue
					}
					if _, err := tx.Exec(ctx, "SAVEPOINT consumer_delivery"); err != nil {
						return err
					}
					err := consumer.Handle(ctx, tx, actor, eventID)
					metrics.Job("event/"+consumer.Name, err)
					if err != nil {
						if _, rollback := tx.Exec(ctx, "ROLLBACK TO SAVEPOINT consumer_delivery"); rollback != nil {
							return errors.Join(err, rollback)
						}
						failed[consumer.Name]++
						if d.Logger != nil && ctx.Err() == nil {
							d.Logger.ErrorContext(ctx, "consumer failed", logging.Job(consumer.Name), "workspace_id", workspace.String(), "event_id", eventID.String(), logging.Failure(err))
						}
						failures = append(failures, err)
						complete = false
						continue
					}
					if _, err := tx.Exec(ctx, "RELEASE SAVEPOINT consumer_delivery"); err != nil {
						return err
					}
					if _, err := tx.Exec(ctx, `INSERT INTO app.delivery_receipts(workspace_id,event_id,consumer) VALUES($1,$2,$3) ON CONFLICT DO NOTHING`, workspace, eventID, consumer.Name); err != nil {
						return err
					}
				}
				if !complete {
					continue
				}
				if _, err := tx.Exec(ctx, `UPDATE app.events SET published_at=now() WHERE id=$1 AND workspace_id=$2`, eventID, workspace); err != nil {
					return err
				}
			}
			return nil
		})
		if err != nil {
			return errors.Join(append(failures, err)...)
		}
		if !processed {
			break
		}
	}
	return errors.Join(failures...)
}
func (d *Dispatcher) Run(ctx context.Context) {
	ticker := time.NewTicker(time.Second)
	defer ticker.Stop()
	cleanup := time.NewTicker(time.Minute)
	defer cleanup.Stop()
	for {
		if err := d.Dispatch(ctx); err != nil && ctx.Err() == nil {
			d.Logger.ErrorContext(ctx, "consumer failed", logging.Job("dispatcher"), logging.Failure(err))
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-cleanup.C:
			if err := d.Sessions.Prune(ctx); err != nil {
				d.Logger.ErrorContext(ctx, "consumer failed", logging.Job("dispatcher"), logging.Failure(err))
			}
		}
	}
}
