package view

import "github.com/zyno-io/v8s/agent/internal/usage"

// cntSlot returns the pod-count slot of an entry, nil when the view holds no counts for its cluster (every kind
// but nodes) or the handle no longer matches. Callers hold e.mu.
func (v *View) cntSlot(en *entry) *usage.CountSlot {
	if int(en.cl) >= len(v.cnt) {
		return nil
	}
	return v.cnt[en.cl].Lookup(en.h, en.gen)
}

// setCnt swaps the view's counts of one cluster (nil clears). Callers hold e.mu and, for a view sorted by a count
// column, re-sort afterwards in the same critical section (invariant 2).
func (v *View) setCnt(cl uint16, c *usage.Counts) {
	if c == nil && int(cl) >= len(v.cnt) {
		return
	}
	for int(cl) >= len(v.cnt) {
		v.cnt = append(v.cnt, nil)
	}
	v.cnt[cl] = c
}

// SetCounts publishes the per-node pod counts of (cluster, gvr); nil clears them. It is ignored unless the pair is
// attached and c was built from the attached store (invariant 1). Views sorted by a count column are re-sorted in
// the same critical section as the swap (invariant 2); every subscription of the kind is marked dirty, because
// counts are encoded with or without the usage flag.
func (e *Engine) SetCounts(cluster, gvr string, c *usage.Counts) {
	e.mu.Lock()
	cl, ok1 := e.idx[cluster]
	gv, ok2 := e.gvrs[gvr]
	var rec *srcRec
	if ok1 && ok2 {
		rec = e.srcs[srcKey{cl, gv}]
	}
	if rec == nil || !rec.attached || (c != nil && c.Store != rec.st) || rec.cnt == c {
		e.mu.Unlock()
		return
	}
	rec.cnt = c
	for _, v := range e.views {
		if v.gv != gv {
			continue
		}
		v.setCnt(cl, c)
		if v.cntSort {
			v.sort(v.entries)
		}
		v.markDirty()
	}
	e.mu.Unlock()
	e.notify()
}
