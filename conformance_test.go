package kgwbundle

import (
	"bytes"
	"cmp"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

// update rewrites the conformance summaries and the hostile archives.
var update = flag.Bool("update", false, "rewrite testdata/conformance summaries and hostile archives")

const (
	writerDir  = "testdata/conformance/writer"
	hostileDir = "testdata/conformance/hostile"
	payloadDir = "testdata/conformance/payload"
	readerDir  = "testdata/conformance/reader"
	// maxRecords caps the records a summary lists; the rest are counted.
	maxRecords = 100
	// maxHostileSize keeps large hostile archives out of the fixtures.
	maxHostileSize = 64 << 10
)

// writerFixture is a writer-produced archive in writerDir. listeners are the
// section facts an Envoy parser must report for http-a's dump, if usable.
type writerFixture struct {
	name, intent string
	listeners    *ListenerSections
}

// facts is the ListenerSections of a dump with one listeners section first.
var facts = &ListenerSections{Used: 0, Last: 0, Decoded: true}

var writerFixtures = []writerFixture{
	{"clean", "Every record ok: one proxy replica with an active listener and its routes.", facts},
	{"no-endpoints", "Otherwise clean, taken with --no-endpoints: no EDS section and no clusters.txt.", facts},
	{"reader-role-only", "pods/log and pods/portforward denied: logs, server info and admin captures are denied.", nil},
	{"listener-error-state", "An active listener with error_state: it kept serving after a rejected update.", facts},
	{"rejected-listener", "A listener with only error_state: Envoy rejected it.", facts},
	{"listener-section-empty", "A listeners section without listeners.", facts},
	{"listener-section-missing", "No listeners section; a routes section only.", &ListenerSections{Used: -1, Last: -1}},
	{"listener-section-undecodable", "The only listeners section has dynamic_listeners as a string.", &ListenerSections{Used: -1, Last: 0}},
	{"listener-null-entries", "A null static and a null dynamic listener entry next to valid ones.", &ListenerSections{Used: 0, Last: 0, Decoded: true, Skipped: 2}},
	{"listener-last-section-fails", "Two listeners sections; the last does not decode, and a parser does not fall back to the first.", &ListenerSections{Used: -1, Last: 1}},
	{"listener-earlier-section-malformed", "An earlier listeners section with a malformed entry, then a valid last section.", &ListenerSections{Used: 1, Last: 1, Decoded: true}},
	{"listener-malformed-and-error-state", "One listeners section: a malformed entry and a listener with error_state.", &ListenerSections{Used: 0, Last: 0, Decoded: true, Skipped: 1}},
	{"dump-without-route-section", "A config dump with a listeners section and no routes section.", facts},
	{"dump-with-redactions", "A redacted header in the routes, and a token in a metrics label value.", facts},
	{"dropped-oversize-dump", "A config dump over the 64Mi cap, dropped by the writer.", nil},
	{"dump-too-deep", "A committed config dump nested past the dump pre-check depth: unusable, no parser sees it.", nil},
	{"truncated-ok-log", "A proxy log stream that failed after one line: ok and truncated.", facts},
	{"proxy-inventory-failed", "The proxy Pod list failed: no proxy replica in the inventory.", nil},
	{"proxy-list-empty", "A successful, empty proxy Pod list.", nil},
	{"cut-manifest", "A downstream collector with more failed items than the writer lists: items omitted.", facts},
	{"bounded-manifest", "Failed items with long paths that pass the manifest cap at --max-size 32Mi: the writer cuts the items list.", facts},
	{"partial-discovery", "Discovery reports batch/v1 stale: served.json lists it as a failure and the api collector is partial.", facts},
	{"outside-bound", "-n default with a route whose backend is in namespace backend: the scope names it, no item records it.", facts},
	{"identity-changed", "The proxy Pod was replaced during its capture: identity changed.", nil},
	{"install-selector-clipped", "A competing install with a 305-byte selector, clipped to 256: its scope is not whole.", facts},
	{"install-selector-omitted", "A competing install with 65 OR alternatives; the only match is omitted: its scope is not whole.", facts},
	{"install-match-all-competitor", "A competing install of another controller name with a match-all selector: whole.", facts},
	{"install-disjoint", "Two installs each watching one namespace, --install kgw-a: both found, one selected. Its routes have no status.", nil},
	{"install-overlap-other-names", "A competing install watching the Gateway's namespace, with another controller name.", facts},
	{"install-overlap-same-names", "A competing install watching the Gateway's namespace, with kgateway's controller name (KGWUI-009).", facts},
	{"install-rejected-candidate", "Detection rejected a candidate: no competitor can be ruled out.", facts},
	{"install-input-unavailable", "The detector's Pod list failed: detection incomplete, reason failed (KGWUI-008).", facts},
	{"install-mid-rollout", "A competing install at generation 2, observed 1: old Pods, one terminating, and a new one not Ready.", facts},
	{"install-pods-outside-watch", "A competing install whose Pod no detector watches: no Pods, scope from the template.", facts},
	{"install-pod-other-watch", "An acme Pod held only through kgateway's watch, attributed to the acme install.", facts},
	{"install-provider-scope", "An acme install whose scope comes from a registered provider.", facts},
	{"contract-024", "KGWUI-024 contract: the class, one claiming install, the Gateway, and a controller sample with the warm_withheld series.", facts},
	{"contract-024-control", "The KGWUI-024 contract fixture without the withheld series.", facts},
	{"downstream-collector", "A downstream collector writes an object: no list and no window; every built-in list is complete or filtered.", facts},
	{"check-compare", "A recorded KGWUI-005 with its compare key and reason.", nil},
	{"v0.2.x", "The clean bundle from a module v0.2.x writer: format 1 without the writer facts.", facts},
	{"v0.1.1", "A bundle from kgwctl v0.1.1: format 0.", facts},
}

// olderWriters are the writer fixtures from writers before the writer facts.
var olderWriters = []string{"v0.2.x", "v0.1.1"}

// withFindings are the writer fixtures whose recorded report holds findings
// on purpose; every other fixture has none, so no finding masks a gap.
var withFindings = map[string]bool{"install-disjoint": true, "install-overlap-same-names": true,
	"install-input-unavailable": true, "contract-024": true, "check-compare": true}

// summary is the expected reader result of one conformance archive.
type summary struct {
	Intent string `json:"intent"`
	// MaxTotal is ReadOptions.MaxTotal; zero means the default.
	MaxTotal int64 `json:"maxTotal,omitempty"`
	// Error is the text of the rule error Read returns, for a hostile archive.
	Error  string         `json:"error,omitempty"`
	Bundle *bundleSummary `json:"bundle,omitempty"`
}

type bundleSummary struct {
	Format       int                  `json:"format"`
	Build        string               `json:"build"`
	Finalization string               `json:"finalization"`
	Missing      []string             `json:"missing"`
	Metadata     map[string]metaJSON  `json:"metadata"`
	Omissions    omissionsJSON        `json:"omissions"`
	Collectors   []collectorJSON      `json:"collectors"`
	StatusCounts map[ItemStatus]int   `json:"statusCounts"`
	Records      []recordJSON         `json:"records"`
	Omitted      int                  `json:"recordsNotListed,omitempty"`
	Unlisted     []string             `json:"unlisted"`
	Replicas     []replicaJSON        `json:"replicas"`
	Listeners    *listenerSummaryJSON `json:"listeners,omitempty"`
	// Check is the committed check/check.json, as a consumer reads it.
	Check *checkJSON `json:"check,omitempty"`
	// API is what DecodeServed, DecodeCRDs and DecodeCheckProducer decide.
	API apiJSON `json:"api"`
	// Scope is the manifest's resolved scope, outsideBound included.
	Scope Scope `json:"scope"`
	// ProxyInventory is the manifest's proxy inventory outcome; null when absent.
	ProxyInventory *ProxyInventory `json:"proxyInventory"`
	// RedactionsPartial is Bundle.RedactionsPartial.
	RedactionsPartial bool `json:"redactionsPartial"`
	// Guarantees are the manifest's guarantees.
	Guarantees []string `json:"guarantees"`
	// Lists is one line per valid list outcome with what ProveList decides;
	// null when the bundle has no usable list facts.
	Lists []string `json:"lists"`
	// Detection is what InstallDetection and SelectorsWhole decide.
	Detection detectionJSON `json:"installDetection"`
	// Findings is one line per recorded finding, from DecodeCheckFindings.
	Findings []string `json:"findings,omitempty"`
}

// detectionJSON is the InstallDetection reason, or "usable", and the found
// installs, as namespace/deployment, whose discovery scope is whole.
type detectionJSON struct {
	Reason string   `json:"reason"`
	Whole  []string `json:"whole"`
}

// listLine is one list outcome and what ProveList decides, such as
// "l1 v1/pods namespace/a complete members 1/1: proven".
func listLine(b *Bundle, l List) string {
	o := l.Outcome
	gvr := o.Version + "/" + o.Resource
	if o.Group != "" {
		gvr = o.Group + "/" + gvr
	}
	domain := string(o.Domain)
	if o.Namespace != "" {
		domain += "/" + o.Namespace
	}
	status := string(o.Status)
	if o.Reason != "" {
		status += " " + string(o.Reason)
	}
	members := "-"
	if o.Members != nil {
		members = fmt.Sprintf("%d/%d", len(l.Members), *o.Members)
	}
	_, reason := b.ProveList(o.ID)
	s := fmt.Sprintf("%s %s %s %s members %s: %s", o.ID, gvr, domain, status, members, cmp.Or(string(reason), "proven"))
	if l.Fallback {
		s += ", fallback"
	}
	return s
}

// factsSummary fills the writer facts of s from b.
func factsSummary(b *Bundle, s *bundleSummary) {
	s.Guarantees = b.Manifest().Guarantees
	if lists, ok := b.Lists(); ok {
		s.Lists = []string{}
		for _, l := range lists {
			s.Lists = append(s.Lists, listLine(b, l))
		}
	}
	_, found, reason := b.InstallDetection()
	s.Detection = detectionJSON{Reason: cmp.Or(string(reason), "usable"), Whole: []string{}}
	for _, f := range found {
		if b.SelectorsWhole(f.Discovery) {
			s.Detection.Whole = append(s.Detection.Whole, f.Namespace+"/"+f.Deployment)
		}
	}
	fs, _, _ := DecodeCheckFindings(b)
	for _, f := range fs {
		s.Findings = append(s.Findings, fmt.Sprintf("%s %s %s compare %s", f.Install, f.Code, f.Severity, f.CompareState))
	}
}

// apiJSON is the typed JSON items as the module reads them; evidence is the
// reason, or "usable".
type apiJSON struct {
	Served struct {
		Evidence  string             `json:"evidence"`
		Resources int                `json:"resources"`
		Failures  []DiscoveryFailure `json:"failures"`
	} `json:"served"`
	CRDs struct {
		Evidence string `json:"evidence"`
		CRDs     []CRD  `json:"crds"`
	} `json:"crds"`
	Producer struct {
		Evidence string    `json:"evidence"`
		Producer *Producer `json:"producer"`
	} `json:"producer"`
}

// apiSummary reads the typed JSON items of b through the module.
func apiSummary(b *Bundle) apiJSON {
	var a apiJSON
	s, _, reason := DecodeServed(b)
	a.Served.Evidence, a.Served.Resources, a.Served.Failures = cmp.Or(string(reason), "usable"), len(s.Resources), s.Failures
	c, _, reason := DecodeCRDs(b)
	a.CRDs.Evidence, a.CRDs.CRDs = cmp.Or(string(reason), "usable"), c.CRDs
	p, _, reason := DecodeCheckProducer(b)
	a.Producer.Evidence, a.Producer.Producer = cmp.Or(string(reason), "usable"), p
	return a
}

// checkJSON is the part of a recorded check report that decides exit codes.
type checkJSON struct {
	// Incomplete are the report's inputs that were not ok, as written.
	Incomplete []json.RawMessage `json:"incomplete"`
	Installs   []struct {
		// UID is "recorded" when DecodeCheck reads the install UID, else Unknown.
		UID    string `json:"uid"`
		State  string `json:"state"`
		Counts struct {
			Error   int `json:"error"`
			Warning int `json:"warning"`
			Info    int `json:"info"`
		} `json:"counts"`
	} `json:"installs"`
}

// recordedCheck decodes the committed check report, or returns nil.
func recordedCheck(t *testing.T, b *Bundle) *checkJSON {
	t.Helper()
	_, data, ok := b.Committed("check/check.json")
	if !ok {
		return nil
	}
	var env struct {
		Item checkJSON `json:"item"`
	}
	if err := DecodeJSON(data, &env, DefaultJSONLimits); err != nil {
		t.Fatalf("check/check.json: %v", err)
	}
	if env.Item.Incomplete == nil {
		env.Item.Incomplete = []json.RawMessage{}
	}
	// UIDs differ per run, so the summary records only whether one was read.
	if r, _, reason := DecodeCheck(b); reason == "" && len(r.Installs) == len(env.Item.Installs) {
		for i, in := range r.Installs {
			env.Item.Installs[i].UID = Unknown
			if in.UID != Unknown {
				env.Item.Installs[i].UID = "recorded"
			}
		}
	}
	return &env.Item
}

type metaJSON struct {
	Present bool `json:"present"`
	Valid   bool `json:"valid"`
	Clipped bool `json:"clipped"`
}

type omissionsJSON struct {
	Items       int         `json:"items"`
	Replicas    int         `json:"replicas"`
	Collectors  int         `json:"collectors"`
	Lists       int         `json:"lists"`
	Found       int         `json:"found"`
	Truncated   bool        `json:"truncated"`
	MemberLimit MemberLimit `json:"memberLimit"`
}

type collectorJSON struct {
	Name   string          `json:"name"`
	Status CollectorStatus `json:"status"`
	Reason string          `json:"reason,omitempty"`
}

type recordJSON struct {
	Path       string     `json:"path"`
	Status     ItemStatus `json:"status"`
	Reason     string     `json:"reason,omitempty"`
	Committed  bool       `json:"committed"`
	Consistent bool       `json:"consistent"`
	Truncated  bool       `json:"truncated"`
	Redactions int        `json:"redactions"`
	Identity   string     `json:"identity,omitempty"`
	// Unreliable is UnreliableMessages for a committed record.
	Unreliable *bool `json:"unreliableMessages,omitempty"`
	// Evidence is the reason for a committed record, or "usable": from
	// DecodeEvidence for the content types it decodes, else ItemEvidence.
	Evidence string `json:"evidence,omitempty"`
	// Membership is Record.Membership, with the list ID for MembershipList.
	Membership string `json:"membership,omitempty"`
	// Window is ReadWindow as "start/end" in RFC 3339, when it answers.
	Window string `json:"window,omitempty"`
}

type replicaJSON struct {
	Namespace string    `json:"namespace"`
	Pod       string    `json:"pod"`
	Role      string    `json:"role"`
	Identity  string    `json:"identity"`
	Dump      *dumpJSON `json:"dump,omitempty"`
}

type dumpJSON struct {
	Usable            bool   `json:"usable"`
	Reason            Reason `json:"reason,omitempty"`
	EndpointsCaptured bool   `json:"endpointsCaptured"`
	// Error is the pre-check rule a dump failed, if any.
	Error string `json:"error,omitempty"`
}

// listenerSummaryJSON is the section facts a parser must report for the
// first proxy replica's dump, and what ListenerEvidence decides from them.
type listenerSummaryJSON struct {
	Used     int    `json:"used"`
	Last     int    `json:"last"`
	Decoded  bool   `json:"decoded"`
	Skipped  int    `json:"skipped"`
	Eligible bool   `json:"eligible"`
	Complete bool   `json:"complete"`
	Reason   Reason `json:"reason,omitempty"`
}

// summarize is what the reader and the rules decide for b.
func summarize(b *Bundle, f writerFixture) *bundleSummary {
	m := b.Manifest()
	s := &bundleSummary{
		Format: m.FormatVersion, Build: m.Build.Version, Finalization: b.Finalization(), Missing: b.Missing(), Scope: m.Scope,
		Metadata: map[string]metaJSON{}, StatusCounts: map[ItemStatus]int{}, Unlisted: b.Unlisted(),
		Records: []recordJSON{}, Collectors: []collectorJSON{}, Replicas: []replicaJSON{},
		ProxyInventory: m.ProxyInventory, RedactionsPartial: b.RedactionsPartial(),
	}
	for _, name := range MetadataFiles {
		st := b.Metadata(name)
		s.Metadata[name] = metaJSON(st)
	}
	o := b.Omissions()
	s.Omissions = omissionsJSON{Items: o.Items, Replicas: o.Replicas, Collectors: o.Collectors, Lists: o.Lists, Found: o.Found,
		Truncated: o.Truncated, MemberLimit: o.MemberLimit}
	for _, c := range b.Collectors() {
		s.Collectors = append(s.Collectors, collectorJSON{Name: c.Name, Status: c.Status, Reason: c.Reason})
	}
	seen := map[string]bool{}
	for _, it := range m.Items {
		s.StatusCounts[it.Status]++
		if seen[it.Path] {
			continue
		}
		seen[it.Path] = true
		for _, r := range b.Records(it.Path) {
			if len(s.Records) == maxRecords {
				s.Omitted++
				continue
			}
			rj := recordJSON{Path: r.Path, Status: r.Status, Reason: r.Reason, Committed: r.Committed, Consistent: r.Consistent,
				Truncated: r.Truncated, Redactions: r.Redactions, Identity: r.Source.Identity}
			if r.Committed {
				u := UnreliableMessages(b, r.Path)
				rj.Unreliable = &u
				_, reason := ItemEvidence(b, r.Path)
				if r.ContentType == ContentObject || r.ContentType == ContentJSON {
					_, reason = DecodeEvidence(b, r.Path, r.ContentType, new(any))
				}
				rj.Evidence = cmp.Or(string(reason), "usable")
				if w, ok := b.ReadWindow(r.Path); ok {
					rj.Window = w.Start.Format(time.RFC3339Nano) + "/" + w.End.Format(time.RFC3339Nano)
				}
			}
			if r.Membership != MembershipUnknown {
				rj.Membership = string(r.Membership)
				if r.Membership == MembershipList {
					rj.Membership += " " + r.List
				}
			}
			s.Records = append(s.Records, rj)
		}
	}
	for _, r := range m.Replicas {
		rj := replicaJSON{Namespace: r.Namespace, Pod: r.Pod, Role: r.Role, Identity: r.Identity}
		if r.Role == "proxy" {
			d, reason := DumpEvidence(b, r)
			rj.Dump = &dumpJSON{Usable: d.Usable, Reason: reason, EndpointsCaptured: d.EndpointsCaptured}
			if d.Err != nil {
				rj.Dump.Error = ruleOf(d.Err)
			}
		}
		s.Replicas = append(s.Replicas, rj)
	}
	if f.listeners != nil {
		v := ListenerEvidence(*f.listeners)
		l := f.listeners
		s.Listeners = &listenerSummaryJSON{Used: l.Used, Last: l.Last, Decoded: l.Decoded, Skipped: l.Skipped,
			Eligible: v.Eligible, Complete: v.Complete, Reason: v.Reason}
	}
	factsSummary(b, s)
	return s
}

// TestConformanceWriter reads each writer-produced archive and compares what
// the reader and the rules decide with its summary. With -update it rewrites
// the summaries, which are then reviewed.
func TestConformanceWriter(t *testing.T) {
	names := map[string]bool{}
	for _, f := range writerFixtures {
		names[f.name+".tar.gz"] = true
		t.Run(f.name, func(t *testing.T) {
			data, err := os.ReadFile(filepath.Join(writerDir, f.name+".tar.gz"))
			if err != nil {
				t.Fatal(err)
			}
			b := mustRead(t, data)
			got := summary{Intent: f.intent, Bundle: summarize(b, f)}
			got.Bundle.Check = recordedCheck(t, b)
			got.Bundle.API = apiSummary(b)
			checkAPI(t, b.Manifest().FormatVersion, got.Bundle.API)
			// Only withFindings fixtures carry a recorded finding, so none masks a gap.
			if c := got.Bundle.Check; c == nil {
				t.Error("no committed check report")
			} else if !withFindings[f.name] {
				for _, in := range c.Installs {
					if in.Counts.Error+in.Counts.Warning > 0 {
						t.Errorf("recorded findings: %+v", in.Counts)
					}
				}
			}
			checkSummary(t, filepath.Join(writerDir, f.name+".json"), got)
		})
	}
	ents, err := os.ReadDir(writerDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".tar.gz") && !names[e.Name()] {
			t.Errorf("%s is not in writerFixtures", e.Name())
		}
	}
}

