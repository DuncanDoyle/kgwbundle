package kgwbundle

import (
	"bytes"
	"errors"
	"os"
	"slices"
	"strings"
	"testing"
)

// TestReconcile checks the records per path, the committed one, consistency
// and unlisted members.
func TestReconcile(t *testing.T) {
	src := Source{Namespace: "gw", Pod: "p-0", UID: "u-1", Container: "envoy", Operation: "log", Identity: "verified"}
	m := Manifest{
		FormatVersion: 1, Finalization: "complete",
		Collectors: []CollectorEntry{{Name: "proxies", Status: CollectorPartial}},
		Items: []Item{
			{Path: "proxies/gw/p-0/logs/envoy.log", Size: 6, ContentType: "text", Source: src, Status: ItemOK, Redactions: 2},
			{Path: "proxies/gw/p-0/logs/envoy.log", Status: ItemDropped, Reason: "duplicate path"},
			{Path: "proxies/gw/p-0/stats.txt", Size: 4, Status: ItemOK},
			{Path: "proxies/gw/p-0/config_dump.json", Size: 99, Status: ItemOK},
			{Path: "proxies/gw/p-1/stats.txt", Status: ItemDisabled, Reason: "no metrics port"},
		},
		ItemsOmitted: 3, ReplicasOmitted: 1,
		MemberLimit: MemberLimit{Limit: MaxMembers, Refused: 2},
	}
	entries := append([]entry{
		file("proxies/gw/p-0/logs/envoy.log", []byte("hello\n")),
		file("proxies/gw/p-0/config_dump.json", []byte("{}")),
		file("cluster/extra.txt", []byte("x")),
	}, metadata(t, m)...)
	b := mustRead(t, tgz(t, entries...))

	if b.Root() != testRoot {
		t.Errorf("root = %q", b.Root())
	}
	log := b.Records("proxies/gw/p-0/logs/envoy.log")
	if len(log) != 2 || !log[0].Committed || !log[0].Consistent || log[0].Redactions != 2 || log[0].Source != src ||
		log[1].Committed || log[1].Status != ItemDropped || !log[1].Consistent {
		t.Errorf("log records = %+v", log)
	}
	r, data, ok := b.Committed("proxies/gw/p-0/logs/envoy.log")
	if !ok || string(data) != "hello\n" || r.Status != ItemOK || r.Truncated {
		t.Errorf("Committed(log) = %+v %q %v", r, data, ok)
	}
	// An ok record without its member, and one with another size.
	for _, p := range []string{"proxies/gw/p-0/stats.txt", "proxies/gw/p-0/config_dump.json"} {
		rs := b.Records(p)
		if len(rs) != 1 || rs[0].Consistent || rs[0].Committed {
			t.Errorf("%s records = %+v", p, rs)
		}
		if _, _, ok := b.Committed(p); ok {
			t.Errorf("%s is committed", p)
		}
	}
	if rs := b.Records("proxies/gw/p-1/stats.txt"); len(rs) != 1 || !rs[0].Consistent || rs[0].Committed {
		t.Errorf("disabled record = %+v", rs)
	}
	if got := b.Unlisted(); !slices.Equal(got, []string{"cluster/extra.txt", "proxies/gw/p-0/config_dump.json"}) {
		t.Errorf("unlisted = %v", got)
	}
	if b.Finalization() != "complete" || len(b.Collectors()) != 1 || b.Collectors()[0].Status != CollectorPartial {
		t.Errorf("finalization %q, collectors %+v", b.Finalization(), b.Collectors())
	}
	if o := b.Omissions(); o != (Omissions{Items: 3, Replicas: 1, MemberLimit: MemberLimit{Limit: MaxMembers, Refused: 2}}) {
		t.Errorf("omissions = %+v", o)
	}
	if b.Manifest().FormatVersion != 1 {
		t.Errorf("manifest = %+v", b.Manifest())
	}
}

// TestSecondOKRecord commits only the first ok record of a path.
func TestSecondOKRecord(t *testing.T) {
	m := Manifest{FormatVersion: 1, Items: []Item{
		{Path: "a.txt", Size: 1, Status: ItemOK}, {Path: "a.txt", Size: 1, Status: ItemOK},
	}}
	b := mustRead(t, tgz(t, append([]entry{file("a.txt", []byte("x"))}, metadata(t, m)...)...))
	rs := b.Records("a.txt")
	if len(rs) != 2 || !rs[0].Committed || rs[1].Committed || rs[1].Consistent {
		t.Errorf("records = %+v", rs)
	}
}

