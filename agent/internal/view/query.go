// Package view is the view engine: materialized, sorted, filtered handle lists per normalized
// query, maintained incrementally from the stores' change feeds, plus per-subscription windowing,
// wire ids and patch diffing.
package view

import (
	"cmp"
	"fmt"
	"slices"
	"strconv"
	"strings"

	"github.com/zyno-io/v8s/agent/internal/ingest"
	"github.com/zyno-io/v8s/agent/internal/ipx"
	"github.com/zyno-io/v8s/agent/pkg/protocol"
)

const PodsGVR = ingest.PodsGVR

// BadQueryError is returned for queries the engine cannot serve (maps to bad_request).
type BadQueryError struct{ Msg string }

func (e *BadQueryError) Error() string { return e.Msg }

func bad(format string, a ...any) error { return &BadQueryError{fmt.Sprintf(format, a...)} }

type sortKey struct {
	col  string
	desc bool
}

type filterSpec struct {
	col      string
	c        *ingest.Col
	op       string
	vals     []string // sorted
	toneMask uint8    // for statusTone
}

// Norm is a normalized, canonical form of a ViewQuery.
type Norm struct {
	Key        string
	GVR        string
	Mod        *ingest.Module
	Clusters   []string
	Namespaces []string
	Text       string // lower-cased
	filters    []filterSpec
	sort       []sortKey
	nsSet      map[string]struct{}
	kindIdx    int        // cell index of the module's KindCol, -1 when it has none
	ip         *ipx.Query // Text read as an IP query on a kind with IPs (derived from Text, so not part of Key)
}

func filterValues(v any) ([]string, error) {
	switch v := v.(type) {
	case string:
		return []string{v}, nil
	case []string:
		return slices.Clone(v), nil
	case []any:
		var vals []string
		for _, x := range v {
			s, err := filterValues(x)
			if err != nil || len(s) != 1 {
				return nil, bad("filter value must be strings")
			}
			vals = append(vals, s[0])
		}
		return vals, nil
	case int8, int16, int32, int64, uint8, uint16, uint32, uint64, int:
		return []string{fmt.Sprint(v)}, nil
	}
	return nil, bad("filter value must be a string or string[]")
}

// Normalize validates q and produces its canonical form; equal queries yield equal Keys.
func Normalize(q protocol.ViewQuery) (*Norm, error) {
	if q.Involved != nil {
		return nil, bad("involved queries are resolved by the agent")
	}
	gvr := q.GVR
	if gvr == "" {
		gvr = PodsGVR
	}
	mod := ingest.Lookup(gvr)
	if mod == nil {
		return nil, bad("unsupported gvr %q", q.GVR)
	}
	n := &Norm{GVR: gvr, Mod: mod, Text: strings.ToLower(strings.TrimSpace(q.Text)), kindIdx: -1}
	if mod.KindCol != "" {
		if c := mod.Col(mod.KindCol); c != nil && c.Src == ingest.SrcCell {
			n.kindIdx = c.Idx
		}
	}
	if n.Text != "" && mod.IPs {
		if iq, ok := ipx.Parse(n.Text); ok {
			n.ip = iq
		}
	}
	n.Clusters = sortedUnique(q.Clusters)
	n.Namespaces = sortedUnique(q.Namespaces)
	if len(n.Namespaces) > 0 {
		n.nsSet = make(map[string]struct{}, len(n.Namespaces))
		for _, ns := range n.Namespaces {
			n.nsSet[ns] = struct{}{}
		}
	}
	for _, f := range q.Filters {
		col := mod.Col(f.Col)
		if col == nil || !col.Filterable {
			return nil, bad("cannot filter on %q", f.Col)
		}
		vals, err := filterValues(f.Value)
		if err != nil {
			return nil, err
		}
		switch f.Op {
		case "eq", "in", "contains":
		default:
			return nil, bad("unknown filter op %q", f.Op)
		}
		if f.Op == "contains" && col.Src == ingest.SrcTone {
			return nil, bad("contains not supported on %q", f.Col)
		}
		fs := filterSpec{col: f.Col, c: col, op: f.Op, vals: sortedUnique(vals)}
		if col.Src == ingest.SrcTone {
			for _, v := range fs.vals {
				t, err := strconv.Atoi(v)
				if err != nil || t < 0 || t > 7 {
					return nil, bad("invalid tone %q", v)
				}
				fs.toneMask |= 1 << uint(t)
			}
		}
		if f.Op == "contains" {
			for i := range fs.vals {
				fs.vals[i] = strings.ToLower(fs.vals[i])
			}
		}
		n.filters = append(n.filters, fs)
	}
	slices.SortFunc(n.filters, func(a, b filterSpec) int {
		return cmp.Or(cmp.Compare(a.col, b.col), cmp.Compare(a.op, b.op), slices.Compare(a.vals, b.vals))
	})
	for _, s := range q.Sort {
		if s.Col == "kindMatch" {
			if n.kindIdx < 0 {
				return nil, bad("cannot sort on %q", s.Col)
			}
			if n.Text == "" {
				continue // nothing to rank by: a no-op, kept out of the Key so the view is shared
			}
		} else if c := mod.Col(s.Col); (c == nil || !c.Sortable) && s.Col != "statusTone" {
			return nil, bad("cannot sort on %q", s.Col)
		}
		n.sort = append(n.sort, sortKey{s.Col, s.Desc})
	}
	if len(n.sort) == 0 {
		for _, s := range mod.DefaultSort {
			n.sort = append(n.sort, sortKey{s.Col, s.Desc})
		}
	}
	if len(n.sort) == 0 {
		n.sort = []sortKey{{col: "statusTone"}, {col: "name"}}
	}
	var b strings.Builder
	fmt.Fprintf(&b, "g=%s|c=%q|n=%q|t=%q|f=", n.GVR, n.Clusters, n.Namespaces, n.Text)
	for _, f := range n.filters {
		fmt.Fprintf(&b, "%s:%s:%q;", f.col, f.op, f.vals)
	}
	b.WriteString("|s=")
	for _, s := range n.sort {
		fmt.Fprintf(&b, "%s:%t;", s.col, s.desc)
	}
	n.Key = b.String()
	return n, nil
}

