package kgwbundle

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// The recorded check report (design §14.7). DecodeCheck validates the report
// kgwctl writes at check/check.json and DecodeCheckFindings types its
// findings, so every reader accepts and refuses the same reports.

// checkSchemas are the Check envelope versions DecodeCheck interprets; both
// share the Check shape.
var checkSchemas = []string{"kgwctl.kgateway.dev/v1alpha1", "kgwctl.kgateway.dev/v1alpha2"}

// CheckReport is a recorded check report that DecodeCheck accepted.
type CheckReport struct {
	// SchemaVersion is the report's envelope version, as written.
	SchemaVersion string
	// Producer names the tools that wrote the report; nil when it records
	// none (kgwctl v0.1.x).
	Producer *Producer
	// GeneratedAt is the check time; zero when the report has none.
	GeneratedAt time.Time
	// Incomplete is the number of inputs the report marks as not ok.
	Incomplete int
	// Installs are the report's installs and findings, in report order.
	Installs []CheckInstall
	// Item is the report's item as written.
	Item json.RawMessage
}

// CheckInstall is one install of a recorded check report.
type CheckInstall struct {
	// ID, Namespace and Name identify the install; empty when not written.
	ID, Namespace, Name string
	// UID is the UID of the controller Deployment the live check resolved
	// for the install, or Unknown when the report does not record it usably.
	UID string
	// State is the install's roll-up state, as written.
	State string
	// Counts are the stored counts, equal to the findings' severities.
	Counts FindingCounts
	// Findings are the install's findings, in report order.
	Findings []RecordedFinding
}

// FindingCounts is a number of findings per severity.
type FindingCounts struct {
	Error, Warning, Info int
}

// Severities of a recorded finding.
const (
	SeverityError   = "error"
	SeverityWarning = "warning"
	SeverityInfo    = "info"
)

// RecordedFinding is one finding of a recorded check report.
type RecordedFinding struct {
	// Install is the ID of the finding's install.
	Install string
	ID      string
	Code    string
	// Severity is SeverityError, SeverityWarning or SeverityInfo.
	Severity string
	// Resource is the object the finding is about; nil when it has none.
	Resource *ResourceRef
	Message  string
	// CompareState says whether CompareKey and CompareReason may be used.
	CompareState CompareState
	// CompareKey and CompareReason are the comparison data as written; set
	// only when CompareState is ComparePresent. CompareReason may be empty.
	CompareKey, CompareReason string
}

// ResourceRef is the object a recorded finding is about.
type ResourceRef struct {
	Group, Kind, Namespace, Name string
}

// CompareState is the state of a recorded finding's comparison data.
type CompareState string

const (
	// ComparePresent means the finding carries a usable key and reason.
	ComparePresent CompareState = "present"
	// CompareAbsent means the finding has no compare field, as in a report
	// written before kgwctl recorded one.
	CompareAbsent CompareState = "absent"
	// CompareUnusable means compare is there but cannot be used: null, not
	// an object, written twice in the finding, without a non-empty string
	// key, with a reason that is not a string, with key or reason written in
	// two cases (key and Key), or with a key or reason that holds
	// RedactionMarker. The finding itself stays valid.
	CompareUnusable CompareState = "unusable"
)

// DecodeCheckFindings returns the findings of the recorded check report, in
// report order, after DecodeCheck accepted it. On a non-empty Reason the
// report is a coverage gap and there are no findings.
func DecodeCheckFindings(b *Bundle) ([]RecordedFinding, Evidence, Reason) {
	r, ev, reason := DecodeCheck(b)
	if reason != "" {
		return nil, ev, reason
	}
	var out []RecordedFinding
	for _, in := range r.Installs {
		out = append(out, in.Findings...)
	}
	return out, ev, ""
}

