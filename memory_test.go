package bankdir

import (
	"runtime"
	"testing"
	"time"
)

// retainedHeap returns the live heap after a collection, and the number of live objects.
func retainedHeap() (bytes, objects uint64) {
	runtime.GC()
	var m runtime.MemStats
	runtime.ReadMemStats(&m)
	return m.HeapAlloc, m.HeapObjects
}

// BenchmarkRegistryLoad loads every embedded registry and reports what stays on the heap:
// retained-B and retained-objects, and gc-ns, the time of a garbage collection with the
// registry loaded. The registry is pointer-free so that collections don't scan it.
func BenchmarkRegistryLoad(b *testing.B) {
	b.ReportAllocs()
	var r *registry
	for i := 0; i < b.N; i++ {
		r = nil
		b.StopTimer()
		heap0, objs0 := retainedHeap()
		b.StartTimer()
		r = newRegistry(defaultRegistry.fsys)
		if err := r.verify(); err != nil {
			b.Fatal(err)
		}
		b.StopTimer()
		heap1, objs1 := retainedHeap()
		b.ReportMetric(float64(heap1-heap0), "retained-B")
		b.ReportMetric(float64(objs1-objs0), "retained-objects")
		b.StartTimer()
	}
	b.StopTimer()
	b.ReportMetric(float64(gcTime(10).Nanoseconds()), "gc-ns")
	runtime.KeepAlive(r)
}

func BenchmarkBanksByCode(b *testing.B) {
	BanksByCode("DE", "37040044")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(BanksByCode("DE", "37040044")) == 0 {
			b.Fatal("not found")
		}
	}
}

func BenchmarkBanksByBIC(b *testing.B) {
	BanksByBIC("COBADEFFXXX")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(BanksByBIC("COBADEFFXXX")) == 0 {
			b.Fatal("not found")
		}
	}
}

func BenchmarkIBANBankName(b *testing.B) {
	iban := MustParseIBAN("DE89370400440532013000")
	iban.BankName()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if iban.BankName() == "" {
			b.Fatal("not found")
		}
	}
}

func BenchmarkSEPASchemes(b *testing.B) {
	bic := MustParseBIC("COBADEFF")
	bic.SEPASchemes()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if len(bic.SEPASchemes()) == 0 {
			b.Fatal("not found")
		}
	}
}

// gcTime returns the mean time of n garbage collections.
func gcTime(n int) time.Duration {
	start := time.Now()
	for i := 0; i < n; i++ {
		runtime.GC()
	}
	return time.Since(start) / time.Duration(n)
}

func BenchmarkValidateIBAN(b *testing.B) {
	MustParseIBAN("DE89370400440532013000")
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		if _, err := ParseIBAN("DE89 3704 0044 0532 0130 00"); err != nil {
			b.Fatal(err)
		}
	}
}

func BenchmarkSEPAReachability(b *testing.B) {
	bic := MustParseBIC("COBADEFF")
	bic.SEPAReachability()
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		bic.SEPAReachability()
	}
}
