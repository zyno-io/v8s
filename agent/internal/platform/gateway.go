package platform

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/zyno-io/v8s/agent/internal/ingest"
	"github.com/zyno-io/v8s/agent/internal/ipx"
	"github.com/zyno-io/v8s/agent/internal/problems"
	"k8s.io/apimachinery/pkg/runtime"
)

// Gateway API kinds (group gateway.networking.k8s.io), version-less keys.
const (
	GRHTTPRoutes = "gateway.networking.k8s.io/httproutes"
	GRGRPCRoutes = "gateway.networking.k8s.io/grpcroutes"
	GRGateways   = "gateway.networking.k8s.io/gateways"
)

// RouteIssue is a route parent condition that is False (Accepted or ResolvedRefs).
type RouteIssue struct {
	Parent, Type, Reason, Message string
	Since                         int64
}

// RouteBackend is a Service a route sends traffic to.
type RouteBackend struct{ NS, Name string }

// RouteFacts lists the failing parent conditions of a route and the Services it routes to (nil when all
// parents are fine and it has no Service backend).
type RouteFacts struct {
	Issues   []RouteIssue
	Backends []RouteBackend
}

// GatewayFacts: Accepted and Programmed conditions of a Gateway.
type GatewayFacts struct{ Accepted, Programmed bool }

// maxCellItems caps the items shown in a joined list cell; the rest is summarized as " +N".
const maxCellItems = 8

// joinCell joins items with ", ", showing at most maxCellItems followed by " +N" for the remainder.
func joinCell(items []string) string {
	switch len(items) {
	case 0:
		return ""
	case 1:
		return items[0]
	}
	extra := 0
	if len(items) > maxCellItems {
		extra = len(items) - maxCellItems
		items = items[:maxCellItems]
	}
	var b strings.Builder
	for i, it := range items {
		if i > 0 {
			b.WriteString(", ")
		}
		b.WriteString(it)
	}
	if extra > 0 {
		b.WriteString(" +")
		b.WriteString(strconv.Itoa(extra))
	}
	return b.String()
}

func addUnique(items []string, s string) []string {
	if slices.Contains(items, s) {
		return items
	}
	return append(items, s)
}

// routeDoc is the part of an HTTPRoute or GRPCRoute the projection reads (the two kinds share their shape).
type routeDoc struct {
	meta
	Spec struct {
		Hostnames  []string `json:"hostnames"`
		ParentRefs []struct {
			Group       *string `json:"group"`
			Kind        *string `json:"kind"`
			Namespace   string  `json:"namespace"`
			Name        string  `json:"name"`
			SectionName string  `json:"sectionName"`
		} `json:"parentRefs"`
		Rules []struct {
			Matches []struct {
				Path *struct {
					Type  string `json:"type"`
					Value string `json:"value"`
				} `json:"path"`
				// A string ("GET") in an HTTPRoute, an object {type, service, method} in a GRPCRoute: read lazily so
				// neither shape fails the decode (one undecodable item fails the whole list).
				Method json.RawMessage `json:"method"`
			} `json:"matches"`
			BackendRefs []struct {
				Group     *string `json:"group"`
				Kind      *string `json:"kind"`
				Namespace string  `json:"namespace"`
				Name      string  `json:"name"`
				Port      int64   `json:"port"`
			} `json:"backendRefs"`
		} `json:"rules"`
	} `json:"spec"`
	Status struct {
		Parents []struct {
			ParentRef struct {
				Namespace string `json:"namespace"`
				Name      string `json:"name"`
			} `json:"parentRef"`
			Conditions []condition `json:"conditions"`
		} `json:"parents"`
	} `json:"status"`
}

func (w *routeDoc) hostnames() string {
	if len(w.Spec.Hostnames) == 0 {
		return "*"
	}
	return joinCell(w.Spec.Hostnames)
}

