package kgwbundle

import (
	"encoding/json"
	"errors"
	"fmt"
)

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
	// missing or clipped value is empty.
	BundleVersion string `json:"bundleVersion,omitempty"`
	Channel       string `json:"channel,omitempty"`
	// ClippedAnnotations names the bundle annotations whose value the writer
	// left out for its length. Such a value is unknown, not absent.
	ClippedAnnotations []string `json:"clippedAnnotations,omitempty"`
}

// The Gateway API bundle annotations a CRD records.
const (
	BundleVersionAnnotation = "gateway.networking.k8s.io/bundle-version"
	ChannelAnnotation       = "gateway.networking.k8s.io/channel"
)

// ErrInvalidPayload means a JSON item decoded within the limits but lacks the
// shape its wire type requires.
var ErrInvalidPayload = errors.New("payload does not have the required shape")

// ReasonInvalidPayload means a typed decoder found the payload without its
// required shape; Evidence.Err wraps ErrInvalidPayload.
const ReasonInvalidPayload Reason = "payload does not have the required shape"

// Producer names the tool versions that wrote the recorded check report.
type Producer struct {
	// Kgwctl is the kgwctl version.
	Kgwctl string `json:"kgwctl"`
	// Snellius is the Snellius module version kgwctl is built with, or
	// "unknown".
	Snellius string `json:"snellius"`
}

// checkKind is the envelope kind of the check report.
const checkKind = "Check"

// invalid makes ev a payload gap for a shape error.
func invalid(ev Evidence, format string, args ...any) (Evidence, Reason) {
	ev.Data, ev.Usable, ev.Err = nil, false, fmt.Errorf("%w: %s", ErrInvalidPayload, fmt.Sprintf(format, args...))
	return ev, ReasonInvalidPayload
}

// DecodeServed decodes served.json through DecodeEvidence and checks its
// shape: both lists present (empty is fine), every resource with group and
// namespaced present and a non-empty version, resource and kind, every
// failure with a status. On a non-empty Reason the item is a coverage gap and
// Served is zero.
func DecodeServed(b *Bundle) (Served, Evidence, Reason) {
	// Pointers tell a missing group or namespaced from "" and false.
	var raw struct {
		Resources []struct {
			Group      *string `json:"group"`
			Version    string  `json:"version"`
			Resource   string  `json:"resource"`
			Kind       string  `json:"kind"`
			Namespaced *bool   `json:"namespaced"`
		} `json:"resources"`
		Failures []DiscoveryFailure `json:"failures"`
	}
	ev, reason := DecodeEvidence(b, ServedPath, ContentJSON, &raw)
	if reason != "" {
		return Served{}, ev, reason
	}
	if raw.Resources == nil || raw.Failures == nil {
		ev, reason = invalid(ev, "resources or failures missing")
		return Served{}, ev, reason
	}
	s := Served{Resources: make([]ServedResource, 0, len(raw.Resources)), Failures: raw.Failures}
	for i, r := range raw.Resources {
		if r.Group == nil || r.Namespaced == nil || r.Version == "" || r.Resource == "" || r.Kind == "" {
			ev, reason = invalid(ev, "resource %d lacks group, version, resource, kind or namespaced", i)
			return Served{}, ev, reason
		}
		s.Resources = append(s.Resources, ServedResource{Group: *r.Group, Version: r.Version, Resource: r.Resource, Kind: r.Kind, Namespaced: *r.Namespaced})
	}
	for i, f := range s.Failures {
		if f.Status == "" {
			ev, reason = invalid(ev, "failure %d lacks a status", i)
			return Served{}, ev, reason
		}
	}
	return s, ev, ""
}

// DecodeCRDs decodes crds.json through DecodeEvidence and checks its shape:
// the list present (empty is fine), every CRD with a name and a
// servedVersions list. On a non-empty Reason the item is a coverage gap and
// CRDs is zero.
func DecodeCRDs(b *Bundle) (CRDs, Evidence, Reason) {
	var c CRDs
	ev, reason := DecodeEvidence(b, CRDsPath, ContentJSON, &c)
	if reason != "" {
		return CRDs{}, ev, reason
	}
	if c.CRDs == nil {
		ev, reason = invalid(ev, "crds missing")
		return CRDs{}, ev, reason
	}
	for i, d := range c.CRDs {
		if d.Name == "" || d.ServedVersions == nil {
			ev, reason = invalid(ev, "crd %d lacks a name or servedVersions", i)
			return CRDs{}, ev, reason
		}
	}
	return c, ev, ""
}

// DecodeCheckProducer decodes the producer of the recorded check report
// through DecodeEvidence. The report must be a Check envelope whose item has
// an installs list (empty is fine), and a producer must name both versions. A
// usable report without a producer, as kgwctl v0.1.x writes, returns nil and
// an empty Reason.
func DecodeCheckProducer(b *Bundle) (*Producer, Evidence, Reason) {
	var env struct {
		Kind string `json:"kind"`
		Item *struct {
			Installs []json.RawMessage `json:"installs"`
			Producer *Producer         `json:"producer"`
		} `json:"item"`
	}
	ev, reason := DecodeEvidence(b, CheckPath, ContentJSON, &env)
	if reason != "" {
		return nil, ev, reason
	}
	switch p := env.Item; {
	case env.Kind != checkKind || p == nil || p.Installs == nil:
		ev, reason = invalid(ev, "kind %q, want a %s envelope with an item and its installs", env.Kind, checkKind)
	case p.Producer != nil && (p.Producer.Kgwctl == "" || p.Producer.Snellius == ""):
		ev, reason = invalid(ev, "producer lacks kgwctl or snellius")
	default:
		return p.Producer, ev, ""
	}
	return nil, ev, reason
}
