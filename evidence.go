package kgwbundle

import "strconv"

// The replica evidence rule (design §6.4). A proxy replica's config dump is
// evidence only when it is the committed record of its path, its member is
// consistent, it is not truncated, and its source names the replica as the
// manifest's inventory has it, by namespace, Pod and UID, with identity
// "verified". Identity "verified" alone is not enough: a Pod replaced during
// the capture has the old UID in the inventory.
//
// The module does not parse Envoy configuration. ListenerEvidence applies the
// listener section rule to the facts a consumer's parser reports.

// Reason says why evidence is not usable or not complete; empty means it is.
type Reason string

// Reasons of DumpEvidence.
const (
	// ReasonNotInventoried means the manifest's inventory has no replica with
	// this namespace, Pod and UID.
	ReasonNotInventoried Reason = "replica not in the inventory"
	// ReasonNoRecord means the manifest has no record of the config dump.
	ReasonNoRecord Reason = "no config dump record"
	// ReasonNotCommitted means no record of the config dump is ok, for
	// example a denied, failed or dropped capture.
	ReasonNotCommitted Reason = "config dump not committed"
	// ReasonInconsistent means an ok record has no member of its size.
	ReasonInconsistent Reason = "config dump inconsistent"
	// ReasonTruncated means the writer cut the config dump.
	ReasonTruncated Reason = "config dump truncated"
	// ReasonSourceMismatch means the config dump's source is not the replica
	// by namespace, Pod and UID, or has no UID.
	ReasonSourceMismatch Reason = "config dump source is not the replica"
	// ReasonIdentityNotVerified means the Pod was not verified as the same
	// Pod after the capture: it changed, is gone or could not be re-read.
	ReasonIdentityNotVerified Reason = "config dump identity not verified"
)

// Reasons of ListenerEvidence. Each makes the replica's listener evidence
// incomplete, which is a gap.
const (
	// ReasonListenersMissing means the dump has no listeners section.
	ReasonListenersMissing Reason = "no listeners section"
	// ReasonListenersUndecodable means the last listeners section did not
	// decode, and no earlier one did either.
	ReasonListenersUndecodable Reason = "listeners section did not decode"
	// ReasonListenersFallback means the listeners came from an earlier
	// section because the last one did not decode.
	ReasonListenersFallback Reason = "listeners from an earlier section"
	// ReasonListenersSkipped means entries of the used section were skipped.
	ReasonListenersSkipped Reason = "listener entries skipped"
)

// Source operations of a config dump capture.
const (
	// OpConfigDumpEDS is a config dump with endpoints (include_eds).
	OpConfigDumpEDS = "config-dump-eds"
	// OpConfigDump is a config dump without endpoints, as --no-endpoints takes.
	OpConfigDump = "config-dump"
)

// noEndpointsFlag is the writer flag that leaves Envoy's endpoints out.
const noEndpointsFlag = "no-endpoints"

// Dump is a replica's config dump as DumpEvidence found it.
type Dump struct {
	// Path is the dump's path, proxies/<namespace>/<pod>/config_dump.json.
	// Records(Path) has every record of it, for coverage.
	Path string
	// Record is the committed record; zero when there is none.
	Record Record
	// Data is the member's bytes when the dump is usable, else nil.
	Data []byte
	// Usable means the dump is evidence under the replica evidence rule.
	Usable bool
	// EndpointsCaptured means a usable dump holds Envoy's endpoints: it was
	// captured with endpoints and the bundle was not taken with
	// --no-endpoints. False for an unusable dump.
	EndpointsCaptured bool
}

// ConfigDumpPath returns the path of a proxy replica's config dump.
func ConfigDumpPath(namespace, pod string) string {
	return "proxies/" + namespace + "/" + pod + "/config_dump.json"
}

// DumpEvidence applies the replica evidence rule to replica's config dump. It
// returns the dump and an empty Reason when the dump is usable, else why not.
func DumpEvidence(b *Bundle, replica Replica) (Dump, Reason) {
	d := Dump{Path: ConfigDumpPath(replica.Namespace, replica.Pod)}
	if !inventoried(b.manifest.Replicas, replica) {
		return d, ReasonNotInventoried
	}
	r, data, ok := b.Committed(d.Path)
	if !ok {
		rs := b.records[d.Path]
		for _, rec := range rs {
			if rec.Status == ItemOK {
				return d, ReasonInconsistent
			}
		}
		if len(rs) == 0 {
			return d, ReasonNoRecord
		}
		return d, ReasonNotCommitted
	}
	d.Record = r
	src := r.Source
	switch {
	case r.Truncated:
		return d, ReasonTruncated
	case src.UID == "" || src.Namespace != replica.Namespace || src.Pod != replica.Pod || src.UID != replica.UID:
		return d, ReasonSourceMismatch
	case src.Identity != identityVerified:
		return d, ReasonIdentityNotVerified
	}
	d.Data, d.Usable = data, true
	d.EndpointsCaptured = src.Operation == OpConfigDumpEDS && !noEndpoints(b.manifest)
	return d, ""
}

// identityVerified is the Source.Identity of a Pod verified after its capture.
const identityVerified = "verified"

// inventoried reports whether inv has r by namespace, Pod and UID.
func inventoried(inv []Replica, r Replica) bool {
	for _, x := range inv {
		if x.Namespace == r.Namespace && x.Pod == r.Pod && x.UID == r.UID {
			return true
		}
	}
	return false
}

// noEndpoints reports whether the manifest records --no-endpoints as set. A
// flag recorded by name only, as format 0 may have it, counts as set.
func noEndpoints(m Manifest) bool {
	for _, f := range m.Flags {
		if f.Name != noEndpointsFlag {
			continue
		}
		if f.Value == nil {
			return true
		}
		v, err := strconv.ParseBool(*f.Value)
		return err != nil || v
	}
	return false
}

// ListenerSections are the listener section facts a consumer's Envoy parser
// reports for one config dump. Indexes are positions in the dump's configs
// list; -1 means none.
type ListenerSections struct {
	// Used is the section the listeners came from.
	Used int
	// Last is the last listeners section in the dump.
	Last int
	// Decoded means the used section decoded.
	Decoded bool
	// Skipped counts the entries of the used section that did not decode,
	// including null and empty entries.
	Skipped int
}

// ListenerEvidence applies the listener section rule of design §6.4: the
// listener evidence is complete when the used section is the last listeners
// section of the dump, it decoded, and none of its entries was skipped. It
// returns false and the reason otherwise. Every valid entry of the used
// section stays evidence when it is incomplete: a listener with error_state
// is still a finding.
func ListenerEvidence(s ListenerSections) (bool, Reason) {
	switch {
	case s.Last < 0:
		return false, ReasonListenersMissing
	case s.Used < 0:
		return false, ReasonListenersUndecodable
	case s.Used != s.Last:
		return false, ReasonListenersFallback
	case !s.Decoded:
		return false, ReasonListenersUndecodable
	case s.Skipped > 0:
		return false, ReasonListenersSkipped
	}
	return true, ""
}
