package kgwbundle

import (
	"testing"
)

// TestDumpEvidence applies the replica evidence rule to one replica's config
// dump in turn.
func TestDumpEvidence(t *testing.T) {
	const path = "proxies/gw/p-0/config_dump.json"
	dump := []byte(`{"configs":[]}`)
	rep := Replica{Namespace: "gw", Pod: "p-0", UID: "u-1", Role: "proxy", Identity: "annotation"}
	src := Source{Namespace: "gw", Pod: "p-0", UID: "u-1", Operation: OpConfigDumpEDS, Identity: "verified"}
	ok := Item{Path: path, Size: int64(len(dump)), ContentType: "config-dump", Source: src, Status: ItemOK}
	with := func(f func(*Item)) Item {
		it := ok
		f(&it)
		return it
	}
	yes, no := "true", "false"
	noUID := Replica{Namespace: "gw", Pod: "p-0", Role: "proxy"}
	other := Replica{Namespace: "gw", Pod: "p-0", UID: "u-9", Role: "proxy"}
	cases := []struct {
		name      string
		items     []Item
		member    []byte
		flags     []FlagValue
		inventory []Replica // nil means {rep}
		replica   *Replica  // nil means rep
		want      Reason
		endpoints bool
	}{
		{name: "usable", items: []Item{ok}, member: dump, want: "", endpoints: true},
		{name: "usable with a dropped duplicate", items: []Item{ok, {Path: path, Status: ItemDropped, Reason: "duplicate path"}}, member: dump, endpoints: true},
		{name: "no endpoints flag", items: []Item{ok}, member: dump, flags: []FlagValue{{Name: "no-endpoints", Value: &yes}}},
		{name: "no endpoints flag by name", items: []Item{ok}, member: dump, flags: []FlagValue{{Name: "no-endpoints"}}},
		{name: "no endpoints flag false", items: []Item{ok}, member: dump, flags: []FlagValue{{Name: "no-endpoints", Value: &no}}, endpoints: true},
		{name: "plain dump", items: []Item{with(func(it *Item) { it.Source.Operation = OpConfigDump })}, member: dump},
		{name: "no record", want: ReasonNoRecord},
		{name: "denied", items: []Item{{Path: path, Source: Source{Namespace: "gw", Pod: "p-0", UID: "u-1"}, Status: ItemDenied, Reason: "403"}}, want: ReasonNotCommitted},
		{name: "dropped at its cap", items: []Item{{Path: path, Status: ItemDropped, Reason: "size cap"}}, want: ReasonNotCommitted},
		{name: "member missing", items: []Item{ok}, want: ReasonInconsistent},
		{name: "member size differs", items: []Item{ok}, member: []byte(`{}`), want: ReasonInconsistent},
		{name: "truncated", items: []Item{with(func(it *Item) { it.Reason = "truncated: size cap" })}, member: dump, want: ReasonTruncated},
		{name: "UID mismatch", items: []Item{with(func(it *Item) { it.Source.UID = "u-2" })}, member: dump, want: ReasonSourceMismatch},
		{name: "Pod mismatch", items: []Item{with(func(it *Item) { it.Source.Pod = "p-1" })}, member: dump, want: ReasonSourceMismatch},
		{name: "no UID", items: []Item{with(func(it *Item) { it.Source.UID = "" })}, member: dump, replica: &noUID, inventory: []Replica{noUID}, want: ReasonSourceMismatch},
		{name: "identity changed", items: []Item{with(func(it *Item) { it.Source.Identity = "changed" })}, member: dump, want: ReasonIdentityNotVerified},
		{name: "identity gone", items: []Item{with(func(it *Item) { it.Source.Identity = "gone" })}, member: dump, want: ReasonIdentityNotVerified},
		{name: "identity empty", items: []Item{with(func(it *Item) { it.Source.Identity = "" })}, member: dump, want: ReasonIdentityNotVerified},
		{name: "replica not inventoried", items: []Item{ok}, member: dump, replica: &other, want: ReasonNotInventoried},
		{name: "empty inventory", items: []Item{ok}, member: dump, inventory: []Replica{}, want: ReasonNotInventoried},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			inv, r := []Replica{rep}, rep
			if tc.inventory != nil {
				inv = tc.inventory
			}
			if tc.replica != nil {
				r = *tc.replica
			}
			es := metadata(t, Manifest{FormatVersion: 1, Flags: tc.flags, Replicas: inv, Items: tc.items})
			if tc.member != nil {
				es = append(es, file(path, tc.member))
			}
			d, reason := DumpEvidence(mustRead(t, tgz(t, es...)), r)
			if reason != tc.want {
				t.Fatalf("reason %q, want %q", reason, tc.want)
			}
			if d.Path != path || d.Usable != (tc.want == "") || d.EndpointsCaptured != tc.endpoints {
				t.Errorf("dump %+v, want usable %v and endpoints %v", d, tc.want == "", tc.endpoints)
			}
			if d.Usable && (string(d.Data) != string(dump) || !d.Record.Committed) {
				t.Errorf("usable dump: data %q, record %+v", d.Data, d.Record)
			}
			if !d.Usable && d.Data != nil {
				t.Errorf("unusable dump has data %q", d.Data)
			}
		})
	}
}

// TestListenerEvidence applies the listener section rule of §6.4 to the
// section facts of a parser.
func TestListenerEvidence(t *testing.T) {
	cases := []struct {
		name string
		s    ListenerSections
		want Reason
	}{
		{"one decoded section", ListenerSections{Used: 0, Last: 0, Decoded: true}, ""},
		{"last of two, earlier one malformed", ListenerSections{Used: 2, Last: 2, Decoded: true}, ""},
		{"no listeners section", ListenerSections{Used: -1, Last: -1}, ReasonListenersMissing},
		{"no section decoded", ListenerSections{Used: -1, Last: 0}, ReasonListenersUndecodable},
		{"used section did not decode", ListenerSections{Used: 1, Last: 1}, ReasonListenersUndecodable},
		{"fallback to an earlier section", ListenerSections{Used: 0, Last: 1, Decoded: true}, ReasonListenersFallback},
		{"fallback with skipped entries", ListenerSections{Used: 0, Last: 1, Decoded: true, Skipped: 1}, ReasonListenersFallback},
		{"skipped entry", ListenerSections{Used: 0, Last: 0, Decoded: true, Skipped: 2}, ReasonListenersSkipped},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			complete, reason := ListenerEvidence(tc.s)
			if reason != tc.want || complete != (tc.want == "") {
				t.Errorf("ListenerEvidence(%+v) = %v, %q; want %q", tc.s, complete, reason, tc.want)
			}
		})
	}
}