// checkAPI fails unless a format 1 fixture has usable served kinds, Gateway
// API CRDs and a producer, and format 0 has the check report without them.
func checkAPI(t *testing.T, format int, a apiJSON) {
	t.Helper()
	if format == 0 {
		if a.Served.Evidence != string(ReasonNoRecord) || a.CRDs.Evidence != string(ReasonNoRecord) ||
			a.Producer.Evidence != "usable" || a.Producer.Producer != nil {
			t.Errorf("format 0 api: %+v", a)
		}
		return
	}
	if a.Served.Evidence != "usable" || a.Served.Resources == 0 || a.Served.Failures == nil {
		t.Errorf("served: %+v", a.Served)
	}
	if a.CRDs.Evidence != "usable" || !slices.ContainsFunc(a.CRDs.CRDs, func(c CRD) bool {
		return c.Name == "httproutes.gateway.networking.k8s.io" && c.BundleVersion != "" && len(c.ServedVersions) > 0
	}) {
		t.Errorf("crds: %+v", a.CRDs)
	}
	if p := a.Producer.Producer; a.Producer.Evidence != "usable" || p == nil || p.Kgwctl == "" || p.Snellius == "" {
		t.Errorf("producer: %+v", a.Producer)
	}
}

// fixtureName is the file name of a hostile or payload case.
func fixtureName(name string) string { return strings.ReplaceAll(strings.ToLower(name), " ", "-") }

