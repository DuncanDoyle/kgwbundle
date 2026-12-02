package kgwbundle

import "time"

// FormatVersion is the bundle format this module describes. A manifest
// without formatVersion is format 0.
const FormatVersion = 1

// Manifest is the item of the manifest.json envelope.
type Manifest struct {
	// FormatVersion is the bundle format; zero for kgwctl v0.1.x bundles.
	FormatVersion int         `json:"formatVersion,omitempty"`
	Build         BuildInfo   `json:"build,omitzero"`
	Context       string      `json:"context,omitempty"`
	Server        string      `json:"server,omitempty"`
	Flags         []FlagValue `json:"flags,omitempty"`
	Scope         Scope       `json:"scope,omitzero"`
	Window        Window      `json:"window,omitzero"`
	Start         time.Time   `json:"start,omitzero"`
	Sealed        time.Time   `json:"sealed,omitzero"`
	End           time.Time   `json:"end,omitzero"`
	// Finalization is "complete" or says why the writer stopped early.
	Finalization string           `json:"finalization,omitempty"`
	Replicas     []Replica        `json:"replicas,omitempty"`
	Collectors   []CollectorEntry `json:"collectors,omitempty"`
	Items        []Item           `json:"items,omitempty"`
	Excluded     []Exclusion      `json:"excluded,omitempty"`

	// The omitted counts say how many list entries were cut to bound the
	// manifest; Truncated marks a minimal or placeholder manifest.
	ReplicasOmitted   int  `json:"replicasOmitted,omitempty"`
	CollectorsOmitted int  `json:"collectorsOmitted,omitempty"`
	ItemsOmitted      int  `json:"itemsOmitted,omitempty"`
	Truncated         bool `json:"truncated,omitempty"`
	// MemberLimit records the writer's member limit; it survives bounding.
	MemberLimit MemberLimit `json:"memberLimit,omitzero"`
	// ProxyInventory is the outcome of listing the proxy Pods. Absent in
	// format 0, from writers before module v0.2.1, and when no inventory ran.
	// It survives bounding.
	ProxyInventory *ProxyInventory `json:"proxyInventory,omitempty"`
}

// ProxyInventory is the outcome of the run's proxy Pod list. A failed list
// is also an item record at "proxies", or "proxies/<namespace>" under -n.
type ProxyInventory struct {
	// Status is ok when the list succeeded, else the status of its record:
	// denied, failed or timeout.
	Status ItemStatus `json:"status"`
	// Replicas counts the proxy replicas the list found and kept, before any
	// were cut from Manifest.Replicas; 0 when the list failed. nil means the
	// manifest has no count, which Valid refuses.
	Replicas *int `json:"replicas"`
}

// Valid reports whether p is a usable outcome: a status the writer records
// (ok, denied, failed or timeout) and an explicit count of at least zero. A
// nil p is not valid. An invalid outcome proves nothing about the inventory.
func (p *ProxyInventory) Valid() bool {
	if p == nil || p.Replicas == nil || *p.Replicas < 0 {
		return false
	}
	switch p.Status {
	case ItemOK, ItemDenied, ItemFailed, ItemTimeout:
		return true
	}
	return false
}

// MemberLimit is the writer's payload member limit and the items it refused
// for it.
type MemberLimit struct {
	// Limit is the logical tar entry limit, MaxMembers.
	Limit int `json:"limit"`
	// Refused counts items dropped because the limit was reached.
	Refused int `json:"refused"`
}

// BuildInfo is the build that wrote the bundle.
type BuildInfo struct {
	Version string `json:"version,omitempty"`
	Commit  string `json:"commit,omitempty"`
	Date    string `json:"date,omitempty"`
}

// FlagValue is one flag of the run. Value is nil for flags recorded by name
// only.
type FlagValue struct {
	Name  string  `json:"name"`
	Value *string `json:"value,omitempty"`
}

// CollectorEntry is the outcome of one collector.
type CollectorEntry struct {
	Name   string          `json:"name"`
	Status CollectorStatus `json:"status"`
	// Reason says why a collector was skipped, for example "flag".
	Reason     string `json:"reason,omitempty"`
	DurationMs int64  `json:"durationMs,omitempty"`
	Error      string `json:"error,omitempty"`
	// Late counts results that arrived after the seal.
	Late int `json:"late,omitempty"`
}

