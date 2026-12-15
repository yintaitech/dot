//go:build e4measure

package e4metrics

import (
	"encoding/json"
	"fmt"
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
	Calls       uint64 `json:"calls"`
	Nanoseconds uint64 `json:"nanoseconds"`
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
func Frame(dir string, kind byte, size int) {
	Count(dir+"_frames", 1)
	Count(dir+"_framed_bytes", uint64(size)+5)
	if kind == 4 {
		Count(dir+"_byte_payload", uint64(size))
	} else {
		Count(dir+"_control_payload", uint64(size))
	}
}
func Finish(code int) {
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	var usage syscall.Rusage
	_ = syscall.Getrusage(syscall.RUSAGE_SELF, &usage)
	label := "client"
	if len(os.Args) > 1 && os.Args[1] == "serve" {
		label = "authority"
	}
	mu.Lock()
	defer mu.Unlock()
	record := map[string]any{"schema": "dot-e4-metrics/1", "role": label, "exit": code, "pid": os.Getpid(), "wall_ns": time.Since(started).Nanoseconds(), "cpu_user_seconds": float64(usage.Utime.Sec) + float64(usage.Utime.Usec)/1e6, "cpu_system_seconds": float64(usage.Stime.Sec) + float64(usage.Stime.Usec)/1e6, "max_rss_native": usage.Maxrss, "rss_unit": "KiB on Linux; bytes on Darwin", "goos": runtime.GOOS, "allocated_bytes": m.TotalAlloc, "allocations": m.Mallocs, "gc_count": m.NumGC, "gc_pause_ns": m.PauseTotalNs, "spans": times, "counters": counters}
	b, err := json.Marshal(record)
	if err != nil {
		return
	}
	_ = os.WriteFile(filepath.Join(directory, fmt.Sprintf("%d-%d.json", os.Getpid(), started.UnixNano())), b, 0600)
}