// DecodeCheck decodes and validates the recorded check report. The report is
// valid when DecodeCheckProducer accepts it, its schema version is
// kgwctl.kgateway.dev/v1alpha1 or v1alpha2, its item has the shape
// CheckReportShape describes, every finding has a known severity and each
// install's stored counts equal its findings. A bad compare of a finding
// never makes the report invalid; it makes that finding's CompareState
// CompareUnusable. On a non-empty Reason the report is a coverage gap and
// CheckReport is zero.
func DecodeCheck(b *Bundle) (CheckReport, Evidence, Reason) {
	producer, ev, reason := DecodeCheckProducer(b)
	if reason != "" {
		return CheckReport{}, ev, reason
	}
	var env struct {
		SchemaVersion string          `json:"schemaVersion"`
		Item          json.RawMessage `json:"item"`
	}
	if ev, reason = DecodeEvidence(b, CheckPath, ContentJSON, &env); reason != "" {
		return CheckReport{}, ev, reason
	}
	fail := func(format string, args ...any) (CheckReport, Evidence, Reason) {
		ev, reason := invalid(ev, format, args...)
		return CheckReport{}, ev, reason
	}
	if !knownCheckSchema(env.SchemaVersion) {
		return fail("unknown schema version %q", env.SchemaVersion)
	}
	ambiguous, err := validateShape(env.Item, checkShape)
	if err != nil {
		return fail("%v", err)
	}
	// Only what readers use is decoded; the rest stays raw in Item.
	var item struct {
		GeneratedAt time.Time  `json:"generatedAt"`
		Incomplete  []struct{} `json:"incomplete"`
		Installs    []struct {
			Install struct {
				ID        string `json:"id"`
				Namespace string `json:"namespace"`
				Name      string `json:"name"`
				// UID is unchecked by the shape; factOf reads it.
				UID json.RawMessage `json:"uid"`
			} `json:"install"`
			State  string `json:"state"`
			Counts *struct {
				Error   int `json:"error"`
				Warning int `json:"warning"`
				Info    int `json:"info"`
			} `json:"counts"`
			Findings []struct {
				ID       string       `json:"id"`
				Severity string       `json:"severity"`
				Code     string       `json:"code"`
				Resource *ResourceRef `json:"resource"`
				Message  string       `json:"message"`
				// Compare is unchecked by the shape; compareOf reads it.
				Compare json.RawMessage `json:"compare"`
			} `json:"findings"`
		} `json:"installs"`
	}
	if err := json.Unmarshal(env.Item, &item); err != nil {
		return fail("%v", err)
	}
	r := CheckReport{SchemaVersion: env.SchemaVersion, Producer: producer, GeneratedAt: item.GeneratedAt,
		Incomplete: len(item.Incomplete), Item: env.Item}
	for i, in := range item.Installs {
		// The entries decide; stored counts must match them exactly.
		var seen FindingCounts
		ci := CheckInstall{ID: in.Install.ID, Namespace: in.Install.Namespace, Name: in.Install.Name, State: in.State}
		ci.UID = factOf(in.Install.UID)
		if ambiguous[fmt.Sprintf("item.installs[%d].install", i)] {
			ci.UID = Unknown
		}
		for j, f := range in.Findings {
			switch f.Severity {
			case SeverityError:
				seen.Error++
			case SeverityWarning:
				seen.Warning++
			case SeverityInfo:
				seen.Info++
			default:
				return fail("install %d has a finding of severity %q", i, f.Severity)
			}
			rf := RecordedFinding{Install: in.Install.ID, ID: f.ID, Code: f.Code, Severity: f.Severity, Resource: f.Resource, Message: f.Message}
			if ambiguous[findingPath(i, j)] {
				rf.CompareState = CompareUnusable
			} else {
				rf.CompareState, rf.CompareKey, rf.CompareReason = compareOf(f.Compare)
			}
			ci.Findings = append(ci.Findings, rf)
		}
		if in.Counts == nil || FindingCounts(*in.Counts) != seen {
			return fail("install %d: counts %+v do not match its findings %+v", i, in.Counts, seen)
		}
		ci.Counts = seen
		r.Installs = append(r.Installs, ci)
	}
	return r, ev, ""
}

func knownCheckSchema(v string) bool {
	for _, s := range checkSchemas {
		if s == v {
			return true
		}
	}
	return false
}

// findingPath is the shape path of finding j of install i.
func findingPath(i, j int) string {
	return fmt.Sprintf("item.installs[%d].findings[%d]", i, j)
}

// compareOf reads a finding's compare field leniently: any fault makes it
// CompareUnusable, never an invalid report.
func compareOf(raw json.RawMessage) (CompareState, string, string) {
	if raw == nil {
		return CompareAbsent, "", ""
	}
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil || fields == nil {
		return CompareUnusable, "", ""
	}
	// Names folded by case: key and Key both present is unusable. An exact
	// repeat is not detected; the map keeps the last value.
	var keys, reasons []json.RawMessage
	for name, v := range fields {
		switch jsonFoldKey(name) {
		case "key":
			keys = append(keys, v)
		case "reason":
			reasons = append(reasons, v)
		}
	}
	var key, reason string
	if len(keys) != 1 || len(reasons) > 1 || json.Unmarshal(keys[0], &key) != nil || key == "" {
		return CompareUnusable, "", ""
	}
	if len(reasons) == 1 && (bytes.Equal(reasons[0], []byte("null")) || json.Unmarshal(reasons[0], &reason) != nil) {
		return CompareUnusable, "", ""
	}
	if strings.Contains(key, RedactionMarker) || strings.Contains(reason, RedactionMarker) {
		return CompareUnusable, "", ""
	}
	return ComparePresent, key, reason
}
