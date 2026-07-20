package db

import "time"

// FileData is one row of the files table.
type FileData struct {
	ID              int64
	Name            string
	Directory       string
	Extension       string
	SizeMB          float64
	Hash            string
	FileType        string
	PreviewString   string
	CreationTime    time.Time
	DuplicatesCount int
}

// Path returns the full file path (directory/name).
func (f FileData) Path() string {
	return f.Directory + "/" + f.Name
}

// SortColumn is a whitelisted, sortable column of the files table.
type SortColumn string

const (
	SortName       SortColumn = "name"
	SortDirectory  SortColumn = "directory"
	SortExtension  SortColumn = "extension"
	SortSize       SortColumn = "size_mb"
	SortType       SortColumn = "file_type"
	SortDuplicates SortColumn = "duplicates_count"
	SortCreated    SortColumn = "creation_time"
)

// valid reports whether c is a known sortable column (guards against injection).
func (c SortColumn) valid() bool {
	switch c {
	case SortName, SortDirectory, SortExtension, SortSize, SortType, SortDuplicates, SortCreated:
		return true
	}
	return false
}

// Query describes a filtered, sorted, paginated request over the files table.
type Query struct {
	Types          []string // file_type values to include; empty means all
	OnlyDuplicates bool
	Hash           string // exact hash match (one duplicate group); empty = all
	Sort           SortColumn
	Desc           bool
	Limit          int
	Offset         int
}