// TestTruncatedMember reports a member ending with the truncation line.
func TestTruncatedMember(t *testing.T) {
	cut := []byte("line\n[kgwctl: truncated: size cap]\n")
	mid := []byte("[kgwctl: truncated: size cap]\nline\n")
	m := Manifest{FormatVersion: 1, Items: []Item{
		{Path: "cut.log", Size: int64(len(cut)), Status: ItemOK},
		{Path: "mid.log", Size: int64(len(mid)), Status: ItemOK},
		{Path: "sealed.log", Size: 1, Status: ItemOK, Reason: "truncated: sealed"},
		{Path: "other.log", Size: 1, Status: ItemOK, Reason: "truncatedness"},
	}}
	b := mustRead(t, tgz(t, append([]entry{file("cut.log", cut), file("mid.log", mid), file("sealed.log", []byte("x")), file("other.log", []byte("x"))}, metadata(t, m)...)...))
	for p, want := range map[string]bool{"cut.log": true, "mid.log": false, "sealed.log": true, "other.log": false} {
		if r, _, _ := b.Committed(p); r.Truncated != want {
			t.Errorf("%s truncated = %v, want %v", p, r.Truncated, want)
		}
	}
}

// TestMetadata checks the state of each metadata file.
func TestMetadata(t *testing.T) {
	m := Manifest{FormatVersion: 1}
	t.Run("all present", func(t *testing.T) {
		b := mustRead(t, tgz(t, metadata(t, m)...))
		for _, name := range MetadataFiles {
			if s := b.Metadata(name); s != (MetaState{Present: true, Valid: true}) {
				t.Errorf("%s = %+v", name, s)
			}
		}
		if string(b.MetadataFile(RunLogFile)) != "started\n" {
			t.Errorf("run.log = %q", b.MetadataFile(RunLogFile))
		}
		if len(b.Unlisted()) != 0 {
			t.Errorf("unlisted = %v", b.Unlisted())
		}
	})
	t.Run("clipped and missing", func(t *testing.T) {
		b := mustRead(t, tgz(t,
			file(ManifestFile, manifestJSON(t, Manifest{FormatVersion: 1, Truncated: true})),
			file(ErrorsFile, []byte("a\n[kgwctl: truncated: size cap]\n")),
			file(RedactionsFile, []byte(`{"files": [{"path":"a","findings":[]}], "filesOmitted": 3}`)),
		))
		want := map[string]MetaState{
			ManifestFile:   {Present: true, Valid: true, Clipped: true},
			ErrorsFile:     {Present: true, Valid: true, Clipped: true},
			RedactionsFile: {Present: true, Valid: true, Clipped: true},
			RunLogFile:     {},
		}
		for name, w := range want {
			if s := b.Metadata(name); s != w {
				t.Errorf("%s = %+v, want %+v", name, s, w)
			}
		}
		if !b.Omissions().Truncated {
			t.Error("manifest truncated not reported")
		}
	})
	t.Run("errors clipped before its grant lines", func(t *testing.T) {
		// The writer appends grant lines after the truncation line.
		errs := "a: failed\n[kgwctl: truncated: size cap]\ngrant: get pods/log in namespace ns: see a Role\n"
		b := mustRead(t, tgz(t, file(ManifestFile, manifestJSON(t, m)), file(ErrorsFile, []byte(errs))))
		if s := b.Metadata(ErrorsFile); s != (MetaState{Present: true, Valid: true, Clipped: true}) {
			t.Errorf("errors.txt = %+v", s)
		}
	})
	t.Run("findings cut", func(t *testing.T) {
		// A per-file count stays with that file; it does not clip the footer.
		b := mustRead(t, tgz(t,
			file(ManifestFile, manifestJSON(t, m)),
			file(RedactionsFile, []byte(`{"files": [{"path":"a","findings":[{"rule":"r","location":"l","count":3}],"findingsOmitted":2}], "filesOmitted": 0}`)),
		))
		if s := b.Metadata(RedactionsFile); s != (MetaState{Present: true, Valid: true}) {
			t.Errorf("redactions = %+v", s)
		}
		f, ok := b.Redacted("a")
		if !ok || f.FindingsOmitted != 2 || len(f.Findings) != 1 || f.Findings[0] != (Finding{Rule: "r", Location: "l", Count: 3}) {
			t.Errorf("Redacted(a) = %+v %v", f, ok)
		}
		if _, ok := b.Redacted("b"); ok {
			t.Error("Redacted(b) found")
		}
	})
	t.Run("invalid", func(t *testing.T) {
		b := mustRead(t, tgz(t,
			file(ManifestFile, manifestJSON(t, m)),
			file(RedactionsFile, []byte(`{"files": [`)),
			file(RunLogFile, []byte{0xff, 0xfe, '\n'}),
		))
		for _, name := range []string{RedactionsFile, RunLogFile} {
			if s := b.Metadata(name); s != (MetaState{Present: true}) {
				t.Errorf("%s = %+v", name, s)
			}
		}
	})
	t.Run("unknown name", func(t *testing.T) {
		b := mustRead(t, tgz(t, metadata(t, m)...))
		if s := b.Metadata("other.json"); s != (MetaState{}) {
			t.Errorf("other.json = %+v", s)
		}
	})
}

