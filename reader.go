package kgwbundle

import (
	"archive/tar"
	"bufio"
	"bytes"
	"compress/gzip"
	"errors"
	"io"
	"path"
	"strconv"
	"strings"
)

// Read reads a tar.gz bundle from r in memory and checks it against the
// reader limits of the format. It never writes to disk, and applies the same
// limits whether r is a file or a stream such as stdin. It reads r to the end
// of the gzip stream and refuses anything after it.
//
// Each rule violation returns an error matching one of the Err values of this
// package, and no Bundle. Payload members stay bytes; only the format
// metadata is decoded.
func Read(r io.Reader, opts ReadOptions) (*Bundle, error) {
	limit := opts.MaxTotal
	if limit <= 0 {
		limit = DefaultMaxTotal
	}
	// A ByteReader leaves the gzip reader exactly at the end of its stream.
	br := bufio.NewReader(r)
	zr, err := gzip.NewReader(br)
	if err != nil {
		return nil, malformed("gzip", err)
	}
	zr.Multistream(false)
	cr := &capReader{r: zr, room: limit}
	a := archive{payload: map[string][]byte{}, meta: map[string][]byte{}, files: map[string]bool{}, dirs: map[string]bool{}}
	if err := a.readTar(tar.NewReader(cr), cr); err != nil {
		return nil, err
	}
	if err := drainPadding(cr); err != nil {
		return nil, err
	}
	if err := checkEnd(br); err != nil {
		return nil, err
	}
	return newBundle(a)
}

// malformed wraps a gzip or tar error, keeping a cap error as its own rule.
func malformed(where string, err error) error {
	if errors.Is(err, ErrTotalTooLarge) {
		return err
	}
	if err == io.EOF {
		err = io.ErrUnexpectedEOF
	}
	return ruleError(ErrMalformed, "%s: %v", where, err)
}

// capReader counts the uncompressed bytes and fails once they pass the cap.
type capReader struct {
	r    io.Reader
	room int64
}

func (c *capReader) Read(p []byte) (int, error) {
	if c.room < 0 {
		return 0, ErrTotalTooLarge
	}
	n, err := c.r.Read(p)
	if c.room -= int64(n); c.room < 0 {
		return n, ruleError(ErrTotalTooLarge, "uncompressed size")
	}
	return n, err
}

// archive is the members read so far, keyed by path below the root.
type archive struct {
	root    string
	payload map[string][]byte
	meta    map[string][]byte
	// files and dirs hold lower-cased paths, for duplicates and clashes.
	files, dirs map[string]bool
	count       int
}

// readTar reads every entry of tr; cr is the stream below tr.
func (a *archive) readTar(tr *tar.Reader, cr *capReader) error {
	for {
		h, err := tr.Next()
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return malformed("tar", err)
		}
		// Next merges extended headers into the entry it returns, so each
		// returned header is one logical entry.
		if a.count++; a.count > MaxMembers {
			return ruleError(ErrTooManyMembers, "more than %d entries", MaxMembers)
		}
		rel, err := a.checkEntry(h)
		if err != nil {
			return err
		}
		ceiling, isMeta := int64(MaxPayloadSize), false
		if c := MetadataCeiling(rel); c > 0 {
			ceiling, isMeta = c, true
		}
		if h.Size > ceiling {
			return ruleError(ErrMemberTooLarge, "%q is %d bytes, cap %d", short(h.Name), h.Size, ceiling)
		}
		if h.Size > cr.room {
			return ruleError(ErrTotalTooLarge, "%q passes the total cap", short(h.Name))
		}
		data := make([]byte, h.Size)
		if _, err := io.ReadFull(tr, data); err != nil {
			return malformed("tar member "+strconv.Quote(short(h.Name)), err)
		}
		if isMeta {
			a.meta[rel] = data
		} else {
			a.payload[rel] = data
		}
	}
}

// checkEntry applies the type and path rules to h and returns its path below
// the root.
func (a *archive) checkEntry(h *tar.Header) (string, error) {
	switch h.Typeflag {
	case tar.TypeReg:
	case tar.TypeSymlink, tar.TypeLink:
		return "", ruleError(ErrLink, "%q", short(h.Name))
	default:
		return "", ruleError(ErrNotRegular, "%q has type %q", short(h.Name), h.Typeflag)
	}
	name := h.Name
	if path.IsAbs(name) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") {
		return "", ruleError(ErrUnsafePath, "%q", short(name))
	}
	root, rel, ok := strings.Cut(name, "/")
	if !ok || root == "." {
		return "", ruleError(ErrSecondRoot, "%q is not below a root", short(name))
	}
	if a.root == "" {
		a.root = root
	} else if root != a.root {
		return "", ruleError(ErrSecondRoot, "%q is outside %q", short(name), short(a.root))
	}
	key := strings.ToLower(rel)
	if a.files[key] {
		return "", ruleError(ErrDuplicate, "%q", short(name))
	}
	if a.dirs[key] {
		return "", ruleError(ErrPathClash, "%q is also a directory", short(name))
	}
	for i := range len(key) {
		if key[i] == '/' {
			if a.files[key[:i]] {
				return "", ruleError(ErrPathClash, "%q is below a file", short(name))
			}
			a.dirs[key[:i]] = true
		}
	}
	a.files[key] = true
	return rel, nil
}

// drainPadding reads the rest of the gzip stream after the tar end: zero
// bytes up to maxTarPadding. Reaching the end also checks the gzip trailer.
func drainPadding(cr *capReader) error {
	buf := make([]byte, 32<<10)
	var n int64
	for {
		k, err := cr.Read(buf)
		if len(bytes.Trim(buf[:k], "\x00")) > 0 {
			return ruleError(ErrTrailingData, "after the tar end")
		}
		if n += int64(k); n > maxTarPadding {
			return ruleError(ErrTrailingData, "more than %d bytes of padding after the tar end", maxTarPadding)
		}
		if err == io.EOF {
			return nil
		}
		if err != nil {
			return malformed("gzip", err)
		}
	}
}

// short cuts a member name for an error message.
func short(s string) string {
	if len(s) > 256 {
		return s[:256] + "..."
	}
	return s
}

// checkEnd refuses any byte after the gzip stream.
func checkEnd(br *bufio.Reader) error {
	b, err := br.Peek(2)
	switch {
	case len(b) == 0 && err == io.EOF:
		return nil
	case len(b) == 0:
		return malformed("input", err)
	case len(b) == 2 && b[0] == 0x1f && b[1] == 0x8b:
		return ruleError(ErrSecondStream, "after the first gzip stream")
	}
	return ruleError(ErrTrailingData, "after the gzip stream")
}