// TestConformanceHostile checks that the hostile archives are exactly the
// hostileCases that fit maxHostileSize, each with the rule of its case, and
// that Read refuses each with that rule. With -update it rewrites them.
func TestConformanceHostile(t *testing.T) {
	if *update {
		writeHostile(t)
	}
	want := map[string]hostileCase{}
	for _, tc := range hostileCases(t) {
		if len(tc.data) <= maxHostileSize {
			want[fixtureName(tc.name)] = tc
		}
	}
	ents, err := os.ReadDir(hostileDir)
	if err != nil {
		t.Fatal(err)
	}
	seen := map[string]bool{}
	for _, e := range ents {
		name, ok := strings.CutSuffix(e.Name(), ".tar.gz")
		if !ok {
			continue
		}
		seen[name] = true
		tc, ok := want[name]
		if !ok {
			t.Errorf("%s is not in hostileCases", e.Name())
			continue
		}
		t.Run(name, func(t *testing.T) {
			var s summary
			raw, err := os.ReadFile(filepath.Join(hostileDir, name+".json"))
			if err != nil {
				t.Fatal(err)
			}
			if err := json.Unmarshal(raw, &s); err != nil {
				t.Fatal(err)
			}
			if s.Intent != tc.name || s.Error != tc.want.Error() || s.MaxTotal != tc.opts.MaxTotal {
				t.Errorf("summary %+v, want case %q, rule %q", s, tc.name, tc.want)
			}
			data, err := os.ReadFile(filepath.Join(hostileDir, e.Name()))
			if err != nil {
				t.Fatal(err)
			}
			b, err := read(t, data, ReadOptions{MaxTotal: s.MaxTotal})
			if b != nil || err == nil || !errors.Is(err, ruleByText(s.Error)) {
				t.Errorf("Read: %v, want %q", err, s.Error)
			}
		})
	}
	for name := range want {
		if !seen[name] {
			t.Errorf("%s.tar.gz is missing; run with -update", name)
		}
	}
}

