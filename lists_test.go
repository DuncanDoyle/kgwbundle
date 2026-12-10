package kgwbundle

import (
	"encoding/json"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"
)

func n(v int) *int     { return &v }
func yes(v bool) *bool { return &v }

var (
	t0 = time.Date(2026, 12, 10, 10, 0, 0, 0, time.UTC)
	t1 = t0.Add(time.Second)
	w  = Observed{Start: t0, End: t1}
)

// success is a list outcome with the success fields set.
func success(id, group, version, resource, kind string, domain ListDomain, ns string, shape ListShape, status ListStatus, listed, written, members int) ListOutcome {
	return ListOutcome{ID: id, Group: group, Version: version, Resource: resource, Kind: kind, Domain: domain, Namespace: ns,
		Shape: shape, Status: status, Pages: n(1), BodyReceived: yes(true), Listed: n(listed), Written: n(written),
		Members: n(members), Observed: w}
}

func pod(ns, name, uid string) string {
	return "  - apiVersion: v1\n    kind: Pod\n    metadata:\n      name: " + name + "\n      namespace: " + ns + "\n      uid: " + uid + "\n"
}

func route(ns, uid string) string {
	return "apiVersion: gateway.networking.k8s.io/v1\nkind: HTTPRoute\nmetadata:\n  name: r\n  namespace: " + ns + "\n  uid: " + uid + "\n"
}

const (
	podsPath   = "workloads/default/pods.yaml"
	emptyPods  = "workloads/empty/pods.yaml"
	routeA     = "resources/gateway.networking.k8s.io/HTTPRoute/a/r.yaml"
	routeB     = "resources/gateway.networking.k8s.io/HTTPRoute/b/r.yaml"
	eventsPath = "workloads/default/events.yaml"
	nsA        = "workloads/a/namespace.yaml"
	nsB        = "workloads/b/namespace.yaml"
	getPath    = "install/default/kgateway.yaml"
)

// listFixture is a manifest with one outcome per case of §14.3 and the
// members its items place.
func listFixture() (Manifest, map[string]string) {
	files := map[string]string{
		podsPath:   "apiVersion: v1\nkind: List\nmetadata: {}\nitems:\n" + pod("default", "p", "u1") + pod("default", "q", "u2"),
		emptyPods:  "apiVersion: v1\nkind: List\nmetadata: {}\nitems: []\n",
		routeA:     route("a", "r1"),
		routeB:     route("b", "r2"), // the same name in another namespace
		eventsPath: "apiVersion: v1\nkind: List\nmetadata: {}\nitems:\n  - apiVersion: v1\n    kind: Event\n    metadata:\n      name: e\n      namespace: default\n      uid: e1\n",
		nsA:        "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: a\n",
		nsB:        "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: b\n  labels:\n    team: x\n",
		CRDsPath:   `{"crds":[{"name":"httproutes.gateway.networking.k8s.io","servedVersions":["v1"]}]}`,
		getPath:    "kind: Deployment\n",
		CheckPath:  `{"kind":"Check"}`,
	}
	events := success("l5", "", "v1", "events", "Event", DomainNamespace, "default", ShapeObject, ListFiltered, 3, 1, 1)
	events.Filters, events.Excluded = []ListFilter{FilterSince}, []ListExclusion{{Namespace: "default", Reason: "window", Count: 2}}
	routes := success("l2", "gateway.networking.k8s.io", "v1", "httproutes", "HTTPRoute", DomainAllNamespaces, "", ShapeObject, ListComplete, 2, 2, 2)
	routes.Filters, routes.ListKind = []ListFilter{FilterKeep}, "HTTPRouteList"
	emptyRoutes := success("l4", "gateway.networking.k8s.io", "v1", "httproutes", "HTTPRoute", DomainNamespace, "default", ShapeObject, ListComplete, 0, 0, 0)
	emptyRoutes.ListKind = "HTTPRouteList"
	crds := success("l7", crdGroup, "v1", crdResource, "CustomResourceDefinition", DomainCluster, "", ShapeProjection, ListFiltered, 5, 1, 1)
	crds.Filters, crds.Excluded = []ListFilter{FilterGatewayAPICRDs}, []ListExclusion{{Reason: "filter", Count: 4}}
	m := Manifest{
		FormatVersion: 1, Finalization: "complete", Guarantees: []string{GuaranteeLists},
		Lists: []ListOutcome{
			success("l1", "", "v1", "pods", "Pod", DomainNamespace, "default", ShapeObject, ListComplete, 2, 2, 1),
			routes,
			success("l3", "", "v1", "pods", "Pod", DomainNamespace, "empty", ShapeObject, ListComplete, 0, 0, 1),
			emptyRoutes,
			events,
			success("l6", "", "v1", "namespaces", "Namespace", DomainCluster, "", ShapeProjection, ListComplete, 2, 2, 2),
			crds,
			{ID: "l8", Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gatewayclasses", Kind: "GatewayClass",
				Domain: DomainCluster, Shape: ShapeObject, Status: ListDenied, Reason: ListReasonNoBody, Pages: n(0), BodyReceived: yes(false)},
			{ID: "l9", Group: "gateway.networking.k8s.io", Version: "v1", Resource: "gatewayclasses", Kind: "GatewayClass",
				Domain: DomainCluster, Shape: ShapeObject, Status: ListFailed, Reason: ListReasonInFlight, Pages: n(0), BodyReceived: yes(false)},
		},
		Items: []Item{{Path: "resources", Status: ItemDenied, List: "l8"}, {Path: "install/_cluster", Status: ItemFailed, List: "l9"}},
	}
	lists := map[string]string{podsPath: "l1", routeA: "l2", routeB: "l2", emptyPods: "l3", eventsPath: "l5", nsA: "l6", nsB: "l6", CRDsPath: "l7"}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		ct := ContentObject
		if strings.HasSuffix(p, ".json") {
			ct = ContentJSON
		}
		it := Item{Path: p, Size: int64(len(files[p])), ContentType: ct, Status: ItemOK, List: lists[p]}
		if p == getPath {
			it.Observed = w
		}
		m.Items = append(m.Items, it)
	}
	return m, files
}

