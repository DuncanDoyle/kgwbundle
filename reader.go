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
	"unicode"
	"unicode/utf8"
)

// Read reads a tar.gz bundle from r in memory and checks it against the
// reader limits of the format. It never writes to disk, and applies the same
// limits whether r is a file or a stream such as stdin. It reads r to the end
// of the gzip stream and refuses anything after it.
//
// Each rule violation returns an error matching one of the Err values of this
// package, and no Bundle. Payload members stay bytes; only the format
// metadata is decoded. A payload that fails its bounded decode later makes
// its item unusable as evidence, never the archive unreadable: see
// DecodeEvidence.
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
	a := archive{payload: map[string][]byte{}, meta: map[string][]byte{}, files: map[string]bool{},
		dirs: map[string]bool{}, explicit: map[string]bool{}, alloc: limit}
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
	read int64 // bytes read so far
	// tail keeps the first bytes read since it was last emptied, up to its capacity.
	tail []byte
}

func (c *capReader) Read(p []byte) (int, error) {
	if c.room < 0 {
		return 0, ErrTotalTooLarge
	}
	n, err := c.r.Read(p)
	c.read += int64(n)
	c.tail = append(c.tail, p[:min(n, cap(c.tail)-len(c.tail))]...)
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
	// files, dirs and explicit hold case-folded paths (foldKey): dirs every
	// parent directory, explicit the directory entries read.
	files, dirs, explicit map[string]bool
	rootSeen              bool // the root directory entry was read
	count                 int
	// alloc is what member data may still allocate, from the total cap.
	alloc int64
}

// blockSize is the tar block size.
const blockSize = 512

// readTar reads every entry of tr; cr is the stream below tr.
func (a *archive) readTar(tr *tar.Reader, cr *capReader) error {
	var pad int64 // padding after the last member's data, which Next skips
	cr.tail = make([]byte, 0, blockSize+2*blockSize)
	for {
		before := cr.read
		cr.tail = cr.tail[:0]
		h, err := tr.Next()
		if err == io.EOF {
			// Go returns io.EOF after zero, one or two end blocks, also when an
			// extension record took their place; the format requires two zero blocks.
			if cr.read-before != pad+2*blockSize || !zero(cr.tail[pad:]) {
				return ruleError(ErrMalformed, "tar: missing end blocks")
			}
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
		rel, dir, err := a.checkEntry(h)
		if err != nil {
			return err
		}
		if dir {
			if h.Size != 0 {
				return ruleError(ErrMalformed, "directory %q has data", short(h.Name))
			}
			pad = 0
			continue
		}
		ceiling, isMeta := int64(MaxPayloadSize), false
		if c := MetadataCeiling(rel); c > 0 {
			ceiling, isMeta = c, true
		}
		if h.Size > ceiling {
			return ruleError(ErrMemberTooLarge, "%q is %d bytes, cap %d", short(h.Name), h.Size, ceiling)
		}
		// Allocations are charged against the cap too, so no header can make
		// the reader allocate more than MaxTotal in all.
		if h.Size > cr.room || h.Size > a.alloc {
			return ruleError(ErrTotalTooLarge, "%q passes the total cap", short(h.Name))
		}
		a.alloc -= h.Size
		data := make([]byte, h.Size)
		if _, err := io.ReadFull(tr, data); err != nil {
			return malformed("tar member "+strconv.Quote(short(h.Name)), err)
		}
		pad = (blockSize - h.Size%blockSize) % blockSize
		if isMeta {
			a.meta[rel] = data
		} else {
			a.payload[rel] = data
		}
	}
}

// zero reports whether b holds only zero bytes.
func zero(b []byte) bool { return len(bytes.Trim(b, "\x00")) == 0 }

// foldKey returns s with each rune replaced by the smallest rune of its
// Unicode simple case folding orbit, so two valid UTF-8 names have the same
// key exactly when strings.EqualFold reports them equal.
func foldKey(s string) string {
	ascii := true
	for i := range len(s) {
		if s[i] >= utf8.RuneSelf {
			ascii = false
			break
		}
	}
	if ascii {
		return strings.ToUpper(s) // in ASCII, the smallest rune of each orbit is the upper case letter
	}
	var b strings.Builder
	b.Grow(len(s))
	for _, r := range s {
		m := r
		for f := unicode.SimpleFold(r); f != r; f = unicode.SimpleFold(f) {
			m = min(m, f)
		}
		b.WriteRune(m)
	}
	return b.String()
}

// checkEntry applies the type and path rules to h. It returns the path below
// the root, empty for the root directory, and whether h is a directory.
func (a *archive) checkEntry(h *tar.Header) (string, bool, error) {
	// Go reports a PAX sparse member as regular, with its logical size.
	for k := range h.PAXRecords {
		if strings.HasPrefix(k, "GNU.sparse.") {
			return "", false, ruleError(ErrNotRegular, "%q is a sparse file", short(h.Name))
		}
	}
	dir := false
	switch h.Typeflag {
	case tar.TypeReg:
	case tar.TypeDir:
		dir = true
	case tar.TypeSymlink, tar.TypeLink:
		return "", false, ruleError(ErrLink, "%q", short(h.Name))
	default:
		return "", false, ruleError(ErrNotRegular, "%q has type %q", short(h.Name), h.Typeflag)
	}
	name := h.Name
	if dir {
		name = strings.TrimSuffix(name, "/")
	}
	// Bounded first: the prefix loop below costs the square of the length.
	if len(name) > MaxPathLength || strings.Count(name, "/") >= MaxPathComponents {
		return "", false, ruleError(ErrPathTooLong, "%q: over %d bytes or %d components", short(name), MaxPathLength, MaxPathComponents)
	}
	if !utf8.ValidString(name) {
		return "", false, ruleError(ErrUnsafePath, "%q is not UTF-8", short(name))
	}
	if name == "" || path.IsAbs(name) || path.Clean(name) != name || name == ".." || strings.HasPrefix(name, "../") {
		return "", false, ruleError(ErrUnsafePath, "%q", short(name))
	}
	root, rel, ok := strings.Cut(name, "/")
	if (!ok && !dir) || root == "." {
		return "", false, ruleError(ErrSecondRoot, "%q is not below a root", short(name))
	}
	if a.root == "" {
		a.root = root
	} else if root != a.root {
		return "", false, ruleError(ErrSecondRoot, "%q is outside %q", short(name), short(a.root))
	}
	if rel == "" {
		if a.rootSeen {
			return "", false, ruleError(ErrDuplicate, "%q", short(name))
		}
		a.rootSeen = true
		return "", true, nil // the root directory itself
	}
	key := foldKey(rel)
	switch {
	case a.files[key] && dir:
		return "", false, ruleError(ErrPathClash, "%q is also a file", short(name))
	case a.files[key], a.explicit[key] && dir:
		return "", false, ruleError(ErrDuplicate, "%q", short(name))
	case a.dirs[key] && !dir:
		return "", false, ruleError(ErrPathClash, "%q is also a directory", short(name))
	}
	for i := range len(key) {
		if key[i] == '/' {
			if a.files[key[:i]] {
				return "", false, ruleError(ErrPathClash, "%q is below a file", short(name))
			}
			a.dirs[key[:i]] = true
		}
	}
	if dir {
		a.dirs[key], a.explicit[key] = true, true
	} else {
		a.files[key] = true
	}
	return rel, dir, nil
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
