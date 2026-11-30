package kgwbundle

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"testing"
	"time"
)

const testRoot = "kgwctl-bundle-20261130-100000"

// entry is one tar entry of a synthetic archive. A zero typ is a regular
// file; size, when set, overrides len(data) in the header only.
type entry struct {
	name string
	data []byte
	typ  byte
	link string
	size int64
}

// file is a regular entry below testRoot.
func file(name string, data []byte) entry { return entry{name: testRoot + "/" + name, data: data} }

// tarBytes writes entries as an uncompressed tar stream with its end blocks.
func tarBytes(t testing.TB, entries []entry) []byte {
	t.Helper()
	var b bytes.Buffer
	tw := tar.NewWriter(&b)
	writeEntries(t, tw, entries)
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

func writeEntries(t testing.TB, tw *tar.Writer, entries []entry) {
	t.Helper()
	mod := time.Date(2026, 11, 30, 10, 0, 0, 0, time.UTC)
	for _, e := range entries {
		h := &tar.Header{Typeflag: tar.TypeReg, Name: e.name, Size: int64(len(e.data)), Mode: 0o644, ModTime: mod, Linkname: e.link}
		if e.typ != 0 {
			h.Typeflag = e.typ
			h.Size = 0
		}
		if e.typ == tar.TypeXGlobalHeader {
			h = &tar.Header{Typeflag: e.typ, PAXRecords: map[string]string{"comment": "g"}}
		}
		if e.size != 0 {
			h.Size = e.size
		}
		if err := tw.WriteHeader(h); err != nil {
			t.Fatal(err)
		}
		if _, err := tw.Write(e.data); err != nil {
			t.Fatal(err)
		}
	}
}

// rawHeader builds a 512-byte header block by hand, for entries tar.Writer
// refuses to write. gnu selects the old GNU magic; set edits the block.
func rawHeader(name string, typ byte, size int64, gnu bool, set func(blk []byte)) []byte {
	blk := make([]byte, 512)
	copy(blk[0:100], name)
	copy(blk[100:108], "0000644\x00")
	copy(blk[108:116], "0000000\x00")
	copy(blk[116:124], "0000000\x00")
	copy(blk[124:136], fmt.Sprintf("%011o\x00", size))
	copy(blk[136:148], "00000000000\x00")
	blk[156] = typ
	if gnu {
		copy(blk[257:265], "ustar  \x00")
	} else {
		copy(blk[257:265], "ustar\x0000")
	}
	if set != nil {
		set(blk)
	}
	copy(blk[148:156], "        ")
	var sum int64
	for _, b := range blk {
		sum += int64(b)
	}
	copy(blk[148:156], fmt.Sprintf("%06o\x00 ", sum))
	return blk
}

// padBlock pads b to a multiple of 512 bytes.
func padBlock(b []byte) []byte { return append(b, make([]byte, (512-len(b)%512)%512)...) }

// paxRecords encodes key, value pairs as PAX records, in order.
func paxRecords(kv ...string) []byte {
	var b []byte
	for i := 0; i+1 < len(kv); i += 2 {
		rec := " " + kv[i] + "=" + kv[i+1] + "\n"
		n := len(rec) + 1
		for len(fmt.Sprint(n))+len(rec) != n {
			n++
		}
		b = append(b, fmt.Sprintf("%d%s", n, rec)...)
	}
	return b
}

// gz compresses raw as one gzip stream.
func gz(t testing.TB, raw []byte) []byte {
	t.Helper()
	var b bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&b, gzip.BestSpeed)
	if _, err := zw.Write(raw); err != nil {
		t.Fatal(err)
	}
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return b.Bytes()
}

// tgz is the tar.gz of entries.
func tgz(t testing.TB, entries ...entry) []byte { return gz(t, tarBytes(t, entries)) }

// manifestJSON encodes m in the manifest envelope.
func manifestJSON(t testing.TB, m Manifest) []byte {
	t.Helper()
	b, err := json.MarshalIndent(map[string]any{"schemaVersion": "kgwctl.kgateway.dev/v1alpha1", "kind": "BundleManifest", "item": m}, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	return append(b, '\n')
}

// metadata returns the four metadata entries in archive order, around m.
func metadata(t testing.TB, m Manifest) []entry {
	return []entry{
		file(ManifestFile, manifestJSON(t, m)),
		file(ErrorsFile, []byte("c: failed: boom\n")),
		file(RedactionsFile, []byte("{\"files\": [\n], \"filesOmitted\": 0}\n")),
		file(RunLogFile, []byte("started\n")),
	}
}

// read reads data from memory and through a pipe, as stdin would be, and
// fails the test when the two disagree on the error.
func read(t *testing.T, data []byte, opts ReadOptions) (*Bundle, error) {
	t.Helper()
	b, err := Read(bytes.NewReader(data), opts)
	pr, pw := io.Pipe()
	go func() {
		_, werr := pw.Write(data)
		pw.CloseWithError(werr)
	}()
	_, perr := Read(pr, opts)
	_ = pr.Close()
	if (err == nil) != (perr == nil) || (err != nil && err.Error() != perr.Error()) {
		t.Errorf("file read error %v, pipe read error %v", err, perr)
	}
	return b, err
}

// mustRead reads data and fails the test on an error.
func mustRead(t *testing.T, data []byte) *Bundle {
	t.Helper()
	b, err := read(t, data, ReadOptions{})
	if err != nil {
		t.Fatalf("Read: %v", err)
	}
	return b
}

// wantErr checks that err matches target.
func wantErr(t *testing.T, err, target error) {
	t.Helper()
	if !errors.Is(err, target) {
		t.Errorf("error = %v, want %v", err, target)
	}
}
