package kgwbundle

import (
	"testing"
)

// TestUnreliableMessages applies the redaction rule of §5.5 to one file.
func TestUnreliableMessages(t *testing.T) {
	const (
		obj     = "resources/gateway.networking.k8s.io/HTTPRoute/ns/r.yaml"
		metrics = "controller/kgateway-system/kgateway-0/metrics.txt"
		log     = "proxies/gw/p-0/logs/envoy.log"
	)
	footer := func(files string, omitted int) []byte {
		return []byte(`{"files": [` + files + `], "filesOmitted": ` + string(rune('0'+omitted)) + "}\n")
	}
	hit := func(path, rule, loc string) string {
		return `{"path":"` + path + `","findings":[{"rule":"` + rule + `","location":"` + loc + `","count":1}]}`
	}
	cases := []struct {
		name        string
		path        string
		contentType string
		redactions  int
		footer      []byte // nil leaves redactions.json out
		want        bool
	}{
		{"no rewrite", obj, "object", 0, footer(hit(obj, "pattern", "status.conditions[].message"), 0), false},
		{"no rewrite, footer missing", obj, "object", 0, nil, false},
		{"condition message", obj, "object", 1, footer(hit(obj, "pattern", "status.conditions[].message"), 0), true},
		{"route parent condition message", obj, "object", 1, footer(hit(obj, "pattern", "status.parents[].conditions[].message"), 0), true},
		{"label value", obj, "object", 1, footer(hit(obj, "pattern", "metadata.labels[key]"), 0), true},
		{"list label value", obj, "object", 1, footer(hit(obj, "pattern", "items[].metadata.labels[key]"), 0), true},
		{"Prometheus sample", metrics, "prometheus", 1, footer(hit(metrics, "pattern", "line:4"), 0), true},
		{"unrelated object hit", obj, "object", 1, footer(hit(obj, "key-name", "spec.rules[].filters[].requestHeaderModifier.set[].value"), 0), false},
		{"pattern hit at an annotation", obj, "object", 1, footer(hit(obj, "pattern", "metadata.annotations[key]"), 0), false},
		{"pattern hit at a selector", obj, "object", 1, footer(hit(obj, "pattern", "spec.selector.matchLabels[key]"), 0), false},
		{"key-name hit at a label", obj, "object", 1, footer(hit(obj, "key-name", "metadata.labels[key]"), 0), false},
		{"log line", log, "text", 1, footer(hit(log, "pattern", "line:4"), 0), false},
		{"findings omitted", obj, "object", 1, footer(`{"path":"`+obj+`","findings":[],"findingsOmitted":2}`, 0), true},
		{"missing entry", obj, "object", 1, footer(hit(log, "pattern", "line:1"), 0), true},
		{"footer clipped", obj, "object", 1, footer(hit(obj, "key-name", "spec.x"), 1), true},
		{"footer missing", obj, "object", 1, nil, true},
		{"footer invalid", obj, "object", 1, []byte("{"), true},
		{"finding undecodable", obj, "object", 1, footer(`{"path":"`+obj+`","findings":[7]}`, 0), true},
		// Malformed or ambiguous entries for a file that records redactions.
		{"empty findings", obj, "object", 1, footer(`{"path":"`+obj+`","findings":[]}`, 0), true},
		{"null finding", obj, "object", 1, footer(`{"path":"`+obj+`","findings":[null]}`, 0), true},
		{"null findings", obj, "object", 1, footer(`{"path":"`+obj+`","findings":null}`, 0), true},
		{"no findings field", obj, "object", 1, footer(`{"path":"`+obj+`"}`, 0), true},
		{"finding without location", obj, "object", 1, footer(`{"path":"`+obj+`","findings":[{"rule":"key-name","count":1}]}`, 0), true},
		{"finding without count", obj, "object", 1, footer(`{"path":"`+obj+`","findings":[{"rule":"key-name","location":"spec.x"}]}`, 0), true},
		{"counts short of the redactions", obj, "object", 3, footer(hit(obj, "key-name", "spec.x"), 0), true},
		{"negative findingsOmitted", obj, "object", 1, footer(`{"path":"`+obj+`","findings":[{"rule":"key-name","location":"spec.x","count":1}],"findingsOmitted":-1}`, 0), true},
		{"duplicate entry hides a hit", obj, "object", 1,
			footer(hit(obj, "pattern", "status.conditions[].message")+","+hit(obj, "key-name", "spec.x"), 0), true},
		{"entry without a path", obj, "object", 1, footer(`{"findings":[]},`+hit(obj, "key-name", "spec.x"), 0), true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			data := []byte("x\n")
			m := Manifest{FormatVersion: 1, Items: []Item{{Path: tc.path, Size: 2, ContentType: tc.contentType, Status: ItemOK, Redactions: tc.redactions}}}
			es := []entry{file(ManifestFile, manifestJSON(t, m)), file(tc.path, data)}
			if tc.footer != nil {
				es = append(es, file(RedactionsFile, tc.footer))
			}
			if got := UnreliableMessages(mustRead(t, tgz(t, es...)), tc.path); got != tc.want {
				t.Errorf("UnreliableMessages = %v, want %v", got, tc.want)
			}
		})
	}
	// A file without a committed record is never reliable.
	b := mustRead(t, tgz(t, metadata(t, Manifest{FormatVersion: 1})...))
	if !UnreliableMessages(b, obj) {
		t.Error("a file without a record is reliable")
	}
}
