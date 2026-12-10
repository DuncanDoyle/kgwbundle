package kgwbundle

import (
	"slices"
	"strings"
)

// Record is one manifest item, reconciled with the archive members.
type Record struct {
	Item
	// Committed marks the record whose member is in the archive: the first
	// ok record of its path whose member exists with the recorded size.
	Committed bool
	// Consistent is false for an ok record that is not committed: its member
	// is missing, has another size, or another record of the path commits it.
	// Records that are not ok claim no member and are consistent.
	Consistent bool
	// Truncated means the writer cut the item: its member ends with the
	// truncation line, or its reason starts with "truncated: ".
	Truncated bool
	// Membership is how the record relates to the list outcomes: part of a
	// valid list, an independent read, or unknown.
	Membership ListMembership
}

// Omissions are the manifest's counts of entries cut to bound it.
type Omissions struct {
	Items, Replicas, Collectors int
	// Lists and Found count list outcomes and found installs cut; a
	// malformed counter reads 0 here, and its fact is unknown.
	Lists, Found int
	// Truncated marks a minimal or placeholder manifest.
	Truncated   bool
	MemberLimit MemberLimit
}

// Bundle is a bundle read by Read. Its methods return shared data, which
// callers must not modify.
type Bundle struct {
	root      string
	manifest  Manifest
	meta      map[string]MetaState
	metaData  map[string][]byte
	payload   map[string][]byte
	records   map[string][]Record
	committed map[string]int
	unlisted  []string
	redacted  map[string]RedactedFile
	// badRedacted are the paths whose redactions.json entry is malformed
	// or listed twice.
	badRedacted map[string]bool
	// replicas indexes the inventory for the evidence rule's join.
	replicas map[replicaKey]bool
	// lists are the valid list outcomes, listByID their index; listByID is
	// nil when the bundle has no usable list facts.
	lists    []List
	listByID map[string]int
}

// newBundle decodes the metadata of a and reconciles its manifest items with
// its payload members.
func newBundle(a archive) (*Bundle, error) {
	mdata, ok := a.meta[ManifestFile]
	m, ms, err := decodeManifest(mdata, ok)
	if err != nil {
		return nil, err
	}
	b := &Bundle{
		root: a.root, manifest: m, metaData: a.meta, payload: a.payload,
		meta:    map[string]MetaState{ManifestFile: ms},
		records: map[string][]Record{}, committed: map[string]int{},
		replicas: make(map[replicaKey]bool, len(m.Replicas)),
	}
	for _, r := range m.Replicas {
		b.replicas[replicaKey{r.Namespace, r.Pod, r.UID}] = true
	}
	rd, ok := a.meta[RedactionsFile]
	b.meta[RedactionsFile], b.redacted, b.badRedacted = redactionsState(rd, ok)
	for _, name := range []string{ErrorsFile, RunLogFile} {
		d, ok := a.meta[name]
		b.meta[name] = textState(name, d, ok)
	}
	b.listByID, b.lists = indexLists(m)
	for _, it := range m.Items {
		r := Record{Item: it, Consistent: true, Truncated: strings.HasPrefix(it.Reason, truncatedReason),
			Membership: membership(it, b.listByID)}
		if it.Status == ItemOK {
			_, taken := b.committed[it.Path]
			data, has := a.payload[it.Path]
			r.Committed = !taken && has && int64(len(data)) == it.Size
			r.Consistent = r.Committed
			if r.Committed {
				b.committed[it.Path] = len(b.records[it.Path])
				r.Truncated = r.Truncated || endsTruncated(data)
			}
		}
		b.records[it.Path] = append(b.records[it.Path], r)
	}
	for p := range a.payload {
		if _, ok := b.committed[p]; !ok {
			b.unlisted = append(b.unlisted, p)
		}
	}
	slices.Sort(b.unlisted)
	for _, rs := range b.records {
		for _, r := range rs {
			// Only an error record that names the list links it to a fallback.
			if r.Membership == MembershipList && r.Status != ItemOK {
				l := &b.lists[b.listByID[r.List]]
				l.Fallback = l.Outcome.fallback()
			}
		}
	}
	for p, i := range b.committed {
		r := b.records[p][i]
		if r.Membership == MembershipList && !r.Truncated {
			l := &b.lists[b.listByID[r.List]]
			l.Members = append(l.Members, p)
		}
	}
	for i := range b.lists {
		slices.Sort(b.lists[i].Members)
	}
	return b, nil
}

// RedactionsPartial reports whether a valid redactions.json lists some file
// only in part: an entry with findingsOmitted above zero, or a malformed or
// repeated entry. Whole files cut are MetaState.Clipped instead.
func (b *Bundle) RedactionsPartial() bool {
	if len(b.badRedacted) > 0 {
		return true
	}
	for _, f := range b.redacted {
		if f.FindingsOmitted > 0 {
			return true
		}
	}
	return false
}

// Redacted returns the redactions.json entry of path, and false when the
// file is not listed, its entry is malformed or listed twice, or
// redactions.json is missing or invalid.
func (b *Bundle) Redacted(path string) (RedactedFile, bool) {
	f, ok := b.redacted[path]
	return f, ok
}

// Root returns the archive's root directory name.
func (b *Bundle) Root() string { return b.root }

// Manifest returns the decoded manifest.
func (b *Bundle) Manifest() Manifest { return b.manifest }

// Metadata returns the state of a format metadata file, and the zero
// MetaState for any other name.
func (b *Bundle) Metadata(name string) MetaState { return b.meta[name] }

// MetadataFile returns the bytes of a format metadata file, or nil when it
// is missing.
func (b *Bundle) MetadataFile(name string) []byte { return b.metaData[name] }

// Records returns every manifest record of path, in manifest order.
func (b *Bundle) Records(path string) []Record { return slices.Clone(b.records[path]) }

// Committed returns the committed record of path and its member bytes.
func (b *Bundle) Committed(path string) (Record, []byte, bool) {
	i, ok := b.committed[path]
	if !ok {
		return Record{}, nil, false
	}
	return b.records[path][i], b.payload[path], true
}

// Unlisted returns, sorted, the payload member paths that no record commits:
// members without a record, or whose ok record does not match them.
func (b *Bundle) Unlisted() []string { return slices.Clone(b.unlisted) }

// Collectors returns the manifest's collector outcomes.
func (b *Bundle) Collectors() []CollectorEntry { return b.manifest.Collectors }

// Omissions returns the manifest's omission counters.
func (b *Bundle) Omissions() Omissions {
	m := b.manifest
	return Omissions{Items: m.ItemsOmitted, Replicas: m.ReplicasOmitted, Collectors: m.CollectorsOmitted,
		Lists: m.ListsOmitted, Found: m.Scope.FoundOmitted, Truncated: m.Truncated, MemberLimit: m.MemberLimit}
}

// Finalization returns the manifest's finalization state: "complete", or
// why the writer stopped early.
func (b *Bundle) Finalization() string { return b.manifest.Finalization }
