package kgwbundle

import (
	"encoding/json"
	"errors"
	"fmt"
	"strings"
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

// Producer names the tool versions and the build that wrote the recorded
// check report.
type Producer struct {
	// Kgwctl is the kgwctl version.
	Kgwctl string `json:"kgwctl"`
	// Snellius is the Snellius module version kgwctl is built with, or
	// "unknown".
	Snellius string `json:"snellius"`
	// Module is the main module path of the binary that wrote the report.
	// A reader sets it to Unknown when the report has none, as reports from
	// before this field do, or it is not usable (see Unknown).
	Module string `json:"module"`
	// Registry is RegistryStock or RegistryCustom. A reader sets it to
	// Unknown when the report has none or any other value.
	Registry string `json:"registry"`
}

// Values of the producing build and of a recorded install's controller UID.
const (
	// RegistryStock means the build that wrote the report used the default
	// registry.
	RegistryStock = "stock"
	// RegistryCustom means the build passed its own registry.
	RegistryCustom = "custom"
	// Unknown is a Producer Module or Registry, or a CheckInstall UID, that
	// the report does not record usably: missing, not a string, empty,
	// redacted, written twice, or for Registry any value but the two above.
	// The report stays usable; only that fact is unknown.
	Unknown = "unknown"
)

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
// an empty Reason. Module and Registry are read leniently: a missing or
// malformed value is Unknown and never makes the report invalid.
func DecodeCheckProducer(b *Bundle) (*Producer, Evidence, Reason) {
	var env struct {
		Kind string `json:"kind"`
		Item *struct {
			Installs []json.RawMessage `json:"installs"`
			Producer *wireProducer     `json:"producer"`
		} `json:"item"`
	}
	ev, reason := DecodeEvidence(b, CheckPath, ContentJSON, &env)
	if reason != "" {
		return nil, ev, reason
	}
	switch p := env.Item; {
	case env.Kind != checkKind || p == nil || p.Installs == nil:
		ev, reason = invalid(ev, "kind %q, want a %s envelope with an item and its installs", env.Kind, checkKind)
	case p.Producer != nil && (p.Producer.p.Kgwctl == "" || p.Producer.p.Snellius == ""):
		ev, reason = invalid(ev, "producer lacks kgwctl or snellius")
	case p.Producer == nil:
		return nil, ev, ""
	default:
		return &p.Producer.p, ev, ""
	}
	return nil, ev, reason
}

// wireProducer decodes a Producer: the versions as strings, as before, and
// Module and Registry leniently, so neither can make the report invalid.
type wireProducer struct{ p Producer }

// UnmarshalJSON implements json.Unmarshaler.
func (w *wireProducer) UnmarshalJSON(data []byte) error {
	var v struct {
		Kgwctl   string `json:"kgwctl"`
		Snellius string `json:"snellius"`
	}
	if err := json.Unmarshal(data, &v); err != nil {
		return err
	}
	w.p = Producer{Kgwctl: v.Kgwctl, Snellius: v.Snellius, Module: Unknown, Registry: Unknown}
	// A module or registry written twice, in any case, leaves both unknown.
	if ambiguous, err := validateShape(data, producerShape); err != nil || ambiguous["item"] {
		return nil
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(data, &fields) != nil {
		return nil
	}
	for name, raw := range fields {
		switch jsonFoldKey(name) {
		case "module":
			w.p.Module = factOf(raw)
		case "registry":
			if r := factOf(raw); r == RegistryStock || r == RegistryCustom {
				w.p.Registry = r
			}
		}
	}
	return nil
}

// factOf reads a producer fact or an install UID: a non-empty string that
// redaction did not rewrite, else Unknown.
func factOf(raw json.RawMessage) string {
	var s string
	if raw == nil || json.Unmarshal(raw, &s) != nil || s == "" || strings.Contains(s, RedactionMarker) {
		return Unknown
	}
	return s
}
