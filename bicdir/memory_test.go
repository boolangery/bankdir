package bicdir

import (
	"runtime"
	"testing"
	"time"
)

// BenchmarkLoad builds the directory from the embedded data and reports what stays on the
// heap: retained-B and retained-objects, and gc-ns, the time of a garbage collection with
// the directory loaded. The directory is pointer-free so that collections don't scan it.
func BenchmarkLoad(b *testing.B) {
	b.ReportAllocs()
	var d *directory
	for i := 0; i < b.N; i++ {
		d = nil
		b.StopTimer()
		heap0, objs0 := retainedHeap()
		b.StartTimer()
		var err error
		if d, err = loadDirectory(raw); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		heap1, objs1 := retainedHeap()
		b.ReportMetric(float64(heap1-heap0), "retained-B")
		b.ReportMetric(float64(objs1-objs0), "retained-objects")
		b.StartTimer()
	}
	b.StopTimer()
	start := time.Now()
	for i := 0; i < 10; i++ {
		runtime.GC()
	}
	b.ReportMetric(float64(time.Since(start).Nanoseconds()/10), "gc-ns")
	runtime.KeepAlive(d)
}

func retainedHeap() (bytes, objects uint64) {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc, m.HeapObjects
}

func BenchmarkLookup(b *testing.B) {
	Lookup("BNPAFRPPXXX")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, ok := Lookup("BNPAFRPPXXX"); !ok {
			b.Fatal("not found")
		}
	}
}
