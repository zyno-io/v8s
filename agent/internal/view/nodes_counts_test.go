package view

import (
	"slices"
	"testing"

	"github.com/zyno-io/v8s/agent/internal/ingest"
	"github.com/zyno-io/v8s/agent/internal/store"
	"github.com/zyno-io/v8s/agent/internal/usage"
	"github.com/zyno-io/v8s/agent/pkg/protocol"
	corev1 "k8s.io/api/core/v1"
	"k8s.io/apimachinery/pkg/api/resource"
	metav1 "k8s.io/apimachinery/pkg/apis/meta/v1"
	"k8s.io/apimachinery/pkg/types"
)

// cnodeWithPods is a node with allocatable pods = maxPods.
func cnodeWithPods(name string, maxPods string) *ingest.Row {
	n := &corev1.Node{ObjectMeta: metav1.ObjectMeta{Name: name, UID: types.UID("u-" + name), ResourceVersion: "1"},
		Status: corev1.NodeStatus{Allocatable: corev1.ResourceList{corev1.ResourcePods: resource.MustParse(maxPods)}}}
	return ingest.Lookup("v1/nodes").ProjectObj(n)
}

// countsFor builds counts for the whole store; nodes missing from by count 0. Versions come from *seq.
func countsFor(st *store.Store, seq *uint32, prev *usage.Counts, by map[string]uint32) *usage.Counts {
	m := map[ingest.Str]uint32{}
	for k, v := range by {
		m[ingest.Intern(k)] = v
	}
	return usage.BuildCounts(st, st.Snapshot(nil, nil), m, prev, func() uint32 { *seq++; return *seq })
}

func TestNodePodCountSortAndEncode(t *testing.T) {
	e := newEngine()
	// d has no slot (counts built before it joined the store)
	st := attachKind(e, "c1", "v1/nodes", unode("a", "4", "8Gi"), unode("b", "4", "8Gi"), unode("c", "4", "8Gi"))
	seq := usage.VerBase
	cn := countsFor(st, &seq, nil, map[string]uint32{"a": 5, "b": 20, "c": 0})
	e.SetCounts("c1", "v1/nodes", cn)
	_ = st.Add(cnodeWithPods("d", "110"))
	e.Pump()

	order := func(desc bool) []string {
		sub, err := e.Subscribe(protocol.ViewQuery{GVR: "v1/nodes", Sort: []protocol.Sort{{Col: "pods", Desc: desc}}}, 1, win(0, 10))
		if err != nil {
			t.Fatal(err)
		}
		defer sub.Close()
		return entryNames(sub.v)
	}
	if got, want := order(false), []string{"c", "a", "b", "d"}; !slices.Equal(got, want) {
		t.Errorf("asc = %v, want %v", got, want)
	}
	if got, want := order(true), []string{"b", "a", "c", "d"}; !slices.Equal(got, want) {
		t.Errorf("desc = %v, want %v", got, want)
	}

	// Encoding without the usage flag: pods is the count (nil without a slot, never 0), podsAlloc the allocatable.
	mod := ingest.Lookup("v1/nodes")
	sub, _ := e.Subscribe(protocol.ViewQuery{GVR: "v1/nodes", Sort: []protocol.Sort{{Col: "name"}}}, 1, win(0, 10))
	defer sub.Close()
	rows := pendByName(sub.Prepare())
	if a := encoded(t, mod, rows["a"]); num(a["pods"]) != 5 {
		t.Errorf("a = %v", a)
	}
	if c := encoded(t, mod, rows["c"]); c["pods"] == nil || num(c["pods"]) != 0 {
		t.Errorf("a counted node with no pods encodes 0: %v", c)
	}
	d := encoded(t, mod, rows["d"])
	if d["pods"] != nil || num(d["podsAlloc"]) != 110 {
		t.Errorf("d (not counted yet) = %v", d)
	}
}

func TestSetCountsResendsOnlyChangedRowAndKeepsSort(t *testing.T) {
	e := newEngine()
	st := attachKind(e, "c1", "v1/nodes", unode("a", "4", "8Gi"), unode("b", "4", "8Gi"), unode("c", "4", "8Gi"))
	seq := usage.VerBase
	by := map[string]uint32{"a": 1, "b": 2, "c": 3}
	cn := countsFor(st, &seq, nil, by)
	e.SetCounts("c1", "v1/nodes", cn)
	sub, _ := e.Subscribe(protocol.ViewQuery{GVR: "v1/nodes", Sort: []protocol.Sort{{Col: "pods", Desc: true}}}, 1, win(0, 10))
	defer sub.Close()
	p := sub.Prepare()
	if len(p.Rows) != 3 {
		t.Fatalf("first prepare = %d rows", len(p.Rows))
	}
	commit(p)
	if p := sub.Prepare(); p != nil {
		t.Fatalf("nothing changed, got %v", p)
	}

	by["a"] = 9
	e.SetCounts("c1", "v1/nodes", countsFor(st, &seq, cn, by))
	p = sub.Prepare()
	if p == nil || len(p.Rows) != 1 || p.Rows[0].Row.Name() != "a" {
		t.Fatalf("changed count must re-send exactly that row: %+v", p)
	}
	if got, want := entryNames(sub.v), []string{"a", "c", "b"}; !slices.Equal(got, want) {
		t.Errorf("re-sorted = %v, want %v", got, want)
	}
	commit(p)

	// a row update after the re-sort finds its entry and keeps the order, without duplicates
	upd := unode("c", "4", "8Gi")
	_ = st.Update(upd)
	e.Pump()
	if got, want := entryNames(sub.v), []string{"a", "c", "b"}; !slices.Equal(got, want) {
		t.Errorf("after row update = %v, want %v", got, want)
	}
}

func TestSetCountsIgnoresOtherStoreAndDetachClears(t *testing.T) {
	e := newEngine()
	st := attachKind(e, "c1", "v1/nodes", unode("a", "4", "8Gi"))
	other := store.New()
	_ = other.Add(unode("a", "4", "8Gi"))
	seq := usage.VerBase
	e.SetCounts("c1", "v1/nodes", countsFor(other, &seq, nil, map[string]uint32{"a": 7}))
	sub, _ := e.Subscribe(protocol.ViewQuery{GVR: "v1/nodes"}, 1, win(0, 10))
	defer sub.Close()
	if a := encoded(t, ingest.Lookup("v1/nodes"), pendByName(sub.Prepare())["a"]); a["pods"] != nil {
		t.Fatalf("a snapshot of another store applied: %v", a)
	}
	e.SetCounts("c1", "v1/nodes", countsFor(st, &seq, nil, map[string]uint32{"a": 7}))
	p := sub.Prepare()
	if p == nil || num(encoded(t, ingest.Lookup("v1/nodes"), pendByName(p)["a"])["pods"]) != 7 {
		t.Fatalf("counts not applied: %+v", p)
	}
	commit(p)
	e.Detach("c1")
	if len(sub.v.cnt) > 0 && sub.v.cnt[0] != nil {
		t.Error("detach must clear the counts")
	}
	e.AttachKind("c1", "v1/nodes", st)
	if a := encoded(t, ingest.Lookup("v1/nodes"), pendByName(sub.Prepare())["a"]); a["pods"] != nil {
		t.Errorf("counts survived a detach: %v", a)
	}
}
