package kgwbundle

import (
	"bytes"
	"encoding/json"
	"path"
	"slices"
)

// ListOutcome is the outcome of one built-in LIST that produces a
// population, under GuaranteeLists. The writer's status is a claim about
// placement; Bundle.ProveList decides what the bundle proves.
type ListOutcome struct {
	// ID is unique in the bundle; items name it in Item.List.
	ID string `json:"id"`
	// Group, Version and Resource are the request as sent; Kind is the kind
	// discovery gave for it. The core group is "".
	Group    string     `json:"group,omitempty"`
	Version  string     `json:"version"`
	Resource string     `json:"resource"`
	Kind     string     `json:"kind"`
	Domain   ListDomain `json:"domain"`
	// Namespace is set for DomainNamespace only.
	Namespace string     `json:"namespace,omitempty"`
	Shape     ListShape  `json:"shape"`
	Status    ListStatus `json:"status"`
	// Reason is a ListReason token, for an incomplete, denied or failed list.
	Reason ListReason `json:"reason,omitempty"`
	// Pages counts the pages whose objects the writer decoded and accounted
	// before seal.
	Pages *int `json:"pages,omitempty"`
	// BodyReceived reports whether a 2xx response delivered any body byte.
	// nil means the writer did not observe it.
	BodyReceived *bool `json:"bodyReceived,omitempty"`
	// Listed counts the objects the API returned in those pages.
	Listed *int `json:"listed,omitempty"`
	// Written counts the objects in members placed in the archive.
	Written *int `json:"written,omitempty"`
	// Members counts the members due for this list, empty files included.
	Members *int `json:"members,omitempty"`
	// Excluded counts the objects the writer's filters left out, per
	// namespace and reason.
	Excluded []ListExclusion `json:"excluded,omitempty"`
	// Filters are the filters applied, even when nothing matched.
	Filters []ListFilter `json:"filters,omitempty"`
	// ListKind is the kind of the list envelope the server returned.
	ListKind string `json:"listKind,omitempty"`
	// Observed runs from the first page's request to the last accounted
	// page's answer.
	Observed Observed `json:"observed,omitzero"`

	// malformed marks an outcome that did not decode; only its ID is kept.
	malformed bool
}

// ListExclusion counts objects of one namespace a filter left out.
type ListExclusion struct {
	Namespace string `json:"namespace,omitempty"`
	Reason    string `json:"reason"`
	Count     int    `json:"count"`
}

// ListDomain is the domain a list covers.
type ListDomain string

// List domains.
const (
	// DomainNamespace is one namespace, ListOutcome.Namespace.
	DomainNamespace ListDomain = "namespace"
	// DomainAllNamespaces is a namespaced kind listed cluster-wide.
	DomainAllNamespaces ListDomain = "all-namespaces"
	// DomainCluster is a cluster-scoped kind.
	DomainCluster ListDomain = "cluster"
)

// ListShape is what a list's members hold.
type ListShape string

// List shapes.
const (
	// ShapeObject is whole objects.
	ShapeObject ListShape = "object"
	// ShapeProjection is the Namespace files (name and labels) or crds.json
	// (metadata only).
	ShapeProjection ListShape = "projection"
)

// ListStatus is the writer's status of a list outcome.
type ListStatus string

// List statuses.
const (
	// ListComplete means every page answered, nothing excluded, no since
	// filter, and every listed object written.
	ListComplete ListStatus = "complete"
	// ListFiltered means every page answered and written plus excluded
	// equals listed, with an exclusion or a since filter.
	ListFiltered ListStatus = "filtered"
	// ListIncomplete means every page answered but objects or members were
	// lost before or at placement.
	ListIncomplete ListStatus = "incomplete"
	// ListDenied means a page got a 403.
	ListDenied ListStatus = "denied"
	// ListFailed means another error, the deadline, or seal.
	ListFailed ListStatus = "failed"
	// ListNotAttempted means the list was registered but never sent.
	ListNotAttempted ListStatus = "not-attempted"
)