// readManifest reads an archive with item as its raw manifest item and files
// as its members.
func readManifest(t *testing.T, item []byte, files map[string]string) *Bundle {
	t.Helper()
	env := `{"schemaVersion":"kgwctl.kgateway.dev/v1alpha1","kind":"BundleManifest","item":` + string(item) + `}`
	entries := []entry{file(ManifestFile, []byte(env))}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		entries = append(entries, file(p, []byte(files[p])))
	}
	return mustRead(t, tgz(t, entries...))
}

// mutated returns m as raw JSON after edit changed its generic form.
func mutated(t *testing.T, m Manifest, edit func(item map[string]any)) []byte {
	t.Helper()
	raw, err := json.Marshal(m)
	if err != nil {
		t.Fatal(err)
	}
	var g map[string]any
	if err := json.Unmarshal(raw, &g); err != nil {
		t.Fatal(err)
	}
	if edit != nil {
		edit(g)
	}
	out, err := json.Marshal(g)
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// outcome returns the generic form of the outcome with id.
func outcome(g map[string]any, id string) map[string]any {
	for _, o := range g["lists"].([]any) {
		if o := o.(map[string]any); o["id"] == id {
			return o
		}
	}
	panic("no outcome " + id)
}

// item returns the generic form of the first item at path.
func item(g map[string]any, path string) map[string]any {
	for _, it := range g["items"].([]any) {
		if it := it.(map[string]any); it["path"] == path {
			return it
		}
	}
	panic("no item " + path)
}

func membershipOf(b *Bundle, path string) ListMembership {
	rs := b.Records(path)
	if len(rs) == 0 {
		return ""
	}
	return rs[0].Membership
}

// TestLists reads a bundle with one outcome per case of §14.3: what each
// proves, its members and fallback, record membership and read windows.
func TestLists(t *testing.T) {
	m, files := listFixture()
	b := readManifest(t, mutated(t, m, nil), files)
	lists, known := b.Lists()
	if !known || len(lists) != 9 {
		t.Fatalf("lists = %d, known %v", len(lists), known)
	}
	for id, want := range map[string]Reason{
		"l1": "", "l2": "", "l3": "", "l5": "", "l6": "", "l7": "",
		// An empty HTTPRouteList proves nothing; an empty pods list (l3) does.
		"l4": ReasonListEmpty,
		"l8": ReasonListStatus, "l9": ReasonListStatus, "lx": ReasonListUnknown,
	} {
		if _, got := b.ProveList(id); got != want {
			t.Errorf("ProveList(%s) = %q, want %q", id, got, want)
		}
	}
	if l, _ := b.List("l2"); !slices.Equal(l.Members, []string{routeA, routeB}) || l.Fallback {
		t.Errorf("l2 = %+v", l)
	}
	if l, _ := b.List("l4"); len(l.Members) != 0 {
		t.Errorf("l4 members = %v", l.Members)
	}
	// Only the no-body denial with zero pages allows a fallback read.
	if l8, _ := b.List("l8"); !l8.Fallback {
		t.Error("l8 allows no fallback")
	}
	if l9, _ := b.List("l9"); l9.Fallback {
		t.Error("in-flight l9 allows a fallback")
	}
	// Fallback needs the linking error record: one cut by bounding allows none.
	cut := readManifest(t, mutated(t, m, func(g map[string]any) {
		g["items"] = slices.DeleteFunc(g["items"].([]any), func(it any) bool { return it.(map[string]any)["path"] == "resources" })
		g["itemsOmitted"] = 1
	}), files)
	if l8, ok := cut.List("l8"); !ok || l8.Fallback {
		t.Errorf("l8 without its error record: %+v %v", l8, ok)
	}
	for p, want := range map[string]ListMembership{
		podsPath: MembershipList, "resources": MembershipList, getPath: MembershipIndependent, CheckPath: MembershipUnknown,
	} {
		if got := membershipOf(b, p); got != want {
			t.Errorf("membership(%s) = %q, want %q", p, got, want)
		}
	}
	for p, want := range map[string]bool{podsPath: true, getPath: true, CheckPath: false, "resources": false} {
		got, ok := b.ReadWindow(p)
		if ok != want || ok && got != w {
			t.Errorf("ReadWindow(%s) = %+v %v, want %v", p, got, ok, want)
		}
	}
}

// TestEmptyListProvable pins the built-in identities that can prove an
// empty domain, matched on group, version, resource and domain.
func TestEmptyListProvable(t *testing.T) {
	id := func(group, version, resource string, d ListDomain) ListOutcome {
		return ListOutcome{Group: group, Version: version, Resource: resource, Domain: d}
	}
	for _, tc := range []struct {
		o    ListOutcome
		want bool
	}{
		{id("", "v1", "pods", DomainNamespace), true},
		{id("", "v1", "pods", DomainAllNamespaces), true},
		{id("", "v1", "services", DomainNamespace), true},
		{id("", "v1", "events", DomainNamespace), true},
		{id("", "v1", "namespaces", DomainCluster), true},
		{id("apps", "v1", "deployments", DomainNamespace), true},
		{id("discovery.k8s.io", "v1", "endpointslices", DomainAllNamespaces), true},
		{id("", "v1", "pods", DomainCluster), false},
		{id("", "v1", "namespaces", DomainNamespace), false},
		{id("gateway.networking.k8s.io", "v1", "httproutes", DomainNamespace), false},
		{id(crdGroup, "v1", crdResource, DomainCluster), false},
		{id("apps", "v1beta1", "deployments", DomainNamespace), false},
	} {
		if got := EmptyListProvable(tc.o); got != tc.want {
			t.Errorf("%+v: %v, want %v", tc.o, got, tc.want)
		}
	}
}

// TestHostileLists applies the hostile cases of §14.10 to the list fixture.
// Each leaves the manifest readable and makes only its fact unknown.
func TestHostileLists(t *testing.T) {
	m, files := listFixture()
	for _, tc := range []struct {
		name string
		edit func(g map[string]any)
		// invalid are outcomes that must read invalid; the rest stay valid.
		invalid []string
		// unknown are paths whose membership must read unknown.
		unknown []string
		// prove are ProveList reasons that change.
		prove map[string]Reason
		// files replace members of the fixture, at the same size.
		files map[string]string
	}{
		{name: "list ID no outcome has", edit: func(g map[string]any) { item(g, podsPath)["list"] = "lx" },
			unknown: []string{podsPath}, prove: map[string]Reason{"l1": ReasonListMembers}},
		{name: "malformed Item.List", edit: func(g map[string]any) { item(g, podsPath)["list"] = 5 },
			unknown: []string{podsPath}, prove: map[string]Reason{"l1": ReasonListMembers}},
		{name: "empty Item.List", edit: func(g map[string]any) { item(g, getPath)["list"] = "" },
			unknown: []string{getPath}},
		{name: "written plus excluded over listed", edit: func(g map[string]any) { outcome(g, "l5")["written"] = 2 },
			invalid: []string{"l5"}, unknown: []string{eventsPath}},
		{name: "excluded over listed", edit: func(g map[string]any) {
			outcome(g, "l5")["excluded"] = []any{map[string]any{"namespace": "default", "reason": "window", "count": 9}}
		}, invalid: []string{"l5"}, unknown: []string{eventsPath}},
		{name: "duplicate ID", edit: func(g map[string]any) { outcome(g, "l6")["id"] = "l1" },
			invalid: []string{"l1", "l6"}, unknown: []string{podsPath, nsA, nsB}},
		{name: "complete with an exclusion", edit: func(g map[string]any) {
			outcome(g, "l2")["excluded"] = []any{map[string]any{"namespace": "a", "reason": "scope", "count": 1}}
			outcome(g, "l2")["listed"] = 3
		}, invalid: []string{"l2"}, unknown: []string{routeA, routeB}},
		{name: "complete with a since filter", edit: func(g map[string]any) { outcome(g, "l1")["filters"] = []any{"since"} },
			invalid: []string{"l1"}, unknown: []string{podsPath}},
		{name: "filtered without exclusion or since", edit: func(g map[string]any) {
			outcome(g, "l7")["filters"] = []any{"gateway-api-crds"}
			delete(outcome(g, "l7"), "excluded")
			outcome(g, "l7")["listed"] = 1
		}, invalid: []string{"l7"}, unknown: []string{CRDsPath}},
		{name: "end before start", edit: func(g map[string]any) {
			outcome(g, "l1")["observed"] = map[string]any{"start": t1, "end": t0}
		}, invalid: []string{"l1"}, unknown: []string{podsPath}},
		{name: "item window end before start", edit: func(g map[string]any) {
			item(g, getPath)["observed"] = map[string]any{"start": t1, "end": t0}
		}, unknown: []string{getPath}},
		{name: "item with a list and its own window", edit: func(g map[string]any) {
			item(g, podsPath)["observed"] = map[string]any{"start": t0, "end": t1}
		}, unknown: []string{podsPath}, prove: map[string]Reason{"l1": ReasonListMembers}},
		{name: "unknown status", edit: func(g map[string]any) { outcome(g, "l1")["status"] = "partial" },
			invalid: []string{"l1"}, unknown: []string{podsPath}},
		{name: "unknown filter", edit: func(g map[string]any) { outcome(g, "l2")["filters"] = []any{"keep", "owner"} },
			invalid: []string{"l2"}, unknown: []string{routeA, routeB}},
		{name: "reason on a complete list", edit: func(g map[string]any) { outcome(g, "l1")["reason"] = "late" },
			invalid: []string{"l1"}, unknown: []string{podsPath}},
		{name: "namespace domain without namespace", edit: func(g map[string]any) { delete(outcome(g, "l1"), "namespace") },
			invalid: []string{"l1"}, unknown: []string{podsPath}},
		{name: "malformed outcome field", edit: func(g map[string]any) { outcome(g, "l1")["pages"] = "one" },
			invalid: []string{"l1"}, unknown: []string{podsPath}},
		{name: "null outcome", edit: func(g map[string]any) { g["lists"] = append(g["lists"].([]any), nil) }},
		{name: "member dropped at placement", edit: func(g map[string]any) {
			it := item(g, routeB)
			it["status"], it["reason"] = "dropped", "duplicate path"
			delete(it, "size")
		}, prove: map[string]Reason{"l2": ReasonListMembers}},
		{name: "member record cut", edit: func(g map[string]any) {
			g["items"] = slices.DeleteFunc(g["items"].([]any), func(it any) bool { return it.(map[string]any)["path"] == emptyPods })
			g["itemsOmitted"] = 1
		}, prove: map[string]Reason{"l3": ReasonListMembers}},
		{name: "fewer written than entries", edit: func(g map[string]any) {
			outcome(g, "l1")["written"], outcome(g, "l1")["listed"] = 1, 1
		}, prove: map[string]Reason{"l1": ReasonListEntries}},
		{name: "pods as cluster", edit: func(g map[string]any) {
			o := outcome(g, "l3")
			o["domain"] = "cluster"
			delete(o, "namespace")
		}, prove: map[string]Reason{"l3": ReasonListEmpty}},
		{name: "wrong kind in a member", edit: func(g map[string]any) { outcome(g, "l1")["kind"] = "Service" },
			prove: map[string]Reason{"l1": ReasonListIdentity}},
		{name: "routes in one namespace", edit: func(g map[string]any) {
			o := outcome(g, "l2")
			o["domain"], o["namespace"] = "namespace", "a"
		}, prove: map[string]Reason{"l2": ReasonListIdentity}},
		{name: "duplicate UID", files: map[string]string{routeB: route("b", "r1")},
			prove: map[string]Reason{"l2": ReasonListIdentity}},
		{name: "missing UID", files: map[string]string{routeB: route("b", "  ")},
			prove: map[string]Reason{"l2": ReasonListIdentity}},
		{name: "namespace file of another namespace", files: map[string]string{nsA: "apiVersion: v1\nkind: Namespace\nmetadata:\n  name: c\n"},
			prove: map[string]Reason{"l6": ReasonListIdentity}},
		{name: "unknown projection", edit: func(g map[string]any) { outcome(g, "l6")["resource"] = "nodes" },
			prove: map[string]Reason{"l6": ReasonListIdentity}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			fs := maps.Clone(files)
			for p, body := range tc.files {
				if len(body) != len(fs[p]) {
					t.Fatalf("%s: size %d, want %d", p, len(body), len(fs[p]))
				}
				fs[p] = body
			}
			b := readManifest(t, mutated(t, m, tc.edit), fs)
			lists, known := b.Lists()
			if !known {
				t.Fatal("lists unknown")
			}
			var valid []string
			for _, l := range lists {
				valid = append(valid, l.Outcome.ID)
			}
			for _, id := range []string{"l1", "l2", "l3", "l4", "l5", "l6", "l7", "l8", "l9"} {
				if slices.Contains(valid, id) == slices.Contains(tc.invalid, id) {
					t.Errorf("%s valid = %v", id, slices.Contains(valid, id))
				}
			}
			for _, p := range tc.unknown {
				if got := membershipOf(b, p); got != MembershipUnknown {
					t.Errorf("membership(%s) = %q", p, got)
				}
				if _, ok := b.ReadWindow(p); ok {
					t.Errorf("ReadWindow(%s) known", p)
				}
			}
			for id, want := range tc.prove {
				if _, got := b.ProveList(id); got != want {
					t.Errorf("ProveList(%s) = %q, want %q", id, got, want)
				}
			}
		})
	}
}

