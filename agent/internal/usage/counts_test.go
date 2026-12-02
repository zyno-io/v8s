package usage

import (
	"fmt"
	"testing"

	"github.com/zyno-io/v8s/agent/internal/ingest"
	"github.com/zyno-io/v8s/agent/internal/store"
	corev1 "k8s.io/api/core/v1"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
)

func seqFrom(start uint32, calls *int) func() uint32 {
	n := start
	return func() uint32 {
		*calls++
		n++
		return n
	}
}

func TestCountPods(t *testing.T) {
	del := &corev1.Pod{ObjectMeta: metav1.ObjectMeta{Name: "p-d", Namespace: "ns", UID: "d", ResourceVersion: "1"}}
	del.Spec.NodeName = "n1"
	del.DeletionTimestamp = &metav1.Time{}
	pods, _ := fill(t,
		capPod("a", "n1", corev1.PodRunning, "", "", "", ""),
		capPod("b", "n1", corev1.PodPending, "", "", "", ""),
		capPod("c", "n2", corev1.PodRunning, "", "", "", ""),
		capPod("s", "n2", corev1.PodSucceeded, "", "", "", ""),
		capPod("f", "n2", corev1.PodFailed, "", "", "", ""),
		capPod("u", "", corev1.PodPending, "", "", "", ""),
		ingest.Project(del), // terminating: still counted
	)
	by := map[ingest.Str]uint32{ingest.Intern("stale"): 9}
	CountPods(pods, by)
	if len(by) != 2 || by[ingest.Intern("n1")] != 3 || by[ingest.Intern("n2")] != 1 {
		t.Fatalf("by = %v", by)
	}
}

func TestBuildCounts(t *testing.T) {
	nodes, items := fill(t, capNode("n1", "4", "8Gi"), capNode("n2", "4", "8Gi"))
	n1, n2 := ingest.Intern("n1"), ingest.Intern("n2")
	calls := 0
	next := seqFrom(VerBase, &calls)

	c1 := BuildCounts(nodes, items, map[ingest.Str]uint32{n1: 3, n2: 1}, nil, next)
	if c1 == nil || calls != 1 || c1.Store != nodes {
		t.Fatalf("first = %v calls=%d", c1, calls)
	}
	for _, it := range items {
		if sl := c1.Lookup(it.H, it.Gen); sl == nil || sl.Ver != VerBase+1 {
			t.Fatalf("slot = %+v", sl)
		}
	}
	// unchanged: nil, next not called
	if c := BuildCounts(nodes, items, map[ingest.Str]uint32{n1: 3, n2: 1}, c1, next); c != nil || calls != 1 {
		t.Fatalf("unchanged = %v calls=%d", c, calls)
	}
	// one node changes: only its slot gets the new seq
	c2 := BuildCounts(nodes, items, map[ingest.Str]uint32{n1: 4, n2: 1}, c1, next)
	if c2 == nil || calls != 2 {
		t.Fatalf("changed = %v calls=%d", c2, calls)
	}
	for _, it := range items {
		sl := c2.Lookup(it.H, it.Gen)
		want := VerBase + 1
		if it.Row.Name() == "n1" {
			want = VerBase + 2
			if sl.N != 4 {
				t.Errorf("n1 count = %d", sl.N)
			}
		}
		if sl.Ver != want {
			t.Errorf("%s ver = %d, want %d", it.Row.Name(), sl.Ver, want)
		}
	}
	// a node with no pods is a count of 0, not a missing slot
	c3 := BuildCounts(nodes, items, map[ingest.Str]uint32{n1: 4}, c2, next)
	if c3 == nil {
		t.Fatal("n2 going to 0 must be a change")
	}
	for _, it := range items {
		if it.Row.Name() == "n2" {
			if sl := c3.Lookup(it.H, it.Gen); sl == nil || sl.N != 0 {
				t.Fatalf("n2 = %+v", sl)
			}
		}
	}
	// node removed: a change even though every remaining slot is identical
	var rest []store.Item
	for _, it := range items {
		if it.Row.Name() == "n1" {
			rest = append(rest, it)
		}
	}
	before := calls
	if c := BuildCounts(nodes, rest, map[ingest.Str]uint32{n1: 4}, c3, next); c == nil || calls != before+1 {
		t.Fatalf("removal = %v calls=%d", c, calls)
	}
	// node added
	if c := BuildCounts(nodes, items, map[ingest.Str]uint32{n1: 4}, BuildCounts(nodes, rest, map[ingest.Str]uint32{n1: 4}, nil, next), next); c == nil {
		t.Fatal("added node must be a change")
	}
	// an unchanged rebuild allocates nothing
	by := map[ingest.Str]uint32{n1: 4}
	if a := testing.AllocsPerRun(20, func() { BuildCounts(nodes, items, by, c3, next) }); a != 0 {
		t.Errorf("unchanged rebuild allocs = %v, want 0", a)
	}
	// prev from another store is not inherited
	other, oitems := fill(t, capNode("n1", "4", "8Gi"), capNode("n2", "4", "8Gi"))
	cp := BuildCounts(other, oitems, map[ingest.Str]uint32{n1: 3, n2: 1}, c1, next)
	if cp == nil || cp.Store != other {
		t.Fatal("prev of another store must not suppress the build")
	}
	for _, it := range oitems {
		if sl := cp.Lookup(it.H, it.Gen); sl == nil || sl.Ver == VerBase+1 {
			t.Fatalf("inherited across stores: %+v", sl)
		}
	}
}

