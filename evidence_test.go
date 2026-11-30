package kgwbundle

import (
	"errors"
	"strings"
	"testing"
)

// TestDumpEvidence applies the replica evidence rule to one replica's config
// dump in turn.
func TestDumpEvidence(t *testing.T) {
	const path = "proxies/gw/p-0/config_dump.json"
	dump := []byte(`{"configs":[]}`)
	rep := Replica{Namespace: "gw", Pod: "p-0", UID: "u-1", Role: "proxy", Identity: "annotation"}
	src := Source{Namespace: "gw", Pod: "p-0", UID: "u-1", Operation: OpConfigDumpEDS, Identity: "verified"}
	ok := Item{Path: path, Size: int64(len(dump)), ContentType: ContentConfigDump, Source: src, Status: ItemOK}
	with := func(f func(*Item)) Item {
		it := ok
		f(&it)
		return it
	}
	yes, no := "true", "false"
	noUID := Replica{Namespace: "gw", Pod: "p-0", Role: "proxy"}
	other := Replica{Namespace: "gw", Pod: "p-0", UID: "u-9", Role: "proxy"}
	sibling := Replica{Namespace: "gw", Pod: "p-1", UID: "u-2", Role: "proxy"}
	cases := []struct {
		name      string
		items     []Item
		member    []byte
		flags     []FlagValue
		inventory []Replica // nil means {rep}
		replica   *Replica  // nil means rep
		want      Reason
		rule      error // the pre-check rule Err wraps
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
		{name: "UID mismatch", items: []Item{with(func(it *Item) { it.Source.UID = "u-2" })}, member: dump, want: ReasonSourceNotInventoried},
		{name: "Pod mismatch", items: []Item{with(func(it *Item) { it.Source.Pod = "p-1" })}, member: dump, want: ReasonSourceNotInventoried},
		{name: "no UID", items: []Item{with(func(it *Item) { it.Source.UID = "" })}, member: dump, replica: &noUID, inventory: []Replica{noUID}, want: ReasonSourceNotInventoried},
		{name: "source is another inventoried replica", items: []Item{with(func(it *Item) { it.Source.Pod, it.Source.UID = "p-1", "u-2" })},
			member: dump, inventory: []Replica{rep, sibling}, want: ReasonSourceMismatch},
		{name: "identity changed", items: []Item{with(func(it *Item) { it.Source.Identity = "changed" })}, member: dump, want: ReasonIdentityNotVerified},
		{name: "identity gone", items: []Item{with(func(it *Item) { it.Source.Identity = "gone" })}, member: dump, want: ReasonIdentityNotVerified},
		{name: "identity empty", items: []Item{with(func(it *Item) { it.Source.Identity = "" })}, member: dump, want: ReasonIdentityNotVerified},
		{name: "replica not inventoried", items: []Item{ok}, member: dump, replica: &other, want: ReasonNotInventoried},
		{name: "empty inventory", items: []Item{ok}, member: dump, inventory: []Replica{}, want: ReasonNotInventoried},
		{name: "dump at the depth limit", items: []Item{with(func(it *Item) { it.Size = int64(len(nested(DefaultDumpLimits.MaxDepth))) })},
			member: nested(DefaultDumpLimits.MaxDepth), endpoints: true},
		{name: "dump past the depth limit", items: []Item{with(func(it *Item) { it.Size = int64(len(nested(DefaultDumpLimits.MaxDepth + 1))) })},
			member: nested(DefaultDumpLimits.MaxDepth + 1), want: ReasonUndecodable, rule: ErrDepth},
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
			if d.Usable && (string(d.Data) != string(tc.member) || !d.Record.Committed) {
				t.Errorf("usable dump: data %q, record %+v", d.Data, d.Record)
			}
			if !d.Usable && d.Data != nil {
				t.Errorf("unusable dump has data %q", d.Data)
			}
			if (tc.rule == nil) != (d.Err == nil) || tc.rule != nil && !errors.Is(d.Err, tc.rule) {
				t.Errorf("err %v, want %v", d.Err, tc.rule)
			}
		})
	}
}

// nested is a config dump whose configs list holds arrays nested to depth
// in all.
func nested(depth int) []byte {
	return []byte(`{"configs":` + strings.Repeat("[", depth-1) + strings.Repeat("]", depth-1) + `}`)
}

