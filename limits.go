package kgwbundle

import (
	"errors"
	"fmt"
)

// Reader limits of format 1. A change to them is a format change.
const (
	// MaxPayloadSize caps every payload member, whatever its path: the
	// largest writer payload cap.
	MaxPayloadSize = 64 << 20
	// MaxManifestSize is the reader ceiling of manifest.json.
	MaxManifestSize = 4 << 20
	// MaxRedactionsSize is the reader ceiling of redactions.json.
	MaxRedactionsSize = 4 << 20
	// MaxErrorsSize is the reader ceiling of errors.txt.
	MaxErrorsSize = 1 << 20
	// MaxRunLogSize is the reader ceiling of run.log.
	MaxRunLogSize = 1 << 20
	// DefaultMaxTotal is the total cap Read uses when ReadOptions.MaxTotal is
	// not set: the writer's default size.
	DefaultMaxTotal = 512 << 20
	// MaxPathLength caps a member name in bytes, root included. Writer
	// paths are at most about 2Ki.
	MaxPathLength = 4096
	// MaxPathComponents caps the components of a member name, root
	// included. Writer paths have at most 9.
	MaxPathComponents = 32
	// maxTarPadding bounds the zero bytes after the tar end blocks, which tar
	// tools write to fill their last record.
	maxTarPadding = 1 << 20
)

// MetadataCeiling returns the reader ceiling of a format metadata file, or 0
// for any other name.
func MetadataCeiling(name string) int64 {
	switch name {
	case ManifestFile:
		return MaxManifestSize
	case RedactionsFile:
		return MaxRedactionsSize
	case ErrorsFile:
		return MaxErrorsSize
	case RunLogFile:
		return MaxRunLogSize
	}
	return 0
}

// ReadOptions tune Read.
type ReadOptions struct {
	// MaxTotal caps the uncompressed tar stream: headers, data, padding and
	// end blocks. Zero or less means DefaultMaxTotal.
	MaxTotal int64
}

// Errors Read and the decode helpers return, one per rule. Each returned
// error wraps exactly one of them; match with errors.Is.
var (
	// ErrMalformed means the input is not a complete, valid tar.gz stream.
	ErrMalformed = errors.New("malformed archive")
	// ErrLink means a member is a symbolic or hard link.
	ErrLink = errors.New("link member")
	// ErrNotRegular means a member is not a regular file: a directory,
	// device, FIFO or global header.
	ErrNotRegular = errors.New("member is not a regular file")
	// ErrUnsafePath means a member path is absolute, unclean or has a ".."
	// component.
	ErrUnsafePath = errors.New("unsafe member path")
	// ErrPathTooLong means a member path is over MaxPathLength bytes or
	// MaxPathComponents components.
	ErrPathTooLong = errors.New("member path too long")
	// ErrSecondRoot means a member is outside the archive's single root.
	ErrSecondRoot = errors.New("member outside the single root")
	// ErrDuplicate means two member paths are equal, ignoring case.
	ErrDuplicate = errors.New("duplicate member path")
	// ErrPathClash means a member path is also a directory of another member,
	// ignoring case.
	ErrPathClash = errors.New("member path is both a file and a directory")
	// ErrMemberTooLarge means a member is over the payload cap or its
	// metadata ceiling.
	ErrMemberTooLarge = errors.New("member over its size cap")
	// ErrTotalTooLarge means the uncompressed archive is over the total cap.
	ErrTotalTooLarge = errors.New("archive over the total size cap")
	// ErrTooManyMembers means the archive has more than MaxMembers entries.
	ErrTooManyMembers = errors.New("too many members")
	// ErrTrailingData means data follows the tar end blocks or the gzip
	// stream.
	ErrTrailingData = errors.New("trailing data")
	// ErrSecondStream means a second gzip stream follows the first.
	ErrSecondStream = errors.New("second gzip stream")
	// ErrMissingManifest means the archive has no manifest.json at its root.
	ErrMissingManifest = errors.New("missing manifest")
	// ErrInvalidManifest means manifest.json does not decode as a manifest
	// envelope.
	ErrInvalidManifest = errors.New("invalid manifest")
	// ErrFormatTooNew means the manifest has a newer format than FormatVersion.
	ErrFormatTooNew = errors.New("bundle format too new")
	// ErrDepth means a decoded document nests deeper than its limit.
	ErrDepth = errors.New("nesting too deep")
	// ErrTooManyNodes means a decoded document has more nodes than its limit.
	ErrTooManyNodes = errors.New("too many nodes")
	// ErrAliases means a YAML document has too many aliases, or a recursive one.
	ErrAliases = errors.New("too many YAML aliases")
)

// FormatTooNewError is the error for a manifest format newer than
// FormatVersion. It matches ErrFormatTooNew.
type FormatTooNewError struct {
	// Version is the manifest's format version.
	Version int
}

func (e *FormatTooNewError) Error() string {
	return fmt.Sprintf("bundle format %d is newer than this reader supports", e.Version)
}

// Is reports whether target is ErrFormatTooNew.
func (e *FormatTooNewError) Is(target error) bool { return target == ErrFormatTooNew }

// ruleError wraps a rule error with detail, keeping the rule first in the text.
func ruleError(rule error, format string, args ...any) error {
	return fmt.Errorf("%w: "+format, append([]any{rule}, args...)...)
}
