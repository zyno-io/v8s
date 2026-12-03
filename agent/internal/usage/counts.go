package usage

import (
	"github.com/zyno-io/v8s/agent/internal/ingest"
	"github.com/zyno-io/v8s/agent/internal/store"
)

// Counts is the number of pods on each node of one cluster, indexed by node store handle. It is the metrics-free
// sibling of Snap: computed from the local pod store (CountPods), joined to the node rows by the view engine at sort
// and encode time. It is immutable once built.
type Counts struct {
	Store *store.Store // the node store the handles belong to
	Slots []CountSlot  // indexed by node store handle
}

// CountSlot is one node's pod count.
type CountSlot struct {
	Gen uint32 // store handle generation: a reused handle never inherits a count
	Ver uint32 // seq when N last changed (>= VerBase; 0 = no slot)
	N   uint32 // pods bound to the node that have not finished
}

// Lookup returns the slot of handle h, or nil unless h is in range, the generation matches and the slot is live.
func (c *Counts) Lookup(h, gen uint32) *CountSlot {
	if c == nil || int(h) >= len(c.Slots) {
		return nil
	}
	sl := &c.Slots[h]
	if sl.Ver == 0 || sl.Gen != gen {
		return nil
	}
	return sl
}

var noNode = ingest.Intern("")

// CountPods fills by with the number of pods per node name (interned, so hashing is by pointer): pods bound to a
// node that have not finished, the rule of ScanCapacity and kubectl describe node. by is cleared first.
func CountPods(pods *store.Store, by map[ingest.Str]uint32) {
	clear(by)
	pods.Scan(func(r *ingest.Row) bool {
		if r.Terminal() {
			return true
		}
		if n := r.Node(); n != noNode {
			by[n]++
		}
		return true
	})
}

// BuildCounts joins by to the items of the node store st (a snapshot of it). Slots that keep the values of prev's
// slot (prev built from the same store) inherit its Ver. It returns nil, without allocating or calling next, when
// nothing changed (no slot differs and no node disappeared); otherwise next is called once and stamps every changed
// slot.
func BuildCounts(st *store.Store, items []store.Item, by map[ingest.Str]uint32, prev *Counts, next func() uint32) *Counts {
	var p []CountSlot
	if prev != nil && prev.Store == st {
		p = prev.Slots
		// the common poll: compare without building anything
		prevLive, kept := 0, 0
		for i := range p {
			if p[i].Ver != 0 {
				prevLive++
			}
		}
		for i := range items {
			it := &items[i]
			if int(it.H) < len(p) {
				if o := &p[it.H]; o.Ver != 0 && o.Gen == it.Gen && o.N == by[ingest.Intern(it.Row.Name())] {
					kept++
				}
			}
		}
		if kept == len(items) && kept == prevLive {
			return nil
		}
	}
	cs := &Counts{Store: st, Slots: make([]CountSlot, maxHandle(items))}
	for i := range items {
		it := &items[i]
		sl := &cs.Slots[it.H]
		sl.Gen = it.Gen
		sl.N = by[ingest.Intern(it.Row.Name())]
		if int(it.H) < len(p) {
			if o := &p[it.H]; o.Ver != 0 && o.Gen == sl.Gen && o.N == sl.N {
				sl.Ver = o.Ver
			}
		}
	}
	seq := next()
	for i := range items {
		if sl := &cs.Slots[items[i].H]; sl.Ver == 0 {
			sl.Ver = seq
		}
	}
	return cs
}
