package kgwbundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"strings"
	"testing"
)

// hostileCase is a hostile archive and the rule error Read returns for it.
type hostileCase struct {
	name string
	data []byte
	opts ReadOptions
	want error
}

// TestHostileArchives checks that each hostile archive is refused with the
// error of its rule, from memory and through a pipe.
func TestHostileArchives(t *testing.T) {
	for _, tc := range hostileCases(t) {
		t.Run(tc.name, func(t *testing.T) {
			b, err := read(t, tc.data, tc.opts)
			wantErr(t, err, tc.want)
			if b != nil {
				t.Error("a bundle was returned with the error")
			}
		})
	}
}

// hostileCases builds the hostile archives, one per rule and variant.
func hostileCases(t testing.TB) []hostileCase {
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
	// sparse is twelve 64Mi sparse members of one physical byte each, built by
	// hand since tar.Writer refuses sparse headers: 768Mi logical, 128Mi cap.
	sparse := func(member func(i int) []byte) []byte {
		var raw []byte
		for i := range 12 {
			raw = append(raw, member(i)...)
		}
		return gz(t, append(raw, valid...))
	}
	paxSparse := func(i int, kv ...string) []byte {
		recs := paxRecords(kv...)
		b := append(rawHeader(fmt.Sprintf("%s/PaxHeaders/s%d", testRoot, i), tar.TypeXHeader, int64(len(recs)), false, nil), padBlock(recs)...)
		return b
	}
	sparse01 := sparse(func(i int) []byte {
		b := paxSparse(i, "GNU.sparse.size", "67108864", "GNU.sparse.numblocks", "1", "GNU.sparse.map", "67108863,1")
		b = append(b, rawHeader(fmt.Sprintf("%s/s%d", testRoot, i), tar.TypeReg, 1, false, nil)...)
		return append(b, padBlock([]byte("x"))...)
	})
	sparse10 := sparse(func(i int) []byte {
		name := fmt.Sprintf("%s/s%d", testRoot, i)
		b := paxSparse(i, "GNU.sparse.major", "1", "GNU.sparse.minor", "0", "GNU.sparse.name", name, "GNU.sparse.realsize", "67108864")
		data := append(padBlock([]byte("1\n67108863\n1\n")), 'x')
		b = append(b, rawHeader(name, tar.TypeReg, int64(len(data)), false, nil)...)
		return append(b, padBlock(data)...)
	})
	sparseOld := sparse(func(i int) []byte {
		b := rawHeader(fmt.Sprintf("%s/s%d", testRoot, i), tar.TypeGNUSparse, 1, true, func(blk []byte) {
			copy(blk[386:398], fmt.Sprintf("%011o\x00", 67108863))
			copy(blk[398:410], fmt.Sprintf("%011o\x00", 1))
			copy(blk[483:495], fmt.Sprintf("%011o\x00", 67108864))
		})
		return append(b, padBlock([]byte("x"))...)
	})
	if n := len(zeroBomb); n > 64<<10 {
		t.Errorf("gzip bomb is %d bytes compressed", n)
	}
	dir := func(name string) entry { return entry{name: testRoot + "/" + name, typ: tar.TypeDir} }
	// newer is a newer format that changes the type of a known field.
	newer := []byte(`{"kind":"BundleManifest","item":{"formatVersion":2,"items":"a changed type"}}`)
	deep := []byte(`{"kind":"BundleManifest","item":{"formatVersion":1,"x":` + strings.Repeat("[", 200) + strings.Repeat("]", 200) + `}}`)
	badName := gz(t, append(append(rawHeader(testRoot+"/a\xff", tar.TypeReg, 1, false, nil), padBlock([]byte("x"))...), valid...))
	// orphan ends the archive with an extension record of two blocks in place
	// of the end blocks, so the byte count alone matches a proper end.
	orphan := func(typ byte, body []byte, gnu bool) []byte {
		raw := append(append([]byte{}, valid[:len(valid)-1024]...), rawHeader(testRoot+"/x", typ, int64(len(body)), gnu, nil)...)
		return gz(t, append(raw, padBlock(body)...))
	}
	return []hostileCase{
		{"no manifest", tgz(t, file("a", []byte("x"))), ReadOptions{}, ErrMissingManifest},
		{"newer format", tgz(t, metadata(t, Manifest{FormatVersion: FormatVersion + 1})...), ReadOptions{}, ErrFormatTooNew},
		{"newer format with a changed field", tgz(t, file(ManifestFile, newer)), ReadOptions{}, ErrFormatTooNew},
		{"invalid manifest", tgz(t, file(ManifestFile, []byte(`{"kind":"BundleManifest","item":`))), ReadOptions{}, ErrInvalidManifest},
		{"deep manifest", tgz(t, file(ManifestFile, deep)), ReadOptions{}, ErrDepth},
		{"no tar end blocks", gz(t, valid[:len(valid)-1024]), ReadOptions{}, ErrMalformed},
		{"one tar end block", gz(t, valid[:len(valid)-512]), ReadOptions{}, ErrMalformed},
		{"orphaned PAX record at the end", orphan(tar.TypeXHeader, paxRecords("comment", "x"), false), ReadOptions{}, ErrMalformed},
		{"orphaned GNU long name at the end", orphan(tar.TypeGNULongName, []byte(testRoot+"/long"), true), ReadOptions{}, ErrMalformed},
		{"duplicate directory", with(dir("d/"), dir("d/")), ReadOptions{}, ErrDuplicate},
		{"case duplicate directory", with(dir("d/"), dir("D/")), ReadOptions{}, ErrDuplicate},
		{"duplicate root directory", with(entry{name: testRoot + "/", typ: tar.TypeDir}, entry{name: testRoot + "/", typ: tar.TypeDir}), ReadOptions{}, ErrDuplicate},
		// U+017F (long s) folds to "s" under Unicode simple case folding; ToLower misses it.
		{"case fold duplicate", with(file("s.txt", []byte("x")), file("ſ.txt", []byte("y"))), ReadOptions{}, ErrDuplicate},
		{"name not UTF-8", badName, ReadOptions{}, ErrUnsafePath},
		{"symlink", with(entry{name: testRoot + "/l", typ: tar.TypeSymlink, link: "/etc/passwd"}), ReadOptions{}, ErrLink},
		{"hardlink", with(entry{name: testRoot + "/l", typ: tar.TypeLink, link: testRoot + "/manifest.json"}), ReadOptions{}, ErrLink},
		{"PAX sparse 0.1", sparse01, ReadOptions{MaxTotal: 128 << 20}, ErrNotRegular},
		{"PAX sparse 1.0", sparse10, ReadOptions{MaxTotal: 128 << 20}, ErrNotRegular},
		{"old GNU sparse", sparseOld, ReadOptions{MaxTotal: 128 << 20}, ErrNotRegular},
		{"path too long", with(file(strings.Repeat("a", MaxPathLength), []byte("x"))), ReadOptions{}, ErrPathTooLong},
		{"too many components", with(file(strings.Repeat("a/", MaxPathComponents)+"x", []byte("x"))), ReadOptions{}, ErrPathTooLong},
		{"directory below a file", with(file("a", []byte("x")), entry{name: testRoot + "/a/", typ: tar.TypeDir}), ReadOptions{}, ErrPathClash},
		{"file at a directory", with(entry{name: testRoot + "/A/", typ: tar.TypeDir}, file("a", []byte("x"))), ReadOptions{}, ErrPathClash},
		{"directory with data", gz(t, append(append(rawHeader(testRoot+"/d/", tar.TypeDir, 1, false, nil), padBlock([]byte("x"))...), valid...)), ReadOptions{}, ErrMalformed},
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
}

// TestPathLimits accepts a path at both limits.
func TestPathLimits(t *testing.T) {
	long := testRoot + "/" + strings.Repeat("a", MaxPathLength-len(testRoot)-1)
	deep := strings.Repeat("d/", MaxPathComponents-2) + "x"
	b := mustRead(t, tgz(t, append([]entry{{name: long, data: []byte("x")}, file(deep, []byte("x"))}, metadata(t, Manifest{FormatVersion: 1})...)...))
	if n := len(b.Unlisted()); n != 2 {
		t.Errorf("unlisted = %d", n)
	}
}

// TestDirectoryEntries reads a tar czf style archive: a directory entry
// before its files, counted as members.
func TestDirectoryEntries(t *testing.T) {
	m := Manifest{FormatVersion: 1, Items: []Item{{Path: "proxies/gw/a.log", Size: 1, Status: ItemOK}}}
	es := []entry{
		{name: testRoot + "/", typ: tar.TypeDir},
		{name: testRoot + "/proxies/", typ: tar.TypeDir},
		{name: testRoot + "/proxies/gw/", typ: tar.TypeDir},
		file("proxies/gw/a.log", []byte("x")),
		{name: testRoot + "/empty/", typ: tar.TypeDir},
	}
	b := mustRead(t, tgz(t, append(es, metadata(t, m)...)...))
	if _, _, ok := b.Committed("proxies/gw/a.log"); !ok || len(b.Unlisted()) != 0 || b.Root() != testRoot {
		t.Errorf("committed %v, unlisted %v, root %q", ok, b.Unlisted(), b.Root())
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
	// build writes payload files, after dir directory entries.
	build := func(payload, dir int) []byte {
		var b bytes.Buffer
		zw, _ := gzip.NewWriterLevel(&b, gzip.BestSpeed)
		tw := tar.NewWriter(zw)
		for i := range dir {
			if err := tw.WriteHeader(&tar.Header{Typeflag: tar.TypeDir, Name: fmt.Sprintf("%s/d%d/", testRoot, i), Mode: 0o755}); err != nil {
				t.Fatal(err)
			}
		}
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
	b, err := Read(bytes.NewReader(build(MaxPayloadMembers, 0)), opts)
	if err != nil {
		t.Fatalf("%d payload members: %v", MaxPayloadMembers, err)
	}
	if n := len(b.Unlisted()); n != MaxPayloadMembers {
		t.Errorf("payload members = %d", n)
	}
	_, err = Read(bytes.NewReader(build(MaxPayloadMembers+1, 0)), opts)
	wantErr(t, err, ErrTooManyMembers)
	if err != nil && !strings.Contains(err.Error(), "200000") {
		t.Errorf("error does not name the limit: %v", err)
	}
	// A directory entry counts as a member.
	_, err = Read(bytes.NewReader(build(MaxPayloadMembers, 1)), opts)
	wantErr(t, err, ErrTooManyMembers)
}