// rules are the rule errors of Read and the decode helpers.
var rules = []error{ErrMalformed, ErrLink, ErrNotRegular, ErrUnsafePath, ErrPathTooLong, ErrSecondRoot, ErrDuplicate,
	ErrPathClash, ErrMemberTooLarge, ErrTotalTooLarge, ErrTooManyMembers, ErrTrailingData, ErrSecondStream,
	ErrMissingManifest, ErrInvalidManifest, ErrFormatTooNew, ErrDepth, ErrTooManyNodes, ErrAliases, ErrMappingWidth,
	ErrInvalidPayload}

// ruleByText returns the rule error whose text is s.
func ruleByText(s string) error {
	for _, e := range rules {
		if e.Error() == s {
			return e
		}
	}
	return errors.New("unknown rule " + s)
}

// ruleOf returns the text of the first rule err wraps, or err's text.
func ruleOf(err error) string {
	for _, e := range rules {
		if errors.Is(err, e) {
			return e.Error()
		}
	}
	return err.Error()
}

// writeHostile writes the hostile archives that fit maxHostileSize.
func writeHostile(t *testing.T) {
	if err := os.MkdirAll(hostileDir, 0o755); err != nil {
		t.Fatal(err)
	}
	for _, tc := range hostileCases(t) {
		if len(tc.data) > maxHostileSize {
			continue
		}
		name := fixtureName(tc.name)
		if err := os.WriteFile(filepath.Join(hostileDir, name+".tar.gz"), tc.data, 0o644); err != nil {
			t.Fatal(err)
		}
		s := summary{Intent: tc.name, MaxTotal: tc.opts.MaxTotal, Error: tc.want.Error()}
		writeJSON(t, filepath.Join(hostileDir, name+".json"), s)
	}
}