// TestManifestErrors covers a missing, invalid and newer manifest.
func TestManifestErrors(t *testing.T) {
	cases := []struct {
		name    string
		entries []entry
		want    error
	}{
		{"missing", []entry{file(ErrorsFile, nil)}, ErrMissingManifest},
		{"not JSON", []entry{file(ManifestFile, []byte("{"))}, ErrInvalidManifest},
		{"wrong kind", []entry{file(ManifestFile, []byte(`{"kind":"Other","item":{}}`))}, ErrInvalidManifest},
		{"no item", []entry{file(ManifestFile, []byte(`{"kind":"BundleManifest"}`))}, ErrInvalidManifest},
		{"negative format", []entry{file(ManifestFile, []byte(`{"kind":"BundleManifest","item":{"formatVersion":-1}}`))}, ErrInvalidManifest},
		{"depth 10000", []entry{file(ManifestFile, []byte(`{"kind":"BundleManifest","item":{"x":`+strings.Repeat("[", 10000)+strings.Repeat("]", 10000)+`}}`))}, ErrDepth},
		{"newer format", []entry{file(ManifestFile, manifestJSON(t, Manifest{FormatVersion: 2}))}, ErrFormatTooNew},
		{"manifest in a sub-directory", []entry{file("x/"+ManifestFile, manifestJSON(t, Manifest{}))}, ErrMissingManifest},
	}
	// A negative counter could hide a cut, so it makes the manifest invalid.
	for _, item := range []string{
		`"replicasOmitted":-1`, `"collectorsOmitted":-1`, `"itemsOmitted":-1`,
		`"scope":{"installsOmitted":-1}`, `"scope":{"workloadNamespacesOmitted":-1}`, `"scope":{"outsideBoundOmitted":-1}`,
		`"scope":{"installs":[{"namespace":"a","deployment":"b","discovery":{"mode":"all","selectorsOmitted":-1}}]}`,
		`"scope":{"installs":[{"namespace":"a","deployment":"b","discovery":{"mode":"all","unwatchedOmitted":-1}}]}`,
		`"memberLimit":{"limit":200000,"refused":-1}`, `"memberLimit":{"limit":-1,"refused":0}`,
	} {
		cases = append(cases, struct {
			name    string
			entries []entry
			want    error
		}{"negative " + item, []entry{file(ManifestFile, []byte(`{"kind":"BundleManifest","item":{"formatVersion":1,`+item+`}}`))}, ErrInvalidManifest})
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			_, err := read(t, tgz(t, tc.entries...), ReadOptions{})
			wantErr(t, err, tc.want)
		})
	}
	_, err := read(t, tgz(t, file(ManifestFile, manifestJSON(t, Manifest{FormatVersion: 7}))), ReadOptions{})
	var fe *FormatTooNewError
	if !errors.As(err, &fe) || fe.Version != 7 || err.Error() != "bundle format 7 is newer than this reader supports" {
		t.Errorf("error = %v", err)
	}
}

// TestLegacyBundle reads a bundle with the kgwctl v0.1.1 manifest as format 0.
func TestLegacyBundle(t *testing.T) {
	mb, err := os.ReadFile("testdata/manifest-v0.1.1.json")
	if err != nil {
		t.Fatal(err)
	}
	b := mustRead(t, tgz(t, file("proxies/gw/p-0/logs/envoy.log", []byte("0123456789abcdefg\n")), file(ManifestFile, mb)))
	if b.Manifest().FormatVersion != 0 || b.Manifest().Build.Version != "v0.1.1" {
		t.Errorf("manifest = %+v", b.Manifest())
	}
	if _, _, ok := b.Committed("proxies/gw/p-0/logs/envoy.log"); !ok {
		t.Error("log not committed")
	}
}

// TestNoDiskWrites reads an archive, and every hostile archive, with an
// empty temporary and working directory, and checks that both stay empty.
func TestNoDiskWrites(t *testing.T) {
	tmp, cwd := t.TempDir(), t.TempDir()
	cases := hostileCases(t)
	t.Setenv("TMPDIR", tmp)
	t.Chdir(cwd)
	data := tgz(t, append([]entry{file("a.txt", bytes.Repeat([]byte("a"), 1<<20))}, metadata(t, Manifest{FormatVersion: 1})...)...)
	if _, err := Read(bytes.NewReader(data), ReadOptions{}); err != nil {
		t.Fatal(err)
	}
	for _, tc := range cases {
		if _, err := Read(bytes.NewReader(tc.data), tc.opts); err == nil {
			t.Errorf("%s: read", tc.name)
		}
	}
	for _, dir := range []string{tmp, cwd} {
		if des, _ := os.ReadDir(dir); len(des) != 0 {
			t.Errorf("Read wrote %d files to %s", len(des), dir)
		}
	}
}
