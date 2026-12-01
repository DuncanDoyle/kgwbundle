package kgwbundle

import "strconv"

// The evidence rule (design §4.3, R7, §6.4). An item is evidence only when it
// is the committed record of its path (so its member is consistent) and it is
// not truncated. An item whose source names a Pod must also join a replica of
// the manifest's inventory by namespace, Pod and UID, with identity
// "verified". Identity "verified" alone is not enough: a Pod replaced during
// the capture has the old UID in the inventory. Items without a Pod source
// (resources, workloads, the check report) have no identity to verify.
//
// ItemEvidence applies the rule to any item, DumpEvidence to a proxy
// replica's config dump, and DecodeEvidence adds the shared payload decode.
// Committed stays the raw reconciliation, for coverage.
//
// The module does not parse Envoy configuration. ListenerEvidence applies the
// listener section rule to the facts a consumer's parser reports.

// Reason says why evidence is not usable or not complete; empty means it is.
type Reason string

// Reasons of ItemEvidence, DecodeEvidence and DumpEvidence.
const (
	// ReasonNotInventoried means the manifest's inventory has no replica with
	// the namespace, Pod and UID DumpEvidence was given.
	ReasonNotInventoried Reason = "replica not in the inventory"
	// ReasonNoRecord means the manifest has no record of the path.
	ReasonNoRecord Reason = "no record"
	// ReasonNotCommitted means no record of the path is ok, for example a
	// denied, failed or dropped capture.
	ReasonNotCommitted Reason = "not committed"
	// ReasonInconsistent means an ok record has no member of its size.
	ReasonInconsistent Reason = "inconsistent"
	// ReasonTruncated means the writer cut the item.
	ReasonTruncated Reason = "truncated"
	// ReasonSourceNotInventoried means the item's source names a Pod that is
	// no replica of the inventory by namespace, Pod and UID, or has no UID.
	ReasonSourceNotInventoried Reason = "source is not an inventoried replica"
	// ReasonSourceMismatch means a config dump's source is another inventoried
	// replica than the one DumpEvidence was given.
	ReasonSourceMismatch Reason = "source is not the replica"
	// ReasonIdentityNotVerified means the source Pod was not verified as the
	// same Pod after the capture: it changed, is gone or could not be re-read.
	ReasonIdentityNotVerified Reason = "identity not verified"
	// ReasonUndecodable means the member failed the shared bounded decode of
	// its content type (DecodeEvidence), or a config dump failed the shared
	// structural pre-check (DumpEvidence).
	ReasonUndecodable Reason = "payload did not decode within the limits"
	// ReasonContentType means the item's recorded content type is not the
	// one the caller of DecodeEvidence expects.
	ReasonContentType Reason = "unexpected content type"
	// ReasonNoDecoder means DecodeEvidence has no shared decoder for the
	// content type, so it cannot vouch for the member's structure.
	ReasonNoDecoder Reason = "no shared decoder for the content type"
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

// identityVerified is the Source.Identity of a Pod verified after its capture.
const identityVerified = "verified"

// Evidence is an item as the evidence rule found it.
type Evidence struct {
	// Path is the item's path. Records(Path) has every record of it, for
	// coverage.
	Path string
	// Record is the committed record; zero when there is none.
	Record Record
	// Data is the member's bytes when the item is usable, else nil.
	Data []byte
	// Usable means the item is evidence.
	Usable bool
	// Err is the error behind ReasonUndecodable (a decode limit or syntax
	// error) or ReasonInvalidPayload (wraps ErrInvalidPayload), else nil.
	Err error
}

// ItemEvidence applies the evidence rule to the item at path. It returns the
// item and an empty Reason when the item is usable, else why not.
func ItemEvidence(b *Bundle, path string) (Evidence, Reason) {
	ev, reason := committedEvidence(b, path)
	if reason != "" {
		return ev, reason
	}
	if src := ev.Record.Source; src.Pod != "" {
		if src.UID == "" || !b.inventoried(Replica{Namespace: src.Namespace, Pod: src.Pod, UID: src.UID}) {
			return ev, ReasonSourceNotInventoried
		}
		if src.Identity != identityVerified {
			return ev, ReasonIdentityNotVerified
		}
	}
	ev.Data, ev.Usable = b.payload[path], true
	return ev, ""
}

// committedEvidence checks the record part of the rule: committed, so
// consistent, and not truncated.
func committedEvidence(b *Bundle, path string) (Evidence, Reason) {
	ev := Evidence{Path: path}
	r, _, ok := b.Committed(path)
	if !ok {
		rs := b.records[path]
		for _, rec := range rs {
			if rec.Status == ItemOK {
				return ev, ReasonInconsistent
			}
		}
		if len(rs) == 0 {
			return ev, ReasonNoRecord
		}
		return ev, ReasonNotCommitted
	}
	ev.Record = r
	if r.Truncated {
		return ev, ReasonTruncated
	}
	return ev, ""
}

// DecodeEvidence applies ItemEvidence to path and decodes a usable item's
// member into v with DecodePayload, for a caller that expects contentType.
// The item is unusable, a coverage gap like any other, with
// ReasonContentType when its recorded content type is another, with
// ReasonNoDecoder when DecodePayload has no decoder for it, and with
// ReasonUndecodable, the error in Evidence.Err, when its member fails the
// decode. The archive stays readable in each case.
func DecodeEvidence(b *Bundle, path, contentType string, v any) (Evidence, Reason) {
	ev, reason := ItemEvidence(b, path)
	if reason != "" {
		return ev, reason
	}
	if ev.Record.ContentType != contentType {
		ev.Data, ev.Usable = nil, false
		return ev, ReasonContentType
	}
	decoded, err := DecodePayload(contentType, ev.Data, v)
	switch {
	case err != nil:
		ev.Data, ev.Usable, ev.Err = nil, false, err
		return ev, ReasonUndecodable
	case !decoded:
		ev.Data, ev.Usable = nil, false
		return ev, ReasonNoDecoder
	}
	return ev, ""
}

// Dump is a replica's config dump as DumpEvidence found it.
type Dump struct {
	Evidence
	// EndpointsCaptured records the capture mode of a usable dump: it was
	// requested with endpoints (include_eds) and the bundle was not taken
	// with --no-endpoints. It does not promise an endpoints section, which
	// Envoy leaves out when it has none. False for an unusable dump.
	EndpointsCaptured bool
}

// ConfigDumpPath returns the path of a proxy replica's config dump.
func ConfigDumpPath(namespace, pod string) string {
	return "proxies/" + namespace + "/" + pod + "/config_dump.json"
}

// DumpEvidence applies the evidence rule to replica's config dump, and
// requires its source to be that replica. It returns the dump and an empty
// Reason when the dump is usable, else why not.
//
// The module does not decode a config dump. A dump that fails the shared
// structural pre-check, ScanJSON with DefaultDumpLimits, is unusable with
// ReasonUndecodable and the error in Err. A usable dump's bytes go to the
// consumer's Envoy parser as they are; a dump that parser cannot read shows
// in its ListenerSections, so ListenerEvidence makes it a gap, never an
// archive rejection.
func DumpEvidence(b *Bundle, replica Replica) (Dump, Reason) {
	path := ConfigDumpPath(replica.Namespace, replica.Pod)
	if !b.inventoried(replica) {
		return Dump{Evidence: Evidence{Path: path}}, ReasonNotInventoried
	}
	ev, reason := ItemEvidence(b, path)
	d := Dump{Evidence: ev}
	if reason != "" {
		return d, reason
	}
	if src := ev.Record.Source; src.Namespace != replica.Namespace || src.Pod != replica.Pod || src.UID != replica.UID {
		d.Data, d.Usable = nil, false
		return d, ReasonSourceMismatch
	}
	if err := ScanJSON(d.Data, DefaultDumpLimits); err != nil {
		d.Data, d.Usable, d.Err = nil, false, err
		return d, ReasonUndecodable
	}
	d.EndpointsCaptured = ev.Record.Source.Operation == OpConfigDumpEDS && !noEndpoints(b.manifest)
	return d, ""
}

// replicaKey is the namespace, Pod and UID join of the evidence rule.
type replicaKey struct{ namespace, pod, uid string }

// inventoried reports whether the manifest's inventory has r by namespace,
// Pod and UID.
func (b *Bundle) inventoried(r Replica) bool {
	return b.replicas[replicaKey{r.Namespace, r.Pod, r.UID}]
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

// ListenerVerdict is what ListenerEvidence decides for one config dump.
type ListenerVerdict struct {
	// Eligible means the valid entries of the used section count as
	// evidence: it is the last listeners section of the dump and it decoded.
	// A listener with error_state among them is a finding, even when other
	// entries were skipped. When false, no entry counts, not even an error
	// from an earlier section the parser fell back to.
	Eligible bool
	// Complete means Eligible and no entry of the used section was skipped.
	// Incomplete listener evidence is a gap.
	Complete bool
	// Reason says why the evidence is not complete; empty when it is.
	Reason Reason
}

// ListenerEvidence applies the listener section rule of design §6.4 to the
// facts s. Eligibility and completeness are separate results: a skipped
// entry leaves the rest of a last, decoded section eligible but makes it
// incomplete, while a fallback to an earlier section is neither.
func ListenerEvidence(s ListenerSections) ListenerVerdict {
	switch {
	case s.Last < 0:
		return ListenerVerdict{Reason: ReasonListenersMissing}
	case s.Used < 0:
		return ListenerVerdict{Reason: ReasonListenersUndecodable}
	case s.Used != s.Last:
		return ListenerVerdict{Reason: ReasonListenersFallback}
	case !s.Decoded:
		return ListenerVerdict{Reason: ReasonListenersUndecodable}
	case s.Skipped > 0:
		return ListenerVerdict{Eligible: true, Reason: ReasonListenersSkipped}
	}
	return ListenerVerdict{Eligible: true, Complete: true}
}