// gateways lists the parentRefs: name, ns/name for another namespace, /sectionName when set, Kind/name for non-Gateways.
func (w *routeDoc) gateways() string {
	var items []string
	for _, p := range w.Spec.ParentRefs {
		if p.Name == "" {
			continue
		}
		s := p.Name
		if p.Namespace != "" && p.Namespace != w.Metadata.Namespace {
			s = p.Namespace + "/" + s
		}
		if p.Kind != nil && *p.Kind != "" && *p.Kind != "Gateway" {
			s = *p.Kind + "/" + s
		}
		if p.SectionName != "" {
			s += "/" + p.SectionName
		}
		items = addUnique(items, s)
	}
	return joinCell(items)
}

// backends lists the backendRefs: Services as name:port, others as Kind/name.
func (w *routeDoc) backends() string {
	var items []string
	for _, ru := range w.Spec.Rules {
		for _, b := range ru.BackendRefs {
			if b.Name == "" {
				continue
			}
			var s string
			switch {
			case b.Kind != nil && *b.Kind != "" && *b.Kind != "Service":
				s = *b.Kind + "/" + b.Name
			case b.Group != nil && *b.Group != "":
				s = *b.Group + "/" + b.Name
			default:
				s = b.Name
				if b.Namespace != "" && b.Namespace != w.Metadata.Namespace {
					s = b.Namespace + "/" + s
				}
				if b.Port != 0 {
					s += ":" + strconv.FormatInt(b.Port, 10)
				}
			}
			items = addUnique(items, s)
		}
	}
	return joinCell(items)
}

// paths lists the HTTP path matches: prefix as is, "=" exact, "~" regex; no match or no path means "/".
func (w *routeDoc) paths() string {
	var items []string
	for _, ru := range w.Spec.Rules {
		if len(ru.Matches) == 0 {
			items = addUnique(items, "/")
		}
		for _, m := range ru.Matches {
			if m.Path == nil {
				items = addUnique(items, "/")
				continue
			}
			v := m.Path.Value
			if v == "" {
				v = "/"
			}
			switch m.Path.Type {
			case "Exact":
				v = "=" + v
			case "RegularExpression":
				v = "~" + v
			}
			items = addUnique(items, v)
		}
	}
	return joinCell(items)
}

// methods lists the gRPC method matches as service/method (* for an unset part, "~" prefix for regex).
func (w *routeDoc) methods() string {
	var items []string
	for _, ru := range w.Spec.Rules {
		if len(ru.Matches) == 0 {
			items = addUnique(items, "*")
		}
		for _, m := range ru.Matches {
			var gm struct {
				Type    string `json:"type"`
				Service string `json:"service"`
				Method  string `json:"method"`
			}
			if len(m.Method) == 0 || json.Unmarshal(m.Method, &gm) != nil || (gm.Service == "" && gm.Method == "") {
				items = addUnique(items, "*")
				continue
			}
			svc, meth := gm.Service, gm.Method
			if svc == "" {
				svc = "*"
			}
			if meth == "" {
				meth = "*"
			}
			s := svc + "/" + meth
			if gm.Type == "RegularExpression" {
				s = "~" + s
			}
			items = addUnique(items, s)
		}
	}
	return joinCell(items)
}