func sortedUnique(in []string) []string {
	if len(in) == 0 {
		return nil
	}
	out := slices.Clone(in)
	slices.Sort(out)
	return slices.Compact(out)
}

// containsFold reports whether s contains lowerSub (already lower-case), ASCII case-insensitively
// without allocating.
func containsFold(s, lowerSub string) bool {
	n := len(lowerSub)
	if n == 0 {
		return true
	}
	for i := 0; i+n <= len(s); i++ {
		j := 0
		for ; j < n; j++ {
			c := s[i+j]
			if 'A' <= c && c <= 'Z' {
				c += 'a' - 'A'
			}
			if c != lowerSub[j] {
				break
			}
		}
		if j == n {
			return true
		}
	}
	return false
}

// Kind tiers of a text search over a kind-bearing module (lower ranks first).
const (
	kindExact  = 0 // the text names the kind: Pod for "pod" or "pods"
	kindPrefix = 1 // the kind starts with the text: Pod and PodMonitor for "p"
	kindNone   = 2
)

// kindTier ranks how lowerText (already lower-case) matches kind, without allocating.
func kindTier(kind, lowerText string) int {
	if kindNamed(kind, lowerText) {
		return kindExact
	}
	if t := len(lowerText); t > 0 && t < len(kind) && strings.EqualFold(kind[:t], lowerText) {
		return kindPrefix
	}
	return kindNone
}

// kindNamed reports whether lowerText (already lower-case) names kind: the kind itself or a regular plural
// (Pod: pod, pods; Ingress: ingresses; NetworkPolicy: networkpolicies), ASCII case-insensitively, without allocating.
func kindNamed(kind, lowerText string) bool {
	k, t := len(kind), len(lowerText)
	if k == 0 || t < k {
		return false
	}
	switch t - k {
	case 0:
		return strings.EqualFold(kind, lowerText)
	case 1: // kind + "s"
		return lowerText[k] == 's' && strings.EqualFold(kind, lowerText[:k])
	case 2:
		if lowerText[k] == 'e' && lowerText[k+1] == 's' && strings.EqualFold(kind, lowerText[:k]) {
			return true
		}
		last := kind[k-1]
		return (last == 'y' || last == 'Y') && lowerText[k-1:] == "ies" && strings.EqualFold(kind[:k-1], lowerText[:k-1])
	}
	return false
}
