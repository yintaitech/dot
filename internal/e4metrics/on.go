//go:build e4measure

package e4metrics

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"sync"
	"syscall"
	"time"
)

// Only an explicitly tagged isolated measurement binary can create these
// fixed-schema aggregate records. No paths, input, output, SQL or credentials.
// The fixture must provision the directory; the executable never creates it.
const directory = "/var/lib/dot/e4-metrics"

var started = time.Now()
var mu sync.Mutex
var times = map[string]timing{}
var counters = map[string]uint64{}

type timing struct {
	Calls       uint64   `json:"calls"`
	Nanoseconds uint64   `json:"nanoseconds"`
	SamplesNS   []uint64 `json:"samples_ns,omitempty"`
}
type Span struct {
	name   string
	before time.Time
}

func Start(name string) Span { return Span{name, time.Now()} }
func (s Span) Done() {
	if s.name == "" {
		return
	}
	elapsed := time.Since(s.before)
	mu.Lock()
	v := times[s.name]
	v.Calls++
	v.Nanoseconds += uint64(elapsed)
	if (s.name == "arm_management_guard_held" || s.name == "arm_helper_management_guard_held") && len(v.SamplesNS) < 4096 {
		v.SamplesNS = append(v.SamplesNS, uint64(elapsed))
	}
	times[s.name] = v
	mu.Unlock()
}
func Count(name string, n uint64) { mu.Lock(); counters[name] += n; mu.Unlock() }
func Row(name string, raw [][]byte) {
	var n uint64
	for _, b := range raw {
		n += uint64(len(b))
	}
	Count(name+"_rows", 1)
	Count(name+"_value_bytes", n)
}

// Wrap exactly the actual SSH pipe endpoints (or authority stdio), never
// an internal replay buffer. Count n even when the underlying call also
// reports an error; incomplete exchanges need not balance at both ends.
type transportReader struct{ io.ReadCloser }

func (r transportReader) Read(p []byte) (int, error) {
	n, e := r.ReadCloser.Read(p)
	if n > 0 {
		Count("transport_read_bytes", uint64(n))
	}
	return n, e
}

type transportWriter struct{ io.WriteCloser }

func (w transportWriter) Write(p []byte) (int, error) {
	n, e := w.WriteCloser.Write(p)
	if n > 0 {
		Count("transport_write_bytes", uint64(n))
	}
	return n, e
}
func TransportReader(r io.ReadCloser) io.ReadCloser   { return transportReader{r} }
func TransportWriter(w io.WriteCloser) io.WriteCloser { return transportWriter{w} }
func Finish(code int) {
	label := "client"
	if len(os.Args) > 1 && (os.Args[1] == "serve" || os.Args[1] == "serve-management") {
		label = "authority"
	}
	FinishRole(label, code)
}

func FinishRole(label string, code int) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	var usage syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
	mu.Lock()
	defer mu.Unlock()
	record := map[string]any{"schema": "dot-e4-metrics/2", "role": label, "exit": code, "pid": os.Getpid(), "wall_ns": time.Since(started).Nanoseconds(), "cpu_user_seconds": float64(usage.Utime.Sec) + float64(usage.Utime.Usec)/1e6, "cpu_system_seconds": float64(usage.Stime.Sec) + float64(usage.Stime.Usec)/1e6, "max_rss_native": usage.Maxrss, "rss_unit": "KiB on Linux; bytes on Darwin", "goos": runtime.GOOS, "allocated_bytes": m.TotalAlloc, "allocations": m.Mallocs, "gc_count": m.NumGC, "gc_pause_ns": m.PauseTotalNs, "spans": times, "counters": counters}
	b, err := json.Marshal(record)
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(directory, fmt.Sprintf("%d-%d.json", os.Getpid(), started.UnixNano())), b, 0600)
}
