package view

import (
	"fmt"
	"strings"
	"testing"

	"github.com/zyno-io/v8s/agent/internal/ingest"
	"github.com/zyno-io/v8s/agent/internal/problems"
	"github.com/zyno-io/v8s/agent/internal/store"
	"github.com/zyno-io/v8s/agent/pkg/protocol"
)

func TestKindNamed(t *testing.T) {
	for _, c := range []struct {
		kind, text string
		want       bool
	}{
		{"Pod", "pod", true},
		{"Pod", "pods", true},
		{"POD", "pod", true},
		{"Ingress", "ingresses", true},
		{"Ingress", "ingress", true},
		{"NetworkPolicy", "networkpolicies", true},
		{"NetworkPolicy", "networkpolicy", true},
		{"Endpoints", "endpoints", true},
		{"Deployment", "deployments", true},
		{"HelmRelease", "helmreleases", true},
		{"PodMonitor", "pod", false},
		{"Pod", "po", false},
		{"Pod", "podmonitors", false},
		{"Deployment", "deploy", false},
		{"Pod", "podx", false},
		{"Pod", "podss", false},
		{"Policy", "policiez", false},
		{"Pod", "", false},
		{"", "pod", false},
	} {
		if got := kindNamed(c.kind, c.text); got != c.want {
			t.Errorf("kindNamed(%q, %q) = %v, want %v", c.kind, c.text, got, c.want)
		}
	}
}

func TestKindTier(t *testing.T) {
	for _, c := range []struct {
		kind, text string
		want       int
	}{
		{"Pod", "pod", kindExact},
		{"Pod", "pods", kindExact},
		{"Pod", "p", kindPrefix},
		{"Pod", "po", kindPrefix},
		{"PodMonitor", "pod", kindPrefix},
		{"PodMonitor", "podm", kindPrefix},
		{"PodMonitor", "pods", kindNone},
		{"Deployment", "deploy", kindPrefix},
		{"Pod", "od", kindNone},
		{"Pod", "", kindNone},
		{"", "p", kindNone},
	} {
		if got := kindTier(c.kind, c.text); got != c.want {
			t.Errorf("kindTier(%q, %q) = %d, want %d", c.kind, c.text, got, c.want)
		}
	}
}

func problemRow(name, kind, ns string, rank int64) *ingest.Row {
	r := ingest.NewRow("uid-"+name, name, "1", ns, 0, false, 13)
	r.PutS("warning")
	r.PutN(rank)
	r.PutS("x.class")
	r.PutS("fam")
	r.PutS(kind)
	r.PutS("title")
	r.PutS("msg")
	r.PutN(1)
	r.PutN(1)
	r.PutN(1)
	r.PutS("src")
	r.PutS("false")
	r.PutS("id-" + name)
	return r
}

func problemsEngine(t *testing.T, rows ...*ingest.Row) *Engine {
	t.Helper()
	e := newEngine()
	st := store.New()
	for _, r := range rows {
		_ = st.Add(r)
	}
	e.AttachKind("c1", problems.GVR, st)
	return e
}

func problemNames(t *testing.T, e *Engine, q protocol.ViewQuery) string {
	t.Helper()
	q.GVR = problems.GVR
	sub, err := e.Subscribe(q, 1, win(0, 100))
	if err != nil {
		t.Fatal(err)
	}
	defer sub.Close()
	p := sub.Prepare()
	if p == nil {
		return ""
	}
	var out []string
	for _, r := range p.Rows {
		out = append(out, r.Row.Name())
	}
	return strings.Join(out, ",")
}