// facts derives the RouteFacts (failing parent conditions, Service backends) and the Status cell.
func (w *routeDoc) facts() (f *RouteFacts, status string, tone uint8) {
	f = &RouteFacts{}
	for _, ru := range w.Spec.Rules {
		for _, b := range ru.BackendRefs {
			// group "" and kind Service are the defaults; other kinds (ServiceImport, custom backends) are not Services.
			if b.Name == "" || (b.Group != nil && *b.Group != "") || (b.Kind != nil && *b.Kind != "Service") {
				continue
			}
			be := RouteBackend{NS: b.Namespace, Name: b.Name}
			if be.NS == "" {
				be.NS = w.Metadata.Namespace
			}
			if !slices.Contains(f.Backends, be) {
				f.Backends = append(f.Backends, be)
			}
		}
	}
	for _, p := range w.Status.Parents {
		for i := range p.Conditions {
			c := &p.Conditions[i]
			if (c.Type == "Accepted" || c.Type == "ResolvedRefs") && c.Status == "False" {
				name := p.ParentRef.Name
				if p.ParentRef.Namespace != "" {
					name = p.ParentRef.Namespace + "/" + name
				}
				cf := c.fact()
				f.Issues = append(f.Issues, RouteIssue{Parent: name, Type: c.Type, Reason: c.Reason, Message: cf.Message, Since: cf.Since})
			}
		}
	}
	status, tone = "Accepted", ingest.ToneSuccess
	if len(f.Issues) > 0 {
		status, tone = f.Issues[0].Type+"=False", ingest.ToneDanger
	}
	return f, status, tone
}

func (w *routeDoc) finish(r *ingest.Row) runtime.Object {
	f, status, tone := w.facts()
	r.SetTone(tone)
	if len(f.Issues) > 0 || len(f.Backends) > 0 {
		r.SetFacts(f)
	}
	r.PutS(status)
	return w.obj(r)
}

func decodeHTTPRoute(raw []byte) (runtime.Object, error) {
	var w routeDoc
	if err := decodeInto(raw, &w); err != nil {
		return nil, err
	}
	r := w.newRow(5)
	r.PutS(w.hostnames())
	r.PutS(w.paths())
	r.PutS(w.gateways())
	r.PutS(w.backends())
	return w.finish(r), nil
}

func decodeGRPCRoute(raw []byte) (runtime.Object, error) {
	var w routeDoc
	if err := decodeInto(raw, &w); err != nil {
		return nil, err
	}
	r := w.newRow(5)
	r.PutS(w.hostnames())
	r.PutS(w.methods())
	r.PutS(w.gateways())
	r.PutS(w.backends())
	return w.finish(r), nil
}

func decodeGateway(raw []byte) (runtime.Object, error) {
	var w struct {
		meta
		Spec struct {
			GatewayClassName string           `json:"gatewayClassName"`
			Addresses        []gatewayAddress `json:"addresses"`
			Listeners        []struct {
				Protocol string `json:"protocol"`
				Port     int64  `json:"port"`
				Hostname string `json:"hostname"`
			} `json:"listeners"`
		} `json:"spec"`
		Status struct {
			Conditions []condition      `json:"conditions"`
			Addresses  []gatewayAddress `json:"addresses"`
			Listeners  []struct {
				AttachedRoutes int64 `json:"attachedRoutes"`
			} `json:"listeners"`
		} `json:"status"`
	}
	if err := decodeInto(raw, &w); err != nil {
		return nil, err
	}
	f := &GatewayFacts{Accepted: findCond(w.Status.Conditions, "Accepted").Status == "True", Programmed: findCond(w.Status.Conditions, "Programmed").Status == "True"}
	r := w.newRow(5)
	r.PutS(w.Spec.GatewayClassName)
	listeners := make([]string, 0, len(w.Spec.Listeners))
	for _, l := range w.Spec.Listeners {
		s := l.Protocol + ":" + strconv.FormatInt(l.Port, 10)
		if l.Hostname != "" {
			s += " " + l.Hostname
		}
		listeners = append(listeners, s)
	}
	r.PutS(joinCell(listeners))
	addrs := make([]string, 0, len(w.Status.Addresses))
	for _, a := range w.Status.Addresses {
		if a.Value != "" {
			addrs = append(addrs, a.Value)
		}
	}
	r.PutS(joinCell(addrs))
	var attached int64
	for _, l := range w.Status.Listeners {
		attached += l.AttachedRoutes
	}
	r.PutN(attached)
	st, tone := "Programmed", ingest.ToneSuccess
	switch {
	case !f.Accepted:
		st, tone = "NotAccepted", ingest.ToneDanger
	case !f.Programmed:
		st, tone = "NotProgrammed", ingest.ToneWarning
	}
	r.PutS(st)
	r.SetTone(tone)
	r.SetFacts(f)
	var b ipx.Builder
	for _, a := range w.Status.Addresses {
		a.add(&b, FGatewayStatus)
	}
	for _, a := range w.Spec.Addresses {
		a.add(&b, FGatewaySpec)
	}
	r.SetIPs(b.Set())
	return w.obj(r), nil
}

