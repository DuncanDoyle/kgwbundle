package kgwbundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"strings"
	"testing"
)

// TestHostileArchives checks that each hostile archive is refused with the
// error of its rule, from memory and through a pipe.
func TestHostileArchives(t *testing.T) {
	meta := metadata(t, Manifest{FormatVersion: 1})
	valid := tarBytes(t, meta)
	with := func(es ...entry) []byte { return tgz(t, append(es, meta...)...) }
	// headerOnly writes a header that claims size bytes, without the data.
	headerOnly := func(name string, size int64) []byte {
		var b bytes.Buffer
		tw := tar.NewWriter(&b)
		if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeReg, Name: name, Size: size, Mode: 0o644}); err != nil {
			t.Fatal(err)
		}
		return gz(t, b.Bytes())
	}
	zeroBomb := func() []byte {
		// Four 4Mi members of zeros: about 16Ki compressed, over an 8Mi total.
		var es []entry
		for i := range 4 {
			es = append(es, file(fmt.Sprintf("z%d", i), make([]byte, 4<<20)))
		}
		return tgz(t, es...)
	}()
	cases := []struct {
		name string
		data []byte
		opts ReadOptions
		want error
	}{
		{"symlink", with(entry{name: testRoot + "/l", typ: tar.TypeSymlink, link: "/etc/passwd"}), ReadOptions{}, ErrLink},
		{"hardlink", with(entry{name: testRoot + "/l", typ: tar.TypeLink, link: testRoot + "/manifest.json"}), ReadOptions{}, ErrLink},
		{"directory", with(entry{name: testRoot + "/d/", typ: tar.TypeDir}), ReadOptions{}, ErrNotRegular},
		{"fifo", with(entry{name: testRoot + "/f", typ: tar.TypeFifo}), ReadOptions{}, ErrNotRegular},
		{"global header", with(entry{name: "g", typ: tar.TypeXGlobalHeader}), ReadOptions{}, ErrNotRegular},
		{"dot dot", with(entry{name: testRoot + "/../etc/passwd", data: []byte("x")}), ReadOptions{}, ErrUnsafePath},
		{"dot dot root", with(entry{name: "../x", data: []byte("x")}), ReadOptions{}, ErrUnsafePath},
		{"absolute", with(entry{name: "/" + testRoot + "/x", data: []byte("x")}), ReadOptions{}, ErrUnsafePath},
		{"unclean", with(entry{name: testRoot + "/a//b", data: []byte("x")}), ReadOptions{}, ErrUnsafePath},
		{"dot", with(entry{name: testRoot + "/./b", data: []byte("x")}), ReadOptions{}, ErrUnsafePath},
		{"second root", with(entry{name: "other/x", data: []byte("x")}), ReadOptions{}, ErrSecondRoot},
		{"no root", with(entry{name: "x", data: []byte("x")}), ReadOptions{}, ErrSecondRoot},
		{"exact duplicate", with(file("a.txt", []byte("x")), file("a.txt", []byte("y"))), ReadOptions{}, ErrDuplicate},
		{"case duplicate", with(file("a.txt", []byte("x")), file("A.TXT", []byte("y"))), ReadOptions{}, ErrDuplicate},
		{"metadata duplicate", with(file("MANIFEST.json", []byte("x"))), ReadOptions{}, ErrDuplicate},
		{"file then folder", with(file("a", []byte("x")), file("a/b", []byte("y"))), ReadOptions{}, ErrPathClash},
		{"folder then file", with(file("A/b", []byte("x")), file("a", []byte("y"))), ReadOptions{}, ErrPathClash},
		{"payload over cap", headerOnly(testRoot+"/big", MaxPayloadSize+1), ReadOptions{}, ErrMemberTooLarge},
		{"manifest over ceiling", headerOnly(testRoot+"/"+ManifestFile, MaxManifestSize+1), ReadOptions{}, ErrMemberTooLarge},
		{"total over cap", with(file("a", make([]byte, 64<<10))), ReadOptions{MaxTotal: 32 << 10}, ErrTotalTooLarge},
		{"gzip bomb", zeroBomb, ReadOptions{MaxTotal: 8 << 20}, ErrTotalTooLarge},
		{"zero padding bomb", gz(t, append(valid, make([]byte, 2<<20)...)), ReadOptions{}, ErrTrailingData},
		{"data after the tar end", gz(t, append(valid, []byte("hidden")...)), ReadOptions{}, ErrTrailingData},
		{"bytes after the gzip stream", append(gz(t, valid), []byte("hidden")...), ReadOptions{}, ErrTrailingData},
		{"second gzip stream", append(gz(t, valid), gz(t, tarBytes(t, []entry{file("x", []byte("x"))}))...), ReadOptions{}, ErrSecondStream},
		{"not gzip", []byte("plain text"), ReadOptions{}, ErrMalformed},
		{"empty", nil, ReadOptions{}, ErrMalformed},
		{"truncated gzip", func() []byte { b := gz(t, valid); return b[:len(b)-4] }(), ReadOptions{}, ErrMalformed},
		{"bad checksum", func() []byte { b := gz(t, valid); b[len(b)-5] ^= 0xff; return b }(), ReadOptions{}, ErrMalformed},
		{"short member", headerOnly(testRoot+"/x", 10), ReadOptions{}, ErrMalformed},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			b, err := read(t, tc.data, tc.opts)
			wantErr(t, err, tc.want)
			if b != nil {
				t.Error("a bundle was returned with the error")
			}
		})
	}
	if n := len(zeroBomb); n > 64<<10 {
		t.Errorf("gzip bomb is %d bytes compressed", n)
	}
}