// TestRequiredSuccessFields makes a complete outcome invalid when any of its
// success fields is missing or null.
func TestRequiredSuccessFields(t *testing.T) {
	m, files := listFixture()
	for _, f := range []string{"pages", "bodyReceived", "listed", "written", "members", "observed"} {
		for _, null := range []bool{false, true} {
			b := readManifest(t, mutated(t, m, func(g map[string]any) {
				if null {
					outcome(g, "l1")[f] = nil
				} else {
					delete(outcome(g, "l1"), f)
				}
			}), files)
			if _, ok := b.List("l1"); ok {
				t.Errorf("%s (null %v): l1 valid", f, null)
			}
			if _, ok := b.List("l2"); !ok {
				t.Errorf("%s (null %v): l2 invalid", f, null)
			}
		}
	}
	// Zero pages or bodyReceived false cannot be a success either.
	for f, v := range map[string]any{"pages": 0, "bodyReceived": false} {
		b := readManifest(t, mutated(t, m, func(g map[string]any) { outcome(g, "l1")[f] = v }), files)
		if _, ok := b.List("l1"); ok {
			t.Errorf("%s = %v: l1 valid", f, v)
		}
	}
}

// TestListFactsUnknown makes the list facts unknown as a whole: no
// guarantee, a placeholder manifest, or a malformed lists or listsOmitted
// field. The manifest stays readable.
func TestListFactsUnknown(t *testing.T) {
	m, files := listFixture()
	for name, edit := range map[string]func(g map[string]any){
		"no guarantee":           func(g map[string]any) { delete(g, "guarantees") },
		"malformed guarantees":   func(g map[string]any) { g["guarantees"] = "lists" },
		"lists not an array":     func(g map[string]any) { g["lists"] = "x" },
		"lists null":             func(g map[string]any) { g["lists"] = nil },
		"listsOmitted malformed": func(g map[string]any) { g["listsOmitted"] = "1" },
		"listsOmitted negative":  func(g map[string]any) { g["listsOmitted"] = -1 },
		"placeholder": func(g map[string]any) {
			for k := range g {
				if k != "guarantees" && k != "finalization" && k != "formatVersion" {
					delete(g, k)
				}
			}
			g["truncated"] = true
		},
	} {
		t.Run(name, func(t *testing.T) {
			b := readManifest(t, mutated(t, m, edit), files)
			if lists, known := b.Lists(); known || len(lists) != 0 {
				t.Errorf("lists = %d, known %v", len(lists), known)
			}
			if _, r := b.ProveList("l1"); r != ReasonListUnknown {
				t.Errorf("ProveList = %q", r)
			}
			for _, p := range []string{podsPath, getPath} {
				if got := membershipOf(b, p); got != "" && got != MembershipUnknown {
					t.Errorf("membership(%s) = %q", p, got)
				}
				if _, ok := b.ReadWindow(p); ok {
					t.Errorf("ReadWindow(%s) known", p)
				}
			}
		})
	}
}