// gatewayAddress is a Gateway API address; only IPAddress entries (type "" or "IPAddress") are indexed.
type gatewayAddress struct {
	Type  string `json:"type"`
	Value string `json:"value"`
}

func (a gatewayAddress) add(b *ipx.Builder, f ipx.Field) {
	if a.Type == "" || a.Type == "IPAddress" {
		b.Addr(a.Value, f)
	}
}

// IP fields of Gateways.
var (
	FGatewayStatus = ipx.RegisterField("status.addresses", "Gateway address", false)
	FGatewaySpec   = ipx.RegisterField("spec.addresses", "Requested address", false)
)

func evalRoute(c *problems.Ctx, k problems.Key, r *ingest.Row) []problems.Draft {
	f, _ := r.Facts().(*RouteFacts)
	if f == nil || len(f.Issues) == 0 {
		return nil
	}
	sub := c.SubjectOf(k.GR, r)
	var parts []string
	var since int64
	for _, is := range f.Issues {
		parts = append(parts, fmt.Sprintf("%s=False for %s: %s %s", is.Type, is.Parent, is.Reason, is.Message))
		if since == 0 || (is.Since != 0 && is.Since < since) {
			since = is.Since
		}
	}
	return []problems.Draft{{Subject: sub, Title: fmt.Sprintf("%s %s is not accepted", sub.Kind, sub.Name), Message: strings.Join(parts, "; "),
		Since: firstNZ(since, r.CreatedMs()), Grace: time.Minute, Count: len(f.Issues)}}
}

func init() {
	routeCols := func(mid ingest.Col) []ingest.Col {
		return []ingest.Col{ingest.ColStr("hostnames", "Hostnames", 220), mid, ingest.ColStr("gateways", "Gateways", 160), ingest.ColStr("backends", "Backends", 200),
			ingest.ColDict("status", "Status", 160), ingest.ColTone(), ingest.ColAge()}
	}
	register(kind{group: "gateway.networking.k8s.io", resource: "httproutes", kind: "HTTPRoute", versions: []string{"v1", "v1beta1"}, namespaced: true, cols: routeCols(ingest.ColStr("paths", "Paths", 220)), decode: decodeHTTPRoute})
	register(kind{group: "gateway.networking.k8s.io", resource: "grpcroutes", kind: "GRPCRoute", versions: []string{"v1", "v1alpha2"}, namespaced: true, cols: routeCols(ingest.ColStr("methods", "Methods", 220)), decode: decodeGRPCRoute})
	register(kind{group: "gateway.networking.k8s.io", resource: "gateways", kind: "Gateway", versions: []string{"v1", "v1beta1"}, namespaced: true,
		cols: []ingest.Col{ingest.ColDict("class", "Class", 120), ingest.ColStr("listeners", "Listeners", 260), ingest.ColStr("addresses", "Addresses", 160),
			ingest.ColInt("routes", "Routes", 70), ingest.ColDict("status", "Status", 140), ingest.ColTone(), ingest.ColAge()}, ips: true, order: 55, decode: decodeGateway})
	problems.Register(&problems.Detector{Class: "gateway.route-unaccepted", Family: problems.FamNetwork, Default: true, Severity: problems.SevError,
		Title: "Gateway API routes not accepted", Inputs: []string{GRHTTPRoutes, GRGRPCRoutes}, Evaluate: evalRoute})
}