// ListReason is a machine token for an incomplete, denied or failed list.
type ListReason string

// List reasons.
const (
	ListReasonDropped        ListReason = "dropped"
	ListReasonLate           ListReason = "late"
	ListReasonInFlight       ListReason = "in-flight"
	ListReasonNoBody         ListReason = "no-body"
	ListReasonUndecodable    ListReason = "undecodable"
	ListReasonErrorAfterPage ListReason = "error-after-page"
)

// ListFilter is a writer filter applied to a list.
type ListFilter string

// List filters.
const (
	// FilterKeep is the run's ownership and scope filter.
	FilterKeep ListFilter = "keep"
	// FilterSince is the Events window, Window.Since.
	FilterSince ListFilter = "since"
	// FilterGatewayAPICRDs keeps the Gateway API CRDs only.
	FilterGatewayAPICRDs ListFilter = "gateway-api-crds"
)

// UnmarshalJSON decodes an outcome. One that does not decode keeps only its
// ID, so it stays a duplicate of any other outcome with that ID, and is
// invalid; it never fails the manifest.
func (o *ListOutcome) UnmarshalJSON(data []byte) error {
	type plain ListOutcome
	var p plain
	if bytes.Equal(bytes.TrimSpace(data), []byte("null")) || json.Unmarshal(data, &p) != nil {
		var id struct {
			ID string `json:"id"`
		}
		_ = json.Unmarshal(data, &id)
		*o = ListOutcome{ID: id.ID, malformed: true}
		return nil
	}
	*o = ListOutcome(p)
	return nil
}

// valid checks one outcome on its own: its identity, tokens, counters,
// window and the writer's status rules. ID uniqueness is checked by the caller.
func (o ListOutcome) valid() bool {
	if o.malformed || o.ID == "" || o.Version == "" || o.Resource == "" || o.Kind == "" {
		return false
	}
	switch o.Domain {
	case DomainNamespace:
		if o.Namespace == "" {
			return false
		}
	case DomainAllNamespaces, DomainCluster:
		if o.Namespace != "" {
			return false
		}
	default:
		return false
	}
	if o.Shape != ShapeObject && o.Shape != ShapeProjection {
		return false
	}
	since := false
	for _, f := range o.Filters {
		switch f {
		case FilterSince:
			since = true
		case FilterKeep, FilterGatewayAPICRDs:
		default:
			return false
		}
	}
	for _, n := range []*int{o.Pages, o.Listed, o.Written, o.Members} {
		if n != nil && *n < 0 {
			return false
		}
	}
	if o.Observed != (Observed{}) && !o.Observed.valid() {
		return false
	}
	// excluded is the sum of the exclusions, kept at or below listed when known.
	excluded := 0
	for _, e := range o.Excluded {
		if e.Reason == "" || e.Count < 1 || o.Listed != nil && e.Count > *o.Listed-excluded {
			return false
		}
		excluded += e.Count
	}
	if o.Listed != nil && o.Written != nil && *o.Written > *o.Listed-excluded {
		return false
	}
	switch o.Reason {
	case "":
	case ListReasonDropped, ListReasonLate, ListReasonInFlight, ListReasonNoBody, ListReasonUndecodable, ListReasonErrorAfterPage:
		if o.Status != ListIncomplete && o.Status != ListDenied && o.Status != ListFailed {
			return false
		}
	default:
		return false
	}
	switch o.Status {
	case ListComplete, ListFiltered, ListIncomplete:
		// The success fields are required; seal or loss shows as incomplete.
		if o.Pages == nil || *o.Pages < 1 || o.BodyReceived == nil || !*o.BodyReceived ||
			o.Listed == nil || o.Written == nil || o.Members == nil || !o.Observed.valid() {
			return false
		}
		switch o.Status {
		case ListComplete:
			return excluded == 0 && !since && *o.Written == *o.Listed
		case ListFiltered:
			return (excluded > 0 || since) && *o.Written+excluded == *o.Listed
		}
		return true
	case ListDenied, ListFailed, ListNotAttempted:
		return true
	}
	return false
}