// TestCutLists counts cut outcomes and clips the manifest; an item that
// names a cut outcome has unknown membership.
func TestCutLists(t *testing.T) {
	m, files := listFixture()
	b := readManifest(t, mutated(t, m, func(g map[string]any) {
		g["lists"] = slices.DeleteFunc(g["lists"].([]any), func(o any) bool { return o.(map[string]any)["id"] == "l1" })
		g["listsOmitted"] = 1
	}), files)
	if !b.Metadata(ManifestFile).Clipped || b.Omissions().Lists != 1 {
		t.Errorf("metadata %+v, omissions %+v", b.Metadata(ManifestFile), b.Omissions())
	}
	if _, known := b.Lists(); !known || membershipOf(b, podsPath) != MembershipUnknown {
		t.Errorf("known %v, membership %q", known, membershipOf(b, podsPath))
	}
	if _, r := b.ProveList("l2"); r != "" {
		t.Errorf("l2 = %q", r)
	}
}

// TestManifestRoundTrip writes the new fields and reads them back.
func TestManifestRoundTrip(t *testing.T) {
	m, files := listFixture()
	m.Guarantees = append(m.Guarantees, GuaranteeInstallDetection, GuaranteeLabelsMarked)
	m.Scope = foundScope()
	m.Scope.Installs = []Install{{Namespace: "kgateway-system", Deployment: "kgateway", Discovery: DiscoveryScope{Mode: "selectors", Selectors: []string{"env=prod"}, SelectorsClipped: 1}}}
	b := readManifest(t, mutated(t, m, nil), files)
	if got := b.Manifest(); !reflect.DeepEqual(got.Lists, m.Lists) || !reflect.DeepEqual(got.Scope, m.Scope) ||
		!slices.Equal(got.Guarantees, m.Guarantees) || !reflect.DeepEqual(got.Items, m.Items) {
		t.Errorf("round trip differs:\n%+v\n%+v", got.Scope, m.Scope)
	}
	// The added fields are omitted when unset, so an older manifest keeps its bytes.
	raw, err := json.Marshal(Manifest{FormatVersion: 1, Items: []Item{{Path: "a", Status: ItemOK}}, Scope: Scope{Installs: []Install{{Discovery: DiscoveryScope{Mode: "all"}}}}})
	if err != nil {
		t.Fatal(err)
	}
	for _, k := range []string{"guarantees", "lists", "listsOmitted", "list", "observed", "detection", "found", "selectorsClipped"} {
		if strings.Contains(string(raw), `"`+k+`"`) {
			t.Errorf("%s written: %s", k, raw)
		}
	}
}

