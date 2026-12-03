package cluster

import (
	"time"

	"github.com/zyno-io/v8s/agent/internal/ingest"
	"github.com/zyno-io/v8s/agent/internal/store"
	"github.com/zyno-io/v8s/agent/internal/usage"
)

// cntState is the throttled per-node pod count (docs/performance.md): one scan of the pod store at most every
// UsageMinGap, only while a nodes view is open and only when the pod or node store changed. Owned by the usage
// loop goroutine, like capState.
type cntState struct {
	unwanted        time.Time
	at              time.Time // last scan
	podSeq, nodeSeq uint64    // Store.Seq at the last scan
	podSt           *store.Store
	last            *usage.Counts // the published counts (nil: none)
	by              map[ingest.Str]uint32
	buf             []store.Item
}

// stepCounts recomputes the pods-per-node counts while any nodes view wants them. Unlike the usage sources it
// needs no metrics-server. Once nothing wants them for UsageKeep the engine's copy is dropped and the scratch
// memory released.
func (u *usageState) stepCounts(now time.Time, want usageWant) time.Duration {
	r, m, c := u.r, u.r.m, &u.cnt
	if !want.counts {
		if c.last == nil {
			return idleWait
		}
		if c.unwanted.IsZero() {
			c.unwanted = now
		}
		if now.Sub(c.unwanted) >= m.UsageKeep {
			m.eng.SetCounts(r.id, nodesGVR, nil)
			u.mu.Lock()
			*c = cntState{}
			u.mu.Unlock()
			return idleWait
		}
		return max(m.UsageKeep-now.Sub(c.unwanted), time.Millisecond)
	}
	c.unwanted = time.Time{}
	pods, nodes := u.store(ingest.PodsGVR), u.store(nodesGVR)
	if pods == nil || nodes == nil || !pods.Synced() || !nodes.Synced() {
		return m.UsageMinGap // a partial count would mislead
	}
	ps, nq := pods.Seq(), nodes.Seq() // read before the scan: a change during it just triggers another one
	if c.last != nil && c.last.Store == nodes && c.podSt == pods && ps == c.podSeq && nq == c.nodeSeq {
		return m.UsageMinGap
	}
	if c.last != nil && now.Sub(c.at) < m.UsageMinGap {
		return max(m.UsageMinGap-now.Sub(c.at), time.Millisecond)
	}
	if c.by == nil {
		c.by = map[ingest.Str]uint32{}
	}
	usage.CountPods(pods, c.by)
	c.buf = nodes.Snapshot(c.buf[:0], nil)
	res := usage.BuildCounts(nodes, c.buf, c.by, c.last, func() uint32 {
		u.mu.Lock()
		defer u.mu.Unlock()
		u.seq++
		return u.seq
	})
	clear(c.buf)
	c.buf = c.buf[:0]
	u.mu.Lock()
	c.at, c.podSeq, c.nodeSeq, c.podSt = now, ps, nq, pods
	if res != nil {
		c.last = res
	}
	u.mu.Unlock()
	if res != nil {
		m.eng.SetCounts(r.id, nodesGVR, res)
	}
	return m.UsageMinGap
}