// fallback reports whether o allows a consumer to read the same objects
// another way: denied or failed, reason no-body, with an explicit zero pages
// and bodyReceived false.
func (o ListOutcome) fallback() bool {
	return (o.Status == ListDenied || o.Status == ListFailed) && o.Reason == ListReasonNoBody &&
		o.Pages != nil && *o.Pages == 0 && o.BodyReceived != nil && !*o.BodyReceived
}

// List is a valid list outcome with its committed usable members.
type List struct {
	Outcome ListOutcome
	// Members are, sorted, the paths of the committed, untruncated records
	// that name the outcome. Outcome.Members is the count the writer meant.
	Members []string
	// Fallback reports whether the list allows a fallback read of the same
	// objects: denied or failed with reason no-body, zero pages and
	// bodyReceived false, and a record that is not ok names it. A missing or
	// cut error record allows none.
	Fallback bool
}

// ListMembership is how a record relates to the list outcomes.
type ListMembership string

// List memberships.
const (
	// MembershipUnknown means the record's list membership is unknown: the
	// bundle has no usable list facts, or the record's list or observed
	// field is malformed, names no valid outcome, or the record carries both
	// a list and its own window. Such a record is neither part of a list's
	// population nor an independent read. Computed items have no list and
	// no window, so they read unknown too.
	MembershipUnknown ListMembership = "unknown"
	// MembershipList means the record names a valid outcome, Item.List.
	MembershipList ListMembership = "list"
	// MembershipIndependent means the record names no list and has its own
	// valid window: an independent read.
	MembershipIndependent ListMembership = "independent"
)

// indexLists validates the outcomes of m and returns the valid ones by ID,
// in manifest order. It returns nil when the bundle has no usable list
// facts: no GuaranteeLists, a truncated manifest, or a malformed lists or
// listsOmitted field.
func indexLists(m Manifest) (map[string]int, []List) {
	if !slices.Contains(m.Guarantees, GuaranteeLists) || m.listsBad || m.Truncated {
		return nil, nil
	}
	ids := map[string]int{}
	for _, o := range m.Lists {
		ids[o.ID]++
	}
	byID, lists := map[string]int{}, []List{}
	for _, o := range m.Lists {
		if ids[o.ID] == 1 && o.valid() {
			byID[o.ID] = len(lists)
			lists = append(lists, List{Outcome: o})
		}
	}
	return byID, lists
}

// membership decides how it relates to the valid outcomes byID; a nil byID
// means the bundle has no usable list facts.
func membership(it Item, byID map[string]int) ListMembership {
	switch {
	case byID == nil, it.listBad, it.observedBad:
		return MembershipUnknown
	case it.List != "" && it.Observed != (Observed{}):
		return MembershipUnknown
	case it.List != "":
		if _, ok := byID[it.List]; ok {
			return MembershipList
		}
	case it.Observed != (Observed{}):
		return MembershipIndependent
	}
	return MembershipUnknown
}

// Lists returns the valid list outcomes in manifest order, each with its
// committed usable members, and whether the bundle has usable list facts at
// all. It has none without GuaranteeLists (format 0 and module v0.2.x
// writers), in a truncated manifest, or when the lists or listsOmitted field
// is malformed. An outcome is valid when it decodes, its ID is unique, and
// its tokens, counters, window and status rules hold. Invalid outcomes and
// those cut from the manifest (Omissions.Lists) are absent: an item naming
// one has unknown membership.
func (b *Bundle) Lists() ([]List, bool) {
	return slices.Clone(b.lists), b.listByID != nil
}

// List returns the valid outcome with id and its committed usable members.
func (b *Bundle) List(id string) (List, bool) {
	i, ok := b.listByID[id]
	if !ok {
		return List{}, false
	}
	return b.lists[i], true
}