// payloadCase is an archive that Read accepts, with one item whose payload
// fails the shared bounded decode next to one that passes (R11).
type payloadCase struct {
	name, intent, path, contentType string
	body                            []byte
}

func payloadCases() []payloadCase {
	aliases := "kind: HTTPRoute\na: &a [x]\nb: [*a]\n"
	deep := `{"v":` + strings.Repeat("[", DefaultJSONLimits.MaxDepth) + strings.Repeat("]", DefaultJSONLimits.MaxDepth) + `}`
	return []payloadCase{
		{"deep-json", "A JSON item nested past the JSON depth limit.", "cluster/version.json", ContentJSON, []byte(deep)},
		{"yaml-aliases", "A YAML object with an anchor and an alias, which Kubernetes objects never need.",
			"resources/gateway.networking.k8s.io/HTTPRoute/default/r.yaml", ContentObject, []byte(aliases)},
	}
}

// payloadArchive is the archive of c: its item and a valid object.
func payloadArchive(t testing.TB, c payloadCase) []byte {
	const okPath = "resources/gateway.networking.k8s.io/HTTPRoute/default/ok.yaml"
	ok := []byte("kind: HTTPRoute\nmetadata:\n  name: ok\n")
	m := Manifest{FormatVersion: 1, Finalization: "complete", Items: []Item{
		{Path: c.path, Size: int64(len(c.body)), ContentType: c.contentType, Status: ItemOK},
		{Path: okPath, Size: int64(len(ok)), ContentType: ContentObject, Status: ItemOK},
	}}
	return tgz(t, append([]entry{file(c.path, c.body), file(okPath, ok)}, metadata(t, m)...)...)
}

