package timing

import (
	"fmt"
	"io"
	"sort"
	"sync"
	"time"
)

// Reporter collects duration measurements and renders summaries when enabled.
type Reporter struct {
	enabled bool
	writer  io.Writer

	mu    sync.Mutex
	stats map[string]*stat
}

type stat struct {
	count int
	total time.Duration
	max   time.Duration
}

// NewReporter builds a reporter that aggregates timing data when enabled.
func NewReporter(enabled bool, w io.Writer) *Reporter {
	r := &Reporter{
		enabled: enabled,
		writer:  w,
	}
	if r.writer == nil {
		r.writer = io.Discard
	}
	if enabled {
		r.stats = make(map[string]*stat)
	}
	return r
}

// Enabled reports whether this reporter is capturing data.
func (r *Reporter) Enabled() bool {
	if r == nil {
		return false
	}
	return r.enabled
}

// Start records the beginning of a measurement for the supplied key.
// The returned function must be called to finalize the measurement.
func (r *Reporter) Start(key string) func() {
	if !r.Enabled() {
		return func() {}
	}
	start := time.Now()
	return func() {
		r.add(key, time.Since(start))
	}
}

func (r *Reporter) add(key string, d time.Duration) {
	r.mu.Lock()
	defer r.mu.Unlock()

	entry, ok := r.stats[key]
	if !ok {
		entry = &stat{}
		r.stats[key] = entry
	}
	entry.count++
	entry.total += d
	if d > entry.max {
		entry.max = d
	}
}

// Flush prints an aggregated summary to the configured writer.
func (r *Reporter) Flush() {
	if !r.Enabled() {
		return
	}

	r.mu.Lock()
	if len(r.stats) == 0 {
		r.mu.Unlock()
		fmt.Fprintln(r.writer, "Timing report: no data collected.")
		return
	}

	entries := make([]reportRow, 0, len(r.stats))
	for key, stat := range r.stats {
		entries = append(entries, reportRow{
			name:  key,
			count: stat.count,
			total: stat.total,
			max:   stat.max,
		})
	}
	r.mu.Unlock()

	sort.Slice(entries, func(i, j int) bool {
		if entries[i].total == entries[j].total {
			return entries[i].name < entries[j].name
		}
		return entries[i].total > entries[j].total
	})

	fmt.Fprintln(r.writer, "Timing report:")
	for _, row := range entries {
		avg := time.Duration(0)
		if row.count > 0 {
			avg = row.total / time.Duration(row.count)
		}
		fmt.Fprintf(r.writer, "- %s: count=%d total=%s avg=%s max=%s\n", row.name, row.count, row.total, avg, row.max)
	}
}

type reportRow struct {
	name  string
	count int
	total time.Duration
	max   time.Duration
}
