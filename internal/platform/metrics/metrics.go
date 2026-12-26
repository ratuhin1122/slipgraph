// Package metrics holds the process's Prometheus metrics. Labels come only from fixed
// names in the code, never from users: no workspace, user, path or content reaches them.
package metrics

import (
	"net/http"
	"strconv"
	"time"

	"github.com/prometheus/client_golang/prometheus"
	"github.com/prometheus/client_golang/prometheus/collectors"
	"github.com/prometheus/client_golang/prometheus/promauto"
	"github.com/prometheus/client_golang/prometheus/promhttp"
)

var (
	registry = prometheus.NewRegistry()
	factory  = promauto.With(registry)

	requests = factory.NewCounterVec(prometheus.CounterOpts{
		Name: "slipgraph_http_requests_total", Help: "HTTP requests by route pattern and status."}, []string{"method", "route", "status"})
	latency = factory.NewHistogramVec(prometheus.HistogramOpts{
		Name: "slipgraph_http_request_duration_seconds", Help: "HTTP request duration, without websockets.",
		Buckets: []float64{.005, .01, .025, .05, .1, .25, .5, 1, 2.5, 5, 10, 30, 120}}, []string{"method", "route"})
	queueDepth = factory.NewGaugeVec(prometheus.GaugeOpts{
		Name: "slipgraph_queue_depth", Help: "Work waiting, summed over all workspaces."}, []string{"queue"})
	queueAge = factory.NewGaugeVec(prometheus.GaugeOpts{
		Name: "slipgraph_queue_oldest_seconds", Help: "How long the oldest waiting item has been due."}, []string{"queue"})
	queueMeasured = factory.NewGauge(prometheus.GaugeOpts{
		Name: "slipgraph_queue_measured_timestamp_seconds", Help: "When the queue metrics were last measured completely."})
	jobs = factory.NewCounterVec(prometheus.CounterOpts{
		Name: "slipgraph_jobs_total", Help: "Finished background work by result: ok, failed or limited (quota)."}, []string{"job", "result"})
	modelLatency = factory.NewHistogramVec(prometheus.HistogramOpts{
		Name: "slipgraph_model_request_duration_seconds", Help: "Calls to language, embedding and transcription models.",
		Buckets: []float64{.1, .25, .5, 1, 2.5, 5, 10, 20, 30, 45, 60, 120, 300}}, []string{"operation", "result"})
	modelTokens = factory.NewCounterVec(prometheus.CounterOpts{
		Name: "slipgraph_model_tokens_total", Help: "Tokens charged to workspace budgets."}, []string{"operation", "direction"})
	modelCost = factory.NewCounterVec(prometheus.CounterOpts{
		Name: "slipgraph_model_cost_microusd_total", Help: "Cost charged to workspace budgets, in millionths of a US dollar."}, []string{"operation"})
	websockets = factory.NewGauge(prometheus.GaugeOpts{
		Name: "slipgraph_websocket_connections", Help: "Open websocket connections."})
)

// Version publishes which release is running, so graphs show when a deploy happened.
func Version(version string) {
	factory.NewGauge(prometheus.GaugeOpts{Name: "slipgraph_build_info", Help: "Always 1; the label is the running release.", ConstLabels: prometheus.Labels{"version": version}}).Set(1)
}

func init() {
	registry.MustRegister(collectors.NewGoCollector(), collectors.NewProcessCollector(collectors.ProcessCollectorOpts{}))
}

// Handler serves the metrics. It belongs only on the private metrics listener.
func Handler() http.Handler { return promhttp.HandlerFor(registry, promhttp.HandlerOpts{}) }

// Request records a finished HTTP request. route is the pattern the router matched.
func Request(method, route string, status int, duration time.Duration) {
	switch method {
	case http.MethodGet, http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete, http.MethodHead, http.MethodOptions:
	default:
		method = "OTHER"
	}
	if route == "" {
		route = "unmatched"
	}
	requests.WithLabelValues(method, route, strconv.Itoa(status)).Inc()
	if status != http.StatusSwitchingProtocols {
		latency.WithLabelValues(method, route).Observe(duration.Seconds())
	}
}

// Queue is the waiting work of one kind.
type Queue struct {
	Depth         int64
	OldestSeconds float64
}

// Queues publishes one complete measurement of every queue.
func Queues(measured map[string]Queue) {
	for name, queue := range measured {
		queueDepth.WithLabelValues(name).Set(float64(queue.Depth))
		queueAge.WithLabelValues(name).Set(queue.OldestSeconds)
	}
	queueMeasured.SetToCurrentTime()
}

func result(err error) string {
	if err != nil {
		return "failed"
	}
	return "ok"
}

// Job counts a finished piece of background work.
func Job(name string, err error) { jobs.WithLabelValues(name, result(err)).Inc() }

// JobLimited counts work refused because a workspace used up its quota.
func JobLimited(name string) { jobs.WithLabelValues(name, "limited").Inc() }

// ModelCall records one call to a model provider that began at start.
func ModelCall(operation string, start time.Time, err error) {
	modelLatency.WithLabelValues(operation, result(err)).Observe(time.Since(start).Seconds())
}

// ModelUsage records what a call was charged. Search charges its estimate up front.
func ModelUsage(operation string, input, output, costMicroUSD int64) {
	modelTokens.WithLabelValues(operation, "input").Add(float64(input))
	modelTokens.WithLabelValues(operation, "output").Add(float64(output))
	modelCost.WithLabelValues(operation).Add(float64(costMicroUSD))
}

// WebsocketOpened counts a connection until the returned function is called.
func WebsocketOpened() (closed func()) {
	websockets.Inc()
	return websockets.Dec
}