// foundScope is a scope with complete detection and two found installs.
func foundScope() Scope {
	return Scope{
		Detection: &Detection{Status: DetectionComplete, Rejected: n(0), Observed: w,
			WatchSelectors: []WatchSelector{{Detector: "kgateway", Selector: "app=kgateway"}}},
		Found: []FoundInstall{
			{ID: "kgateway-system/kgateway", Namespace: "kgateway-system", Deployment: "kgateway", UID: "d1", Generation: 2, ObservedGeneration: 2,
				PodSelector: "app=kgateway", Detector: "kgateway", ControllerNames: []string{"kgateway.dev/kgateway"}, Selected: true,
				Discovery: DiscoveryScope{Mode: "all"}, ScopeSource: ScopeFromPod, ScopePod: &PodRef{Name: "kgateway-1", UID: "p1"},
				Pods: []FoundPod{{Name: "kgateway-1", UID: "p1", PodTemplateHash: "abc", Ready: true}}},
			{ID: "custom-id", Namespace: "other", Deployment: "kgateway", UID: "d2", Generation: 1, Discovery: DiscoveryScope{Mode: "unknown"},
				ScopeSource: ScopeFromProvider, ScopeProvider: "downstream"},
		},
	}
}

// TestInstallDetection checks the necessary conditions for ruling out a
// competing install.
func TestInstallDetection(t *testing.T) {
	base := Manifest{FormatVersion: 1, Guarantees: []string{GuaranteeInstallDetection}, Scope: foundScope()}
	for _, tc := range []struct {
		name string
		edit func(g map[string]any)
		want Reason
	}{
		{"complete", nil, ""},
		{"no guarantee", func(g map[string]any) { delete(g, "guarantees") }, ReasonNotGuaranteed},
		{"incomplete", func(g map[string]any) {
			d := g["scope"].(map[string]any)["detection"].(map[string]any)
			d["status"], d["reason"] = "incomplete", "loading"
		}, ReasonDetectionIncomplete},
		{"incomplete without reason", func(g map[string]any) {
			g["scope"].(map[string]any)["detection"].(map[string]any)["status"] = "incomplete"
		}, ReasonDetectionUnknown},
		{"rejected", func(g map[string]any) { g["scope"].(map[string]any)["detection"].(map[string]any)["rejected"] = 1 }, ReasonRejected},
		{"rejected missing", func(g map[string]any) { delete(g["scope"].(map[string]any)["detection"].(map[string]any), "rejected") }, ReasonDetectionUnknown},
		{"incomplete without rejected", func(g map[string]any) {
			d := g["scope"].(map[string]any)["detection"].(map[string]any)
			d["status"], d["reason"] = "incomplete", "failed"
			delete(d, "rejected")
		}, ReasonDetectionIncomplete},
		{"incomplete with negative rejected", func(g map[string]any) {
			d := g["scope"].(map[string]any)["detection"].(map[string]any)
			d["status"], d["reason"], d["rejected"] = "incomplete", "failed", -1
		}, ReasonDetectionUnknown},
		{"pod scope without scopePod", func(g map[string]any) {
			delete(g["scope"].(map[string]any)["found"].([]any)[0].(map[string]any), "scopePod")
		}, ReasonFoundUnknown},
		{"scopePod without uid", func(g map[string]any) {
			delete(g["scope"].(map[string]any)["found"].([]any)[0].(map[string]any)["scopePod"].(map[string]any), "uid")
		}, ReasonFoundUnknown},
		{"scopePod not among the Pods", func(g map[string]any) {
			g["scope"].(map[string]any)["found"].([]any)[0].(map[string]any)["scopePod"].(map[string]any)["uid"] = "other"
		}, ReasonFoundUnknown},
		{"scopePod on a provider scope", func(g map[string]any) {
			g["scope"].(map[string]any)["found"].([]any)[1].(map[string]any)["scopePod"] = map[string]any{"name": "x", "uid": "y"}
		}, ""},
		{"detection malformed", func(g map[string]any) { g["scope"].(map[string]any)["detection"] = "complete" }, ReasonDetectionUnknown},
		{"detection missing", func(g map[string]any) { delete(g["scope"].(map[string]any), "detection") }, ReasonDetectionUnknown},
		{"found cut", func(g map[string]any) { g["scope"].(map[string]any)["foundOmitted"] = 1 }, ReasonFoundUnknown},
		{"found dropped", func(g map[string]any) { delete(g["scope"].(map[string]any), "found") }, ReasonFoundUnknown},
		{"found malformed", func(g map[string]any) { g["scope"].(map[string]any)["found"] = map[string]any{} }, ReasonFoundUnknown},
		{"foundOmitted malformed", func(g map[string]any) { g["scope"].(map[string]any)["foundOmitted"] = "0" }, ReasonFoundUnknown},
		{"found entry without UID", func(g map[string]any) {
			delete(g["scope"].(map[string]any)["found"].([]any)[0].(map[string]any), "uid")
		}, ReasonFoundUnknown},
		{"found entry without id", func(g map[string]any) {
			delete(g["scope"].(map[string]any)["found"].([]any)[1].(map[string]any), "id")
		}, ReasonFoundUnknown},
		{"found entry with an empty id", func(g map[string]any) {
			g["scope"].(map[string]any)["found"].([]any)[0].(map[string]any)["id"] = ""
		}, ReasonFoundUnknown},
		{"two found installs share an id", func(g map[string]any) {
			found := g["scope"].(map[string]any)["found"].([]any)
			found[1].(map[string]any)["id"] = found[0].(map[string]any)["id"]
		}, ReasonFoundAmbiguous},
		{"found id redacted", func(g map[string]any) {
			g["scope"].(map[string]any)["found"].([]any)[1].(map[string]any)["id"] = "sk-" + RedactionMarker
		}, ReasonFoundIDRedacted},
		{"found empty", func(g map[string]any) { g["scope"].(map[string]any)["found"] = []any{} }, ""},
		{"found entry without generation", func(g map[string]any) {
			delete(g["scope"].(map[string]any)["found"].([]any)[1].(map[string]any), "generation")
		}, ReasonFoundUnknown},
		{"found entry with generation 0", func(g map[string]any) {
			g["scope"].(map[string]any)["found"].([]any)[1].(map[string]any)["generation"] = 0
		}, ReasonFoundUnknown},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := readManifest(t, mutated(t, base, tc.edit), nil)
			if _, _, got := b.InstallDetection(); got != tc.want {
				t.Errorf("reason = %q, want %q", got, tc.want)
			}
		})
	}
	b := readManifest(t, mutated(t, base, func(g map[string]any) { g["scope"].(map[string]any)["foundOmitted"] = 2 }), nil)
	if !b.Metadata(ManifestFile).Clipped || b.Omissions().Found != 2 {
		t.Errorf("metadata %+v, omissions %+v", b.Metadata(ManifestFile), b.Omissions())
	}
}