func TestKindMatchOverProblems(t *testing.T) {
	e := problemsEngine(t,
		problemRow("podinfo", "Deployment", "a", 1), // name match
		problemRow("web-1", "Pod", "a", 2),          // kind match, no "pod" in the name
		problemRow("podmonitors.x.io", "CustomResourceDefinition", "b", 1),
		problemRow("db-1", "Pod", "b", 3),
		problemRow("unrelated", "Node", "b", 1),
		problemRow("prom-0", "PodMonitor", "b", 1), // kind prefix of "pod"
	)
	base := []protocol.Sort{{Col: "severityRank"}, {Col: "name"}}
	with := append([]protocol.Sort{{Col: "kindMatch"}}, base...)

	if got := problemNames(t, e, protocol.ViewQuery{Text: "pod", Sort: base}); got != "podinfo,podmonitors.x.io,prom-0,web-1,db-1" {
		t.Fatalf("text filter: %s", got)
	}
	if got := problemNames(t, e, protocol.ViewQuery{Text: "pod", Sort: with}); got != "web-1,db-1,prom-0,podinfo,podmonitors.x.io" {
		t.Fatalf("kindMatch first: %s", got)
	}
	if got := problemNames(t, e, protocol.ViewQuery{Text: "Pods", Sort: with}); got != "web-1,db-1" {
		t.Fatalf("plural: %s", got)
	}
	// a partial kind still matches: "p" lists every Pod and PodMonitor problem (tied, so by severity) before name matches
	if got := problemNames(t, e, protocol.ViewQuery{Text: "p", Sort: with}); got != "prom-0,web-1,db-1,podinfo,podmonitors.x.io" {
		t.Fatalf("prefix: %s", got)
	}
	if got := problemNames(t, e, protocol.ViewQuery{Text: "pod", Sort: []protocol.Sort{{Col: "kindMatch", Desc: true}, {Col: "severityRank"}, {Col: "name"}}}); got != "podinfo,podmonitors.x.io,prom-0,web-1,db-1" {
		t.Fatalf("desc: %s", got)
	}
	// group key first keeps groups contiguous: namespace a, then b, kindMatch within each
	grouped := []protocol.Sort{{Col: "namespace"}, {Col: "kindMatch"}, {Col: "severityRank"}, {Col: "name"}}
	if got := problemNames(t, e, protocol.ViewQuery{Text: "pod", Sort: grouped}); got != "web-1,podinfo,db-1,prom-0,podmonitors.x.io" {
		t.Fatalf("grouped: %s", got)
	}
	// empty text: the key is a no-op, same order and same view as without it
	if a, b := problemNames(t, e, protocol.ViewQuery{Sort: with}), problemNames(t, e, protocol.ViewQuery{Sort: base}); a != b {
		t.Fatalf("empty text: %s vs %s", a, b)
	}
	n1, _ := Normalize(protocol.ViewQuery{GVR: problems.GVR, Sort: with})
	n2, _ := Normalize(protocol.ViewQuery{GVR: problems.GVR, Sort: base})
	if n1.Key != n2.Key {
		t.Fatalf("keys differ: %s vs %s", n1.Key, n2.Key)
	}
}

func TestKindMatchRejectedWithoutKindCol(t *testing.T) {
	_, err := Normalize(protocol.ViewQuery{GVR: PodsGVR, Text: "pod", Sort: []protocol.Sort{{Col: "kindMatch"}}})
	if err == nil {
		t.Fatal("kindMatch accepted on pods")
	}
}

// BenchmarkProblemsKindMatch10k: build and sort a 10k-problem view filtered by text "pod" and ranked by kindMatch.
func BenchmarkProblemsKindMatch10k(b *testing.B) {
	kinds := []string{"Pod", "Deployment", "ReplicaSet", "Node", "CustomResourceDefinition"}
	st := store.New()
	for i := 0; i < 10000; i++ {
		_ = st.Add(problemRow(fmt.Sprintf("svc-%d-pod%d", i%400, i), kinds[i%len(kinds)], fmt.Sprint("ns-", i%37), int64(i%4)))
	}
	q := protocol.ViewQuery{GVR: problems.GVR, Text: "pod", Sort: []protocol.Sort{{Col: "kindMatch"}, {Col: "severityRank"}, {Col: "name"}}}
	b.ReportAllocs()
	for b.Loop() {
		e := newEngine()
		e.AttachKind("c1", problems.GVR, st)
		sub, err := e.Subscribe(q, 1, win(0, 50))
		if err != nil {
			b.Fatal(err)
		}
		sub.Close()
	}
}