// Reasons of ProveList.
const (
	// ReasonListUnknown means no valid outcome has the ID.
	ReasonListUnknown Reason = "no valid list outcome"
	// ReasonListStatus means the outcome's status proves no population: only
	// complete and filtered lists can.
	ReasonListStatus Reason = "list status proves no population"
	// ReasonListMembers means the committed usable members differ from the
	// members the writer counted.
	ReasonListMembers Reason = "committed members differ from members"
	// ReasonListIdentity means a member failed its decode or an entry
	// failed the identity check of the outcome's shape.
	ReasonListIdentity Reason = "list entry failed the identity check"
	// ReasonListEntries means the entries found differ from written.
	ReasonListEntries Reason = "list entries differ from written"
	// ReasonListEmpty means an empty list whose identity cannot prove its
	// domain empty (EmptyListProvable).
	ReasonListEmpty Reason = "empty list cannot prove emptiness"
)

// ProveList reports whether the list with id proves its population, and
// returns the list. It does when the outcome is valid and complete or
// filtered, exactly Outcome.Members committed usable members name it, and
// decoding them gives exactly Outcome.Written entries that pass the identity
// check of the outcome's shape:
//
//   - object: the expected apiVersion and kind; the outcome's namespace, the
//     namespace of the member's path for DomainAllNamespaces, or none for
//     DomainCluster; a unique namespace and name, and a unique non-empty UID.
//     A member is one object, or a v1 List of them.
//   - projection of namespaces: one object per member, its name equal to the
//     namespace of the member's path, names unique.
//   - projection of customresourcedefinitions: the rows of crds.json, with
//     unique non-empty names.
//
// An empty population proves its domain empty only when EmptyListProvable.
func (b *Bundle) ProveList(id string) (List, Reason) {
	l, ok := b.List(id)
	if !ok {
		return List{}, ReasonListUnknown
	}
	o := l.Outcome
	if o.Status != ListComplete && o.Status != ListFiltered {
		return l, ReasonListStatus
	}
	if len(l.Members) != *o.Members {
		return l, ReasonListMembers
	}
	if *o.Written == 0 && !EmptyListProvable(o) {
		return l, ReasonListEmpty
	}
	n, ok := b.listEntries(o, l.Members)
	switch {
	case !ok:
		return l, ReasonListIdentity
	case n != *o.Written:
		return l, ReasonListEntries
	}
	return l, ""
}

// listedObject is the part of a listed object the identity check reads. It
// leaves out items, which a custom resource may define with any type.
type listedObject struct {
	APIVersion string `yaml:"apiVersion"`
	Kind       string `yaml:"kind"`
	Metadata   struct {
		Name      string `yaml:"name"`
		Namespace string `yaml:"namespace"`
		UID       string `yaml:"uid"`
	} `yaml:"metadata"`
}

// isList reports whether o is a v1 List, the wrapper of a workload member.
func (o listedObject) isList() bool { return o.APIVersion == "v1" && o.Kind == "List" }

// listWrapper is the items of a v1 List member.
type listWrapper struct {
	Items *[]listedObject `yaml:"items"`
}

// Identities of the projection shapes.
const (
	namespacesResource = "namespaces"
	crdGroup           = "apiextensions.k8s.io"
	crdResource        = "customresourcedefinitions"
)