// TestLabelsAndSelectors checks the label guarantee and SelectorsWhole.
func TestLabelsAndSelectors(t *testing.T) {
	if !LabelRewritten("x-[redacted]") || LabelRewritten("prod") {
		t.Error("LabelRewritten")
	}
	in := func(d DiscoveryScope) Manifest {
		return Manifest{FormatVersion: 1, Guarantees: []string{GuaranteeLabelsMarked},
			Scope: Scope{Installs: []Install{{Namespace: "ns", Deployment: "d", Discovery: d}}}}
	}
	sel := func(s ...string) DiscoveryScope { return DiscoveryScope{Mode: "selectors", Selectors: s} }
	for _, tc := range []struct {
		name string
		m    Manifest
		edit func(g map[string]any)
		want bool
	}{
		{"whole", in(sel("env=prod", SelectorMatchAll)), nil, true},
		{"all", in(DiscoveryScope{Mode: "all"}), nil, true},
		{"unknown", in(DiscoveryScope{Mode: "unknown"}), nil, false},
		{"namespaces-unreadable", in(DiscoveryScope{Mode: "namespaces-unreadable", Selectors: []string{"a=b"}}), nil, false},
		{"empty selectors", in(sel()), nil, false},
		{"no guarantee", Manifest{FormatVersion: 1, Scope: in(sel("env=prod")).Scope}, nil, false},
		{"omitted", in(DiscoveryScope{Mode: "selectors", Selectors: []string{"a=b"}, SelectorsOmitted: 1}), nil, false},
		{"clipped", in(DiscoveryScope{Mode: "selectors", Selectors: []string{"a=b"}, SelectorsClipped: 1}), nil, false},
		{"marked", in(sel("team=[redacted]")), nil, false},
		{"error", in(sel(SelectorError)), nil, false},
		{"clipped malformed", in(sel("a=b")), func(g map[string]any) {
			g["scope"].(map[string]any)["installs"].([]any)[0].(map[string]any)["discovery"].(map[string]any)["selectorsClipped"] = "x"
		}, false},
	} {
		b := readManifest(t, mutated(t, tc.m, tc.edit), nil)
		if got := b.SelectorsWhole(b.Manifest().Scope.Installs[0].Discovery); got != tc.want {
			t.Errorf("%s: %v, want %v", tc.name, got, tc.want)
		}
	}
}

