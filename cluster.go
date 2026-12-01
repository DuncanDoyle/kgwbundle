package kgwbundle

// Paths of the JSON items whose content this module types. All three are
// content type "json"; format 0 bundles have the check report but neither
// cluster file.
const (
	// ServedPath is the API server's served kinds and discovery failures.
	ServedPath = "cluster/served.json"
	// CRDsPath is the Gateway API CRD metadata.
	CRDsPath = "cluster/crds.json"
	// CheckPath is the check report the writer records.
	CheckPath = "check/check.json"
)

// Served is the content of served.json: every served resource of every group
// version, subresources left out, and the group versions whose discovery
// failed. Failures is empty, not absent, when discovery was complete.
type Served struct {
	Resources []ServedResource   `json:"resources"`
	Failures  []DiscoveryFailure `json:"failures"`
}

// ServedResource is one served resource of one group version. The core group
// is "".
type ServedResource struct {
	Group      string `json:"group"`
	Version    string `json:"version"`
	Resource   string `json:"resource"`
	Kind       string `json:"kind"`
	Namespaced bool   `json:"namespaced"`
}

// DiscoveryFailure is a group version whose resources could not be read.
// Group and Version are empty when the failure names no group version.
type DiscoveryFailure struct {
	Group   string     `json:"group"`
	Version string     `json:"version"`
	Status  ItemStatus `json:"status"`
	// Reason is the HTTP status and Kubernetes reason, or a fixed text.
	Reason string `json:"reason"`
}

// CRDs is the content of crds.json: metadata of the CRDs of the Gateway API
// groups, without schemas.
type CRDs struct {
	CRDs []CRD `json:"crds"`
}

// CRD is one Gateway API CustomResourceDefinition.
type CRD struct {
	Name string `json:"name"`
	// ServedVersions are the versions with served true, in CRD order.
	ServedVersions []string `json:"servedVersions"`
	// BundleVersion and Channel are the Gateway API bundle annotations; a
	// missing or over-long value is empty.
	BundleVersion string `json:"bundleVersion,omitempty"`
	Channel       string `json:"channel,omitempty"`
}

// Producer names the tool versions that wrote the recorded check report.
type Producer struct {
	// Kgwctl is the kgwctl version.
	Kgwctl string `json:"kgwctl"`
	// Snellius is the Snellius module version kgwctl is built with, or
	// "unknown".
	Snellius string `json:"snellius"`
}

// DecodeServed decodes served.json through DecodeEvidence. On a non-empty
// Reason the item is a coverage gap and Served is zero.
func DecodeServed(b *Bundle) (Served, Evidence, Reason) {
	var s Served
	ev, reason := DecodeEvidence(b, ServedPath, ContentJSON, &s)
	if reason != "" {
		return Served{}, ev, reason
	}
	return s, ev, ""
}

// DecodeCRDs decodes crds.json through DecodeEvidence. On a non-empty Reason
// the item is a coverage gap and CRDs is zero.
func DecodeCRDs(b *Bundle) (CRDs, Evidence, Reason) {
	var c CRDs
	ev, reason := DecodeEvidence(b, CRDsPath, ContentJSON, &c)
	if reason != "" {
		return CRDs{}, ev, reason
	}
	return c, ev, ""
}

// DecodeCheckProducer decodes the producer of the recorded check report
// through DecodeEvidence. A usable report without a producer, as kgwctl
// v0.1.x writes, returns nil and an empty Reason.
func DecodeCheckProducer(b *Bundle) (*Producer, Evidence, Reason) {
	var env struct {
		Item struct {
			Producer *Producer `json:"producer"`
		} `json:"item"`
	}
	ev, reason := DecodeEvidence(b, CheckPath, ContentJSON, &env)
	if reason != "" {
		return nil, ev, reason
	}
	return env.Item.Producer, ev, ""
}