func TestCountsLookup(t *testing.T) {
	var nilc *Counts
	if nilc.Lookup(0, 0) != nil {
		t.Fatal("nil Counts")
	}
	c := &Counts{Slots: []CountSlot{{Gen: 2, Ver: VerBase, N: 1}, {Gen: 1}}}
	if c.Lookup(0, 2) == nil {
		t.Fatal("live slot")
	}
	if c.Lookup(0, 1) != nil {
		t.Fatal("generation mismatch")
	}
	if c.Lookup(1, 1) != nil {
		t.Fatal("no-slot (Ver 0)")
	}
	if c.Lookup(5, 1) != nil {
		t.Fatal("out of range")
	}
}

// BenchmarkCountPods50k5k is the per-rescan cost of the node pod counts: 50k pods on 5k nodes.
func BenchmarkCountPods50k5k(b *testing.B) {
	nodes := store.New()
	var nl []interface{}
	for i := 0; i < 5000; i++ {
		nl = append(nl, capNode(fmt.Sprintf("node-%d", i), "16", "64Gi"))
	}
	_ = nodes.Replace(nl, "1")
	pods := store.New()
	var pl []interface{}
	for i := 0; i < 50000; i++ {
		pl = append(pl, capPod(fmt.Sprint("p", i), fmt.Sprintf("node-%d", i%5000), corev1.PodRunning, "", "", "", ""))
	}
	_ = pods.Replace(pl, "1")
	by := map[ingest.Str]uint32{}
	var buf []store.Item
	var prev *Counts
	seq := VerBase
	next := func() uint32 { seq++; return seq }
	b.ReportAllocs()
	b.ResetTimer()
	for i := 0; i < b.N; i++ {
		CountPods(pods, by)
		buf = nodes.Snapshot(buf[:0], nil)
		if c := BuildCounts(nodes, buf, by, prev, next); c != nil {
			prev = c
		}
		clear(buf)
	}
	if len(by) != 5000 {
		b.Fatal(len(by))
	}
}

// BenchmarkBuildCounts5k is the join alone over 5k nodes: unchanged (the common poll: no allocation) and with one
// node's count changing every time.
func BenchmarkBuildCounts5k(b *testing.B) {
	nodes := store.New()
	var nl []interface{}
	by := map[ingest.Str]uint32{}
	for i := 0; i < 5000; i++ {
		name := fmt.Sprintf("node-%d", i)
		nl = append(nl, capNode(name, "16", "64Gi"))
		by[ingest.Intern(name)] = 10
	}
	_ = nodes.Replace(nl, "1")
	items := nodes.Snapshot(nil, nil)
	seq := VerBase
	next := func() uint32 { seq++; return seq }
	first := BuildCounts(nodes, items, by, nil, next)
	b.Run("unchanged", func(b *testing.B) {
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			if BuildCounts(nodes, items, by, first, next) != nil {
				b.Fatal("changed")
			}
		}
	})
	b.Run("one-changed", func(b *testing.B) {
		k := ingest.Intern("node-7")
		prev := first
		b.ReportAllocs()
		for i := 0; i < b.N; i++ {
			by[k] = uint32(100 + i)
			prev = BuildCounts(nodes, items, by, prev, next)
		}
	})
}