// listEntries decodes the members of o and checks each entry's identity. It
// returns the number of entries, and false when a member does not decode or
// an entry fails.
func (b *Bundle) listEntries(o ListOutcome, members []string) (int, bool) {
	type key struct{ ns, name string }
	names, uids := map[key]bool{}, map[string]bool{}
	n := 0
	for _, p := range members {
		r, data, _ := b.Committed(p)
		switch {
		case o.Shape == ShapeProjection && o.Group == crdGroup && o.Resource == crdResource:
			var c CRDs
			if r.ContentType != ContentJSON || DecodeJSON(data, &c, DefaultJSONLimits) != nil || c.CRDs == nil {
				return 0, false
			}
			for _, d := range c.CRDs {
				if d.Name == "" || names[key{name: d.Name}] {
					return 0, false
				}
				names[key{name: d.Name}] = true
				n++
			}
		case o.Shape == ShapeProjection && o.Group == "" && o.Resource == namespacesResource:
			var obj listedObject
			if r.ContentType != ContentObject || DecodeYAML(data, &obj, DefaultYAMLLimits) != nil || obj.isList() {
				return 0, false
			}
			name := obj.Metadata.Name
			if name == "" || name != pathNamespace(p) || names[key{name: name}] {
				return 0, false
			}
			names[key{name: name}] = true
			n++
		case o.Shape == ShapeObject:
			var obj listedObject
			if r.ContentType != ContentObject || DecodeYAML(data, &obj, DefaultYAMLLimits) != nil {
				return 0, false
			}
			entries := []listedObject{obj}
			if obj.isList() {
				var l listWrapper
				if DecodeYAML(data, &l, DefaultYAMLLimits) != nil || l.Items == nil {
					return 0, false
				}
				entries = *l.Items
			}
			ns := o.Namespace
			if o.Domain == DomainAllNamespaces {
				ns = pathNamespace(p)
			}
			for _, e := range entries {
				k := key{e.Metadata.Namespace, e.Metadata.Name}
				if e.APIVersion != groupVersion(o.Group, o.Version) || e.Kind != o.Kind || k.ns != ns ||
					k.name == "" || names[k] || e.Metadata.UID == "" || uids[e.Metadata.UID] {
					return 0, false
				}
				names[k], uids[e.Metadata.UID] = true, true
				n++
			}
		default:
			return 0, false
		}
	}
	return n, true
}

// pathNamespace is the namespace of a member's path: its parent directory,
// as in workloads/<namespace>/pods.yaml.
func pathNamespace(p string) string { return path.Base(path.Dir(p)) }

// groupVersion is the apiVersion of group and version.
func groupVersion(group, version string) string {
	if group == "" {
		return version
	}
	return group + "/" + version
}

// builtinIdentity is a built-in list identity that can prove its domain
// empty.
type builtinIdentity struct {
	group, version, resource string
	namespaced               bool
}

// emptyProvable are the identities of EmptyListProvable.
var emptyProvable = []builtinIdentity{
	{"", "v1", "pods", true},
	{"", "v1", "services", true},
	{"", "v1", "events", true},
	{"", "v1", "namespaces", false},
	{"apps", "v1", "deployments", true},
	{"discovery.k8s.io", "v1", "endpointslices", true},
}

// EmptyListProvable reports whether an empty list of o's identity may prove
// its domain empty. Only the built-in identities v1 pods, services and events
// (namespaced), v1 namespaces (cluster), apps/v1 deployments and
// discovery.k8s.io/v1 endpointslices (namespaced) can, matched on group,
// version, resource and o's domain. An empty response names no object, so
// nothing in it shows which CRD served it: every other identity, a custom
// resource with a conventional <Kind>List included, reads unknown when empty.
func EmptyListProvable(o ListOutcome) bool {
	namespaced := o.Domain == DomainNamespace || o.Domain == DomainAllNamespaces
	if !namespaced && o.Domain != DomainCluster {
		return false
	}
	return slices.Contains(emptyProvable, builtinIdentity{o.Group, o.Version, o.Resource, namespaced})
}

// ReadWindow returns the read window of the item at path: its own window,
// or the window of the valid outcome of its list. It answers only for the
// committed usable record of path (ItemEvidence) under GuaranteeLists, and
// returns false otherwise. capturedAt is never a read time.
func (b *Bundle) ReadWindow(path string) (Observed, bool) {
	ev, reason := ItemEvidence(b, path)
	if reason != "" {
		return Observed{}, false
	}
	r := ev.Record
	switch r.Membership {
	case MembershipIndependent:
		return r.Observed, true
	case MembershipList:
		if o := b.lists[b.listByID[r.List]].Outcome.Observed; o.valid() {
			return o, true
		}
	}
	return Observed{}, false
}
