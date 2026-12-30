package seal

import (
	"testing"
	"testing/synctest"
	"time"
)

// What is over its time is overwritten and dropped without another read.
func TestMemoryForgets(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		m := newMemory(5 * time.Minute)
		a, b := memoryID([]byte("a"), Ref{}), memoryID([]byte("b"), Ref{})
		m.put(a, []byte("small-a"))
		kept := m.keys[a].small
		time.Sleep(3 * time.Minute)
		m.put(b, []byte("small-b"))
		time.Sleep(2*time.Minute + time.Second)
		synctest.Wait()
		if _, ok := m.get(a); ok || len(m.keys) != 1 || string(kept) != string(make([]byte, 7)) {
			t.Fatalf("a stays: %q", kept)
		}
		got, ok := m.get(b)
		if !ok || string(got) != "small-b" {
			t.Fatalf("b is gone")
		}
		clear(got) // the caller's copy
		if again, _ := m.get(b); string(again) != "small-b" {
			t.Fatal("a caller changed the memory")
		}
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if len(m.keys) != 0 || m.sweep != nil {
			t.Fatal("b stays")
		}
	})
}