// payloadSummary is what DecodeEvidence decides for each item of a payload
// archive.
type payloadSummary struct {
	Intent string            `json:"intent"`
	Items  []payloadItemJSON `json:"items"`
}

type payloadItemJSON struct {
	Path        string `json:"path"`
	ContentType string `json:"contentType"`
	Evidence    string `json:"evidence"`
	// Error is the rule the decode error wraps.
	Error string `json:"error,omitempty"`
}

// TestConformancePayload reads each payload archive, which Read accepts, and
// compares what DecodeEvidence decides per item with its summary. With
// -update it rewrites the archives and summaries from payloadCases.
func TestConformancePayload(t *testing.T) {
	names := map[string]bool{}
	for _, c := range payloadCases() {
		names[c.name+".tar.gz"] = true
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(payloadDir, c.name+".tar.gz")
			if *update {
				if err := os.WriteFile(path, payloadArchive(t, c), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			b := mustRead(t, data)
			got := payloadSummary{Intent: c.intent}
			for _, it := range b.Manifest().Items {
				ev, reason := DecodeEvidence(b, it.Path, it.ContentType, new(any))
				ij := payloadItemJSON{Path: it.Path, ContentType: it.ContentType, Evidence: cmp.Or(string(reason), "usable")}
				if ev.Err != nil {
					ij.Error = ruleOf(ev.Err)
				}
				got.Items = append(got.Items, ij)
			}
			if got.Items[0].Evidence != string(ReasonUndecodable) || got.Items[1].Evidence != "usable" {
				t.Errorf("items %+v: want the first undecodable and the second usable", got.Items)
			}
			compareJSON(t, filepath.Join(payloadDir, c.name+".json"), got)
		})
	}
	ents, err := os.ReadDir(payloadDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".tar.gz") && !names[e.Name()] {
			t.Errorf("%s is not in payloadCases", e.Name())
		}
	}
}