// TestPadding accepts the zero padding tar tools write after the end blocks.
func TestPadding(t *testing.T) {
	raw := tarBytes(t, metadata(t, Manifest{FormatVersion: 1}))
	mustRead(t, gz(t, append(raw, make([]byte, 10240-len(raw)%10240)...)))
}

// TestMetadataCeilings pins the ceilings and checks each at its limit and one
// byte over.
func TestMetadataCeilings(t *testing.T) {
	want := map[string]int64{ManifestFile: 4 << 20, RedactionsFile: 4 << 20, ErrorsFile: 1 << 20, RunLogFile: 1 << 20}
	for name, ceiling := range want {
		if got := MetadataCeiling(name); got != ceiling {
			t.Errorf("MetadataCeiling(%s) = %d, want %d", name, got, ceiling)
		}
	}
	if MetadataCeiling("other") != 0 || MaxPayloadSize != 64<<20 || DefaultMaxTotal != 512<<20 {
		t.Errorf("payload cap %d, default total %d", MaxPayloadSize, DefaultMaxTotal)
	}
	// pad fills JSON with trailing spaces up to n bytes.
	pad := func(b []byte, n int64) []byte { return append(b, bytes.Repeat([]byte(" "), int(n)-len(b))...) }
	man := manifestJSON(t, Manifest{FormatVersion: 1})
	red := []byte(`{"files": [], "filesOmitted": 0}`)
	for _, over := range []int64{0, 1} {
		cases := map[string][]entry{
			ManifestFile:   {file(ManifestFile, pad(man, MaxManifestSize+over))},
			RedactionsFile: {file(ManifestFile, man), file(RedactionsFile, pad(red, MaxRedactionsSize+over))},
			ErrorsFile:     {file(ManifestFile, man), file(ErrorsFile, bytes.Repeat([]byte("e"), int(MaxErrorsSize+over)))},
			RunLogFile:     {file(ManifestFile, man), file(RunLogFile, bytes.Repeat([]byte("r"), int(MaxRunLogSize+over)))},
		}
		for name, es := range cases {
			t.Run(fmt.Sprintf("%s+%d", name, over), func(t *testing.T) {
				b, err := Read(bytes.NewReader(tgz(t, es...)), ReadOptions{})
				if over == 0 {
					if err != nil || !b.Metadata(name).Valid {
						t.Errorf("at the ceiling: %v", err)
					}
					return
				}
				wantErr(t, err, ErrMemberTooLarge)
			})
		}
	}
}

// TestPayloadCap accepts a payload member of exactly 64Mi at any path.
func TestPayloadCap(t *testing.T) {
	if testing.Short() {
		t.Skip("reads a 64Mi member")
	}
	big := bytes.Repeat([]byte("x\n"), MaxPayloadSize/2)
	m := Manifest{FormatVersion: 1, Items: []Item{{Path: "proxies/gw/p-0/" + ErrorsFile, Size: MaxPayloadSize, Status: ItemOK}}}
	b := mustRead(t, tgz(t, append([]entry{file("proxies/gw/p-0/"+ErrorsFile, big)}, metadata(t, m)...)...))
	if _, data, ok := b.Committed("proxies/gw/p-0/" + ErrorsFile); !ok || len(data) != MaxPayloadSize {
		t.Errorf("committed %v, %d bytes", ok, len(data))
	}
}

// TestTotalBoundary accepts an archive of exactly MaxTotal tar bytes and
// refuses it one byte lower.
func TestTotalBoundary(t *testing.T) {
	raw := tarBytes(t, append([]entry{file("a", make([]byte, 5000))}, metadata(t, Manifest{FormatVersion: 1})...))
	data := gz(t, raw)
	if _, err := read(t, data, ReadOptions{MaxTotal: int64(len(raw))}); err != nil {
		t.Errorf("at the cap: %v", err)
	}
	_, err := read(t, data, ReadOptions{MaxTotal: int64(len(raw)) - 1})
	wantErr(t, err, ErrTotalTooLarge)
}

// TestMemberCount accepts MaxPayloadMembers payload members plus the
// metadata, and refuses one more. Extended headers do not count.
func TestMemberCount(t *testing.T) {
	if testing.Short() {
		t.Skip("writes 200 001 members")
	}
	build := func(payload int) []byte {
		var b bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&b, gzip.BestSpeed)
		tw := tar.NewWriter(zw)
		for i := range payload {
			h := &tar.Header{Typeflag: tar.TypeReg, Name: fmt.Sprintf("%s/p/%06d", testRoot, i), Mode: 0o644}
			// Every 100th member gets an extended header, which must not count.
			if i%100 == 0 {
				h.PAXRecords, h.Format = map[string]string{"comment": "x"}, tar.FormatPAX
			}
			if err := tw.WriteHeader(h); err != nil {
				t.Fatal(err)
			}
		}
		writeEntries(t, tw, metadata(t, Manifest{FormatVersion: 1}))
		if err := tw.Close(); err != nil {
			t.Fatal(err)
		}
		if err := zw.Close(); err != nil {
			t.Fatal(err)
		}
		return b.Bytes()
	}
	opts := ReadOptions{MaxTotal: 1 << 30}
	b, err := Read(bytes.NewReader(build(MaxPayloadMembers)), opts)
	if err != nil {
		t.Fatalf("%d payload members: %v", MaxPayloadMembers, err)
	}
	if n := len(b.Unlisted()); n != MaxPayloadMembers {
		t.Errorf("payload members = %d", n)
	}
	_, err = Read(bytes.NewReader(build(MaxPayloadMembers+1)), opts)
	wantErr(t, err, ErrTooManyMembers)
	if err != nil && !strings.Contains(err.Error(), "200000") {
		t.Errorf("error does not name the limit: %v", err)
	}
}
