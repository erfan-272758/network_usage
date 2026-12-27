// Package metrics is a tiny Prometheus text-format registry (counters and
// sum/count summaries) so the service needs no extra dependency.
package metrics

import (
	"fmt"
	"sort"
	"strings"
	"sync"
)

type series struct {
	name   string
	labels string
}

// Registry holds counters and summaries keyed by name and label set.
type Registry struct {
	mu    sync.Mutex
	cnt   map[series]float64
	sum   map[series]float64
	count map[series]uint64
	help  map[string]string
}

// New returns an empty registry.
func New() *Registry {
	return &Registry{cnt: map[series]float64{}, sum: map[series]float64{}, count: map[series]uint64{}, help: map[string]string{}}
}

func lbl(kv []string) string {
	if len(kv) == 0 {
		return ""
	}
	parts := make([]string, 0, len(kv)/2)
	for i := 0; i+1 < len(kv); i += 2 {
		parts = append(parts, fmt.Sprintf("%s=%q", kv[i], kv[i+1]))
	}
	return "{" + strings.Join(parts, ",") + "}"
}

// Inc adds one to a counter. name must end in _total; kv is label name, value pairs.
func (r *Registry) Inc(name string, kv ...string) { r.Add(name, 1, kv...) }

// Add adds v to a counter.
func (r *Registry) Add(name string, v float64, kv ...string) {
	if r == nil {
		return
	}
	r.mu.Lock()
	r.cnt[series{name, lbl(kv)}] += v
	r.mu.Unlock()
}

// Zero registers a counter series at 0 without incrementing it. Prometheus'
// increase() ignores the first sample of a series, so a counter that first
// appears already at 1 would never show its first event; pre-registering the
// known label sets makes every event, including the first, visible.
func (r *Registry) Zero(name string, kv ...string) {
	if r == nil {
		return
	}
	k := series{name, lbl(kv)}
	r.mu.Lock()
	if _, ok := r.cnt[k]; !ok {
		r.cnt[k] = 0
	}
	r.mu.Unlock()
}

// Observe records one value into a summary (<name>_sum / <name>_count).
func (r *Registry) Observe(name string, v float64, kv ...string) {
	if r == nil {
		return
	}
	k := series{name, lbl(kv)}
	r.mu.Lock()
	r.sum[k] += v
	r.count[k]++
	r.mu.Unlock()
}

// Render writes the registry in Prometheus text format.
func (r *Registry) Render(b *strings.Builder) {
	r.mu.Lock()
	defer r.mu.Unlock()
	emit := func(typ string, keys []series, val func(series) string, suffix string) {
		sort.Slice(keys, func(i, j int) bool {
			if keys[i].name != keys[j].name {
				return keys[i].name < keys[j].name
			}
			return keys[i].labels < keys[j].labels
		})
		last := ""
		for _, k := range keys {
			if k.name != last {
				fmt.Fprintf(b, "# TYPE %s%s %s\n", k.name, suffix, typ)
				last = k.name
			}
			fmt.Fprintf(b, "%s%s%s %s\n", k.name, suffix, k.labels, val(k))
		}
	}
	var ck, sk []series
	for k := range r.cnt {
		ck = append(ck, k)
	}
	for k := range r.sum {
		sk = append(sk, k)
	}
	emit("counter", ck, func(k series) string { return fmt.Sprint(r.cnt[k]) }, "")
	emit("counter", append([]series(nil), sk...), func(k series) string { return fmt.Sprint(r.sum[k]) }, "_sum")
	emit("counter", append([]series(nil), sk...), func(k series) string { return fmt.Sprint(r.count[k]) }, "_count")
}