// readerCase is a synthetic archive for a manifest state the writer cannot
// reach in a small fixture.
type readerCase struct {
	name, intent string
	m            Manifest
	// files are the members of the ok items.
	files map[string]string
}

func readerCases() []readerCase {
	const ok = "workloads/default/pods.yaml"
	body := "kind: PodList\nitems: []\n"
	okItem := Item{Path: ok, Size: int64(len(body)), ContentType: ContentObject, Status: ItemOK}
	dropped := func(p string) Item {
		return Item{Path: p, ContentType: ContentText, Status: ItemDropped, Reason: "member limit"}
	}
	return []readerCase{
		{"refused-members", "Payload members over the member limit: two dropped items, refused 2, and one item cut from the manifest.",
			Manifest{FormatVersion: 1, Finalization: "complete", ItemsOmitted: 1, MemberLimit: MemberLimit{Limit: MaxMembers, Refused: 2},
				Items: []Item{okItem, dropped("x/a.txt"), dropped("x/b.txt")}},
			map[string]string{ok: body}},
		{"outside-bound-cut", "A -n run whose outsideBound list was cut: the scope exclusion is shown, the cut clips the manifest.",
			Manifest{FormatVersion: 1, Finalization: "complete", MemberLimit: MemberLimit{Limit: MaxMembers},
				Scope: Scope{Namespace: "default", OutsideBound: []string{"backend"}, OutsideBoundOmitted: 3}, Items: []Item{okItem}},
			map[string]string{ok: body}},
	}
}

