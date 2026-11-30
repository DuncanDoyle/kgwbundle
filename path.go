package kgwbundle

// Format metadata files at the archive root. They are not items.
const (
	// ManifestFile is the manifest.
	ManifestFile = "manifest.json"
	// ErrorsFile lists failed collectors and items.
	ErrorsFile = "errors.txt"
	// RedactionsFile lists the redactions per file.
	RedactionsFile = "redactions.json"
	// RunLogFile is the run log.
	RunLogFile = "run.log"
)

// MetadataFiles are the format metadata files, in archive order.
var MetadataFiles = [...]string{ManifestFile, ErrorsFile, RedactionsFile, RunLogFile}

// Member limits of format 1.
const (
	// MaxMembers is the most logical tar entries a bundle may hold: files
	// and directory entries, not extended headers.
	MaxMembers = 200000
	// MaxPayloadMembers is MaxMembers less the format metadata files: the most
	// payload members a writer commits.
	MaxPayloadMembers = MaxMembers - len(MetadataFiles)
)