// TestItemEvidence applies the evidence rule to items with and without a Pod
// source: a Pod-sourced item must join an inventoried replica by namespace,
// Pod and UID, with identity verified.
func TestItemEvidence(t *testing.T) {
	const (
		metrics = "controller/ns/c-0/metrics.txt"
		route   = "resources/gateway.networking.k8s.io/HTTPRoute/ns/r.yaml"
	)
	body, cut := []byte("up 1\n"), []byte("up 1\n[kgwctl: truncated: size cap]\n")
	ctrl := Replica{Namespace: "ns", Pod: "c-0", UID: "u-1", Role: "controller"}
	pod := Source{Namespace: "ns", Pod: "c-0", UID: "u-1", Operation: "metrics", Identity: "verified"}
	item := func(path string, src Source, f func(*Item)) Item {
		it := Item{Path: path, Size: int64(len(body)), ContentType: ContentPrometheus, Source: src, Status: ItemOK}
		if f != nil {
			f(&it)
		}
		return it
	}
	cases := []struct {
		name   string
		item   *Item // nil means no record
		member []byte
		want   Reason
	}{
		{"Pod source joins the inventory", new(item(metrics, pod, nil)), body, ""},
		{"no Pod source", new(item(route, Source{Namespace: "ns"}, nil)), body, ""},
		{"no record", nil, nil, ReasonNoRecord},
		{"not committed", new(item(metrics, pod, func(it *Item) { it.Status, it.Size = ItemFailed, 0 })), nil, ReasonNotCommitted},
		{"inconsistent", new(item(metrics, pod, nil)), []byte("x"), ReasonInconsistent},
		{"truncated member", new(item(metrics, pod, func(it *Item) { it.Size = int64(len(cut)) })), cut, ReasonTruncated},
		{"truncated reason", new(item(metrics, pod, func(it *Item) { it.Reason = "truncated: sealed" })), body, ReasonTruncated},
		{"truncated without a Pod source", new(item(route, Source{}, func(it *Item) { it.Reason = "truncated: sealed" })), body, ReasonTruncated},
		{"UID not inventoried", new(item(metrics, Source{Namespace: "ns", Pod: "c-0", UID: "u-2", Identity: "verified"}, nil)), body, ReasonSourceNotInventoried},
		{"no UID", new(item(metrics, Source{Namespace: "ns", Pod: "c-0", Identity: "verified"}, nil)), body, ReasonSourceNotInventoried},
		{"namespace differs", new(item(metrics, Source{Namespace: "other", Pod: "c-0", UID: "u-1", Identity: "verified"}, nil)), body, ReasonSourceNotInventoried},
		{"identity changed", new(item(metrics, Source{Namespace: "ns", Pod: "c-0", UID: "u-1", Identity: "changed"}, nil)), body, ReasonIdentityNotVerified},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			m := Manifest{FormatVersion: 1, Replicas: []Replica{ctrl}}
			path := metrics
			if tc.item != nil {
				m.Items, path = []Item{*tc.item}, tc.item.Path
			}
			es := metadata(t, m)
			if tc.member != nil {
				es = append(es, file(path, tc.member))
			}
			ev, reason := ItemEvidence(mustRead(t, tgz(t, es...)), path)
			if reason != tc.want || ev.Usable != (tc.want == "") || ev.Path != path {
				t.Fatalf("ItemEvidence = %+v, %q; want %q", ev, reason, tc.want)
			}
			if ev.Usable != (ev.Data != nil) {
				t.Errorf("usable %v with data %q", ev.Usable, ev.Data)
			}
		})
	}
}