// TestConformanceReader reads each synthetic archive and compares what the
// reader decides with its summary. With -update it rewrites both.
func TestConformanceReader(t *testing.T) {
	names := map[string]bool{}
	for _, c := range readerCases() {
		names[c.name+".tar.gz"] = true
		t.Run(c.name, func(t *testing.T) {
			path := filepath.Join(readerDir, c.name+".tar.gz")
			if *update {
				entries := metadata(t, c.m)
				for p, body := range c.files {
					entries = append(entries, file(p, []byte(body)))
				}
				if err := os.MkdirAll(readerDir, 0o755); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(path, tgz(t, entries...), 0o644); err != nil {
					t.Fatal(err)
				}
			}
			data, err := os.ReadFile(path)
			if err != nil {
				t.Fatal(err)
			}
			b := mustRead(t, data)
			got := summary{Intent: c.intent, Bundle: summarize(b, writerFixture{})}
			got.Bundle.API = apiSummary(b)
			if !got.Bundle.Metadata[ManifestFile].Clipped {
				t.Errorf("manifest %+v, want clipped", got.Bundle.Metadata[ManifestFile])
			}
			compareJSON(t, filepath.Join(readerDir, c.name+".json"), got)
		})
	}
	ents, err := os.ReadDir(readerDir)
	if err != nil {
		t.Fatal(err)
	}
	for _, e := range ents {
		if strings.HasSuffix(e.Name(), ".tar.gz") && !names[e.Name()] {
			t.Errorf("%s is not in readerCases", e.Name())
		}
	}
}

// checkSummary compares got with the summary at path, or writes it with -update.
func checkSummary(t *testing.T, path string, got summary) {
	t.Helper()
	compareJSON(t, path, got)
}

// compareJSON compares got, encoded, with the file at path, or writes it
// with -update.
func compareJSON(t *testing.T, path string, got any) {
	t.Helper()
	if *update {
		writeJSON(t, path, got)
		return
	}
	want, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if enc := encodeJSON(t, got); !bytes.Equal(enc, want) {
		t.Errorf("%s differs; got:\n%s", path, enc)
	}
}

func encodeJSON(t *testing.T, v any) []byte {
	t.Helper()
	b, err := json.MarshalIndent(v, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

func writeJSON(t *testing.T, path string, v any) {
	t.Helper()
	if err := os.WriteFile(path, encodeJSON(t, v), 0o644); err != nil {
		t.Fatal(err)
	}
}

// TestConformanceFixtureSize keeps the conformance set small.
func TestConformanceFixtureSize(t *testing.T) {
	var total int64
	for _, dir := range []string{writerDir, hostileDir, payloadDir, readerDir} {
		ents, err := os.ReadDir(dir)
		if err != nil {
			t.Fatal(err)
		}
		for _, e := range ents {
			info, err := e.Info()
			if err != nil {
				t.Fatal(err)
			}
			total += info.Size()
		}
	}
	if total > 2<<20 {
		t.Errorf("conformance fixtures are %d bytes, want at most 2Mi", total)
	}
}
