// Package metrics provides Prometheus metrics for vsearch.
package metrics

import (
	"net/http"
	"strconv"
	"time"
)

// Metrics holds application metrics.
type Metrics struct {
	requestsTotal   map[string]int64
	requestDuration map[string][]float64
	errorsTotal     map[string]int64
}

// New creates a new Metrics instance.
func New() *Metrics {
	return &Metrics{
		requestsTotal:   make(map[string]int64),
		requestDuration: make(map[string][]float64),
		errorsTotal:     make(map[string]int64),
	}
}

// RecordRequest records a request.
func (m *Metrics) RecordRequest(path string, status int, duration time.Duration) {
	key := path + "_" + strconv.Itoa(status)
	m.requestsTotal[key]++
	m.requestDuration[path] = append(m.requestDuration[path], duration.Seconds())
	if status >= 400 {
		m.errorsTotal[path]++
	}
}

// Handler returns an HTTP handler for metrics endpoint.
func (m *Metrics) Handler() http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "text/plain")
		w.WriteHeader(http.StatusOK)

		// Output basic metrics in Prometheus format
		for key, count := range m.requestsTotal {
			w.Write([]byte("vsearch_requests_total{path_status=\"" + key + "\"} " + strconv.FormatInt(count, 10) + "\n"))
		}
		for path, count := range m.errorsTotal {
			w.Write([]byte("vsearch_errors_total{path=\"" + path + "\"} " + strconv.FormatInt(count, 10) + "\n"))
		}
	})
}
