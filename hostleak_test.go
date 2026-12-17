package kgwbundle

import (
	"bytes"
	"compress/gzip"
	"io"
	"io/fs"
	"net"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

// homeLAN matches 192.168.0.0/16, the usual home and office network range.
var homeLAN = regexp.MustCompile(`\b192\.168\.\d{1,3}\.\d{1,3}\b`)

// TestTestdataHasNoHostDetails: no file under testdata holds a home-network
// address, or the address, name or home directory of the machine running the test. Archives
// are searched decompressed; damaged ones as far as they decompress.
func TestTestdataHasNoHostDetails(t *testing.T) {
	needles := hostNeedles(t)
	files := 0
	err := filepath.WalkDir("testdata", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return err
		}
		files++
		data := readMaybeGzip(t, path)
		// Messages never echo the value: CI logs are public.
		if homeLAN.Match(data) {
			t.Errorf("%s holds a 192.168.0.0/16 address; use a documentation address (RFC 5737)", path)
		}
		for _, n := range needles {
			if bytes.Contains(data, []byte(n)) {
				t.Errorf("%s holds this machine's network address, hostname or home directory", path)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if files == 0 {
		t.Fatal("found no testdata files")
	}
}

// hostNeedles returns this machine's non-loopback IPv4 addresses, hostname
// and home directory (each when specific enough to search for).
func hostNeedles(t *testing.T) []string {
	t.Helper()
	var out []string
	addrs, err := net.InterfaceAddrs()
	if err != nil {
		t.Fatal(err)
	}
	for _, a := range addrs {
		if n, ok := a.(*net.IPNet); ok && n.IP.To4() != nil && !n.IP.IsLoopback() && !n.IP.IsLinkLocalUnicast() {
			out = append(out, n.IP.String())
		}
	}
	if h, err := os.Hostname(); err == nil && len(h) >= 6 && h != "localhost" {
		out = append(out, h)
	}
	if h, err := os.UserHomeDir(); err == nil && len(h) >= 6 {
		out = append(out, h)
	}
	return out
}

// readMaybeGzip returns a file's bytes, decompressed when it is gzip, keeping
// whatever decompressed before an error.
func readMaybeGzip(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasSuffix(path, ".gz") {
		return raw
	}
	zr, err := gzip.NewReader(bytes.NewReader(raw))
	if err != nil {
		return raw
	}
	data, _ := io.ReadAll(zr)
	return append(data, raw...)
}
