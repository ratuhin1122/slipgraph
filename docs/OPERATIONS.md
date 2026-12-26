# Operations

## Logs

The API and worker write one JSON object per line to standard output. Unknown fields
and all free text are replaced with `[REDACTED]`; only these are logged:

| Field | Meaning |
|---|---|
| `request_id` | One HTTP request. The user's response carries it in `X-Request-ID`. |
| `route`, `method`, `status`, `duration_ms` | The matched pattern, such as `/tasks/{taskId}`, never the real path |
| `job` | Background work or event consumer a message is about |
| `workspace_id`, `run_id`, `event_id` | Which workspace, job and event |
| `failure` | Kind of error: `database_<SQLSTATE>`, `database_unreachable`, `timeout`, `network`, `limited` (quota used up), `canceled` or `other` |
| `input_tokens`, `output_tokens`, `cost_microusd` | Charged model usage |

To investigate a user's report, ask for the `X-Request-ID` and search for it. Error
text is never logged because it can quote passwords or content.

## Metrics

Set `METRICS_ADDR` (Compose uses `:9090`) to serve Prometheus metrics at `/metrics` on
a separate listener. It has no login, so keep it on the private network and never
publish the port. It holds totals only: no workspace, user or content.

Start the bundled Prometheus on <http://localhost:9090>:

```sh
docker compose -f docker-compose.yml -f docker-compose.monitoring.yml up -d
```

| Metric | Shows |
|---|---|
| `slipgraph_http_requests_total` | Traffic and error rate |
| `slipgraph_http_request_duration_seconds` | Latency, without websockets |
| `slipgraph_queue_depth`, `slipgraph_queue_oldest_seconds` | Waiting work and how late it is |
| `slipgraph_queue_measured_timestamp_seconds` | Whether the worker is still measuring |
| `slipgraph_jobs_total` | Background work: `ok`, `failed` or `limited` by quota |
| `slipgraph_model_request_duration_seconds` | Model latency and failures |
| `slipgraph_model_tokens_total`, `slipgraph_model_cost_microusd_total` | Charged usage. Search and answers charge an estimate before the call; transcription is budgeted in minutes and has no cost here |
| `slipgraph_websocket_connections` | Open live connections |

## Alerts

The rules are in `deploy/monitoring/alerts.yml`. No notification target is configured:
add your Alertmanager to `deploy/monitoring/prometheus.yml`. Thresholds are starting
points; adjust them once you know normal traffic. `page` needs someone now, `ticket`
can wait for working hours.

| Alert | Severity | First steps |
|---|---|---|
| `ServiceDown` | page | `docker compose ps`, then the service's log. `startup failed` names the `failure`. |
| `HighErrorRate` | page | Search the log for `"status":500` and group by `route` and `failure`. Roll back if it began with a deploy. |
| `SlowRequests` | ticket | Compare routes; check database load and slow queries. |
| `QueueStuck` | page | Search for `consumer failed` with the matching `job`. Work is kept and retried once the cause is fixed. |
| `QueueTooLong` | ticket | If the oldest item is recent, it is load, not a fault. |
| `QueueMetricsStale` | page | The worker is hung or cannot read the database. Restart it; leased jobs recover by themselves. |
| `JobsFailing` | page | Search for the `job` and its `failure`. |
| `ModelCallsFailing` | ticket | Check the provider's status page and the API key. Users can retry failed runs. |
| `ModelSlow` | ticket | Check the provider's status page. Agent calls stop after 30 seconds. |
| `ModelCostHigh` | ticket | Compare operations. Lower `LLM_DAILY_COST_MICROUSD` to cap each workspace. |
| `WebsocketsDropped` | ticket | Usually an API or proxy restart; browsers reconnect. Check Redis if they do not. |
| `WebsocketsNearLimit` | ticket | Raise `worker_connections` in `web/nginx.conf` or add a web server. |