// TestOlderBundlesFactsUnknown reads the writer conformance fixtures from
// kgwctl v0.1.1 (format 0) and a module v0.2.x writer: each new fact reads
// unknown, never "none".
func TestOlderBundlesFactsUnknown(t *testing.T) {
	for _, name := range olderWriters {
		t.Run(name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(writerDir, name+".tar.gz"))
			if err != nil {
				t.Fatal(err)
			}
			b := mustRead(t, data)
			if lists, known := b.Lists(); known || len(lists) != 0 {
				t.Errorf("lists %d, known %v", len(lists), known)
			}
			for _, it := range b.Manifest().Items {
				if got := membershipOf(b, it.Path); got != MembershipUnknown {
					t.Errorf("membership(%s) = %q", it.Path, got)
				}
				if _, ok := b.ReadWindow(it.Path); ok {
					t.Errorf("ReadWindow(%s) known", it.Path)
				}
			}
			if _, _, r := b.InstallDetection(); r != ReasonNotGuaranteed {
				t.Errorf("InstallDetection = %q", r)
			}
			for _, in := range b.Manifest().Scope.Installs {
				if b.SelectorsWhole(in.Discovery) {
					t.Errorf("%s/%s selectors whole", in.Namespace, in.Deployment)
				}
			}
		})
	}
}