// Exclusion counts objects left out of the bundle, per kind and reason.
type Exclusion struct {
	// Kind is group/kind, with core as the group of the core API group.
	Kind string `json:"kind"`
	// Reason is "ownership" or "scope", or "other" for a summed overflow.
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// Item is one file in the bundle, or one that was meant to be.
type Item struct {
	Path        string     `json:"path"`
	Size        int64      `json:"size,omitempty"`
	ContentType string     `json:"contentType,omitempty"`
	CapturedAt  time.Time  `json:"capturedAt,omitzero"`
	Source      Source     `json:"source,omitzero"`
	Status      ItemStatus `json:"status"`
	Reason      string     `json:"reason,omitempty"`
	Redactions  int        `json:"redactions,omitempty"`
}

// Source says where an item came from.
type Source struct {
	Namespace string `json:"namespace,omitempty"`
	Pod       string `json:"pod,omitempty"`
	UID       string `json:"uid,omitempty"`
	Container string `json:"container,omitempty"`
	// Operation is the operation name, for example "log" or "config-dump".
	Operation string `json:"operation,omitempty"`
	// Identity is "verified", "changed", "gone" or "reread-failed" for a Pod
	// item, and empty otherwise.
	Identity string `json:"identity,omitempty"`
}

// Scope is the resolved scope of the run.
type Scope struct {
	// Namespace is the -n value; empty means all namespaces.
	Namespace string    `json:"namespace,omitempty"`
	Installs  []Install `json:"installs,omitempty"`
	// AllControllers means ownership and discovery scope were off.
	AllControllers bool `json:"allControllers,omitempty"`
	// WorkloadNamespaces bounds workload collection; nil means all.
	WorkloadNamespaces        []string `json:"workloadNamespaces,omitempty"`
	InstallsOmitted           int      `json:"installsOmitted,omitempty"`
	WorkloadNamespacesOmitted int      `json:"workloadNamespacesOmitted,omitempty"`
	// OutsideBound are the backend namespaces of kept routes in the -n bound
	// that the bound leaves out. It is a scope exclusion, shown but not a gap:
	// nothing from them is requested and no item records them. Format 0 has none.
	OutsideBound []string `json:"outsideBound,omitempty"`
	// OutsideBoundOmitted counts names cut from OutsideBound; above zero the
	// manifest is clipped, which is a gap.
	OutsideBoundOmitted int `json:"outsideBoundOmitted,omitempty"`
}

// Install is one controller install in the run.
type Install struct {
	Namespace  string `json:"namespace"`
	Deployment string `json:"deployment"`
	// Chosen is "flag" or "detected".
	Chosen      string         `json:"chosen,omitempty"`
	MetricsPort int32          `json:"metricsPort,omitempty"`
	Discovery   DiscoveryScope `json:"discovery,omitzero"`
}

// DiscoveryScope records which namespaces an install watches.
type DiscoveryScope struct {
	// Mode is "all", "selectors", "unknown" or "namespaces-unreadable".
	Mode             string   `json:"mode"`
	Selectors        []string `json:"selectors,omitempty"`
	SelectorsOmitted int      `json:"selectorsOmitted,omitempty"`
	Source           string   `json:"source,omitempty"`
	Reason           string   `json:"reason,omitempty"`
	// Unwatched are namespace names the install does not watch.
	Unwatched        []string `json:"unwatched,omitempty"`
	UnwatchedOmitted int      `json:"unwatchedOmitted,omitempty"`
}

// Window bounds log collection.
type Window struct {
	Start time.Time `json:"start,omitzero"`
	Since time.Time `json:"since,omitzero"`
	Tail  int64     `json:"tail,omitempty"`
}

// Container is one container of a replica.
type Container struct {
	Name     string `json:"name"`
	Init     bool   `json:"init,omitempty"`
	Restarts int32  `json:"restarts,omitempty"`
}

// Replica is one controller or proxy Pod in the run's inventory.
type Replica struct {
	Namespace string `json:"namespace"`
	Pod       string `json:"pod"`
	UID       string `json:"uid,omitempty"`
	// Role is "controller" or "proxy".
	Role  string `json:"role"`
	Owner string `json:"owner,omitempty"`
	// Identity is how the replica was matched to its owner: "annotation",
	// "selector" or "unverified".
	Identity    string `json:"identity,omitempty"`
	Ready       bool   `json:"ready"`
	Terminating bool   `json:"terminating,omitempty"`
	// Phase is the Pod phase, for example "Running".
	Phase               string      `json:"phase,omitempty"`
	Containers          []Container `json:"containers,omitempty"`
	StartTime           time.Time   `json:"startTime,omitzero"`
	MetricsPort         int32       `json:"metricsPort,omitempty"`
	MetricsPortDeclared bool        `json:"metricsPortDeclared,omitempty"`
}