// TestDecodeEvidence decodes a usable item through the shared limits of its
// content type. A payload over the limits makes the item unusable, never the
// archive unreadable (R11).
func TestDecodeEvidence(t *testing.T) {
	var bomb strings.Builder
	bomb.WriteString("a: &a [x]\nb: [")
	for i := range 101 {
		if i > 0 {
			bomb.WriteString(", ")
		}
		bomb.WriteString("*a")
	}
	bomb.WriteString("]\n")
	deep := strings.Repeat("[", 200) + strings.Repeat("]", 200)
	cases := []struct {
		name, ctype, expect, body string
		want                      Reason
		rule                      error
		decoded                   bool
	}{
		{"object", ContentObject, ContentObject, "kind: HTTPRoute\n", "", nil, true},
		{"YAML aliases", ContentObject, ContentObject, bomb.String(), ReasonUndecodable, ErrAliases, false},
		{"YAML one alias", ContentObject, ContentObject, "a: &a x\nb: *a\n", ReasonUndecodable, ErrAliases, false},
		{"YAML anchor", ContentObject, ContentObject, "a: &a x\n", ReasonUndecodable, ErrAliases, false},
		{"YAML aliased binary", ContentObject, ContentObject, "a: &a !!binary aGVsbG8=\nb: [*a, *a]\n", ReasonUndecodable, ErrAliases, false},
		{"YAML not valid", ContentObject, ContentObject, "a: [\n", ReasonUndecodable, nil, false},
		{"json", ContentJSON, ContentJSON, `{"kind":"x"}`, "", nil, true},
		{"deep JSON", ContentJSON, ContentJSON, deep, ReasonUndecodable, ErrDepth, false},
		{"JSON recorded, object expected", ContentJSON, ContentObject, `{"kind":"x"}`, ReasonContentType, nil, false},
		{"object recorded, JSON expected", ContentObject, ContentJSON, "kind: x\n", ReasonContentType, nil, false},
		{"unknown content type recorded", "yaml", ContentObject, "kind: x\n", ReasonContentType, nil, false},
		{"config dump has no shared decoder", ContentConfigDump, ContentConfigDump, deep, ReasonNoDecoder, nil, false},
		{"text has no shared decoder", ContentText, ContentText, "a: [\n", ReasonNoDecoder, nil, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			const path = "x/item"
			m := Manifest{FormatVersion: 1, Items: []Item{{Path: path, Size: int64(len(tc.body)), ContentType: tc.ctype, Status: ItemOK}}}
			b := mustRead(t, tgz(t, append(metadata(t, m), file(path, []byte(tc.body)))...))
			var v any
			ev, reason := DecodeEvidence(b, path, tc.expect, &v)
			if reason != tc.want || ev.Usable != (tc.want == "") {
				t.Fatalf("DecodeEvidence = %+v, %q; want %q", ev, reason, tc.want)
			}
			if tc.want != "" && (ev.Err == nil) != (tc.want != ReasonUndecodable) || tc.want != "" && ev.Data != nil {
				t.Errorf("unusable item: err %v, data %q", ev.Err, ev.Data)
			}
			if tc.rule != nil && !errors.Is(ev.Err, tc.rule) {
				t.Errorf("err %v, want %v", ev.Err, tc.rule)
			}
			if (v != nil) != tc.decoded {
				t.Errorf("decoded %v, want %v", v, tc.decoded)
			}
		})
	}
	// Not committed: the rule's reason, no decode error.
	b := mustRead(t, tgz(t, metadata(t, Manifest{FormatVersion: 1})...))
	if ev, reason := DecodeEvidence(b, "x/item", ContentObject, new(any)); reason != ReasonNoRecord || ev.Err != nil {
		t.Errorf("no record: %+v, %q", ev, reason)
	}
}

// TestListenerEvidence applies the listener section rule of §6.4 to the
// section facts of a parser: eligibility and completeness are separate.
func TestListenerEvidence(t *testing.T) {
	cases := []struct {
		name     string
		s        ListenerSections
		eligible bool
		want     Reason
	}{
		{"one decoded section", ListenerSections{Used: 0, Last: 0, Decoded: true}, true, ""},
		{"last of two, earlier one malformed", ListenerSections{Used: 2, Last: 2, Decoded: true}, true, ""},
		{"skipped entry", ListenerSections{Used: 0, Last: 0, Decoded: true, Skipped: 2}, true, ReasonListenersSkipped},
		{"no listeners section", ListenerSections{Used: -1, Last: -1}, false, ReasonListenersMissing},
		{"no section decoded", ListenerSections{Used: -1, Last: 0}, false, ReasonListenersUndecodable},
		{"used section did not decode", ListenerSections{Used: 1, Last: 1}, false, ReasonListenersUndecodable},
		{"fallback to an earlier section", ListenerSections{Used: 0, Last: 1, Decoded: true}, false, ReasonListenersFallback},
		{"fallback with skipped entries", ListenerSections{Used: 0, Last: 1, Decoded: true, Skipped: 1}, false, ReasonListenersFallback},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			v := ListenerEvidence(tc.s)
			if v.Eligible != tc.eligible || v.Reason != tc.want || v.Complete != (tc.want == "") {
				t.Errorf("ListenerEvidence(%+v) = %+v; want eligible %v, reason %q", tc.s, v, tc.eligible, tc.want)
			}
		})
	}
}