// TestListCustomItemsField proves a complete list of a custom resource whose
// objects carry a top-level items field of their own, of any type.
func TestListCustomItemsField(t *testing.T) {
	const kind = "Widget"
	obj := func(name, uid, items string) string {
		return "apiVersion: example.com/v1\nkind: " + kind + "\nmetadata:\n  name: " + name + "\n  namespace: a\n  uid: " + uid + "\nitems: " + items + "\n"
	}
	files := map[string]string{
		"resources/example.com/Widget/a/s.yaml": obj("s", "w1", "a-string"),
		"resources/example.com/Widget/a/m.yaml": obj("m", "w2", "{size: 3}"),
		"resources/example.com/Widget/a/l.yaml": obj("l", "w3", "[1, two]"),
	}
	o := success("l1", "example.com", "v1", "widgets", kind, DomainNamespace, "a", ShapeObject, ListComplete, 3, 3, 3)
	m := Manifest{FormatVersion: 1, Finalization: "complete", Guarantees: []string{GuaranteeLists}, Lists: []ListOutcome{o}}
	for _, p := range slices.Sorted(maps.Keys(files)) {
		m.Items = append(m.Items, Item{Path: p, Size: int64(len(files[p])), ContentType: ContentObject, Status: ItemOK, List: "l1"})
	}
	if _, r := readManifest(t, mutated(t, m, nil), files).ProveList("l1"); r != "" {
		t.Errorf("ProveList = %q", r)
	}
}
