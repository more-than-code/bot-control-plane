package store

import "context"

// Every sealed value of the database, for the change from one key to another
// (api-v1 v1.144, docs/spec-keys-in-kms.md).

// SealedTable is a table that holds sealed values.
type SealedTable string

const (
	SealedEnvValues     SealedTable = "env_values"
	SealedRetiredValues SealedTable = "env_retired_values"
	SealedProjectFiles  SealedTable = "project_files"
	SealedRegistries    SealedTable = "registries"
	SealedHostFiles     SealedTable = "host_file_versions"
	SealedBackupStorage SealedTable = "backup_storage"
	SealedDatabases     SealedTable = "project_databases"
	SealedSQLResults    SealedTable = "sql_runs"
	SealedOwnCommands   SealedTable = "host_commands"
	SealedSettings      SealedTable = "server_settings"
	SealedPictureKeys   SealedTable = "report_pictures"
	SealedConnection    SealedTable = "feedback_connection"
)

// Text reports whether the table keeps its sealed value as text, which says its
// form itself.
func (t SealedTable) Text() bool { return t == SealedPictureKeys || t == SealedConnection }

// SealedTables are all of them.
var SealedTables = []SealedTable{SealedSettings, SealedEnvValues, SealedRetiredValues, SealedProjectFiles, SealedRegistries, SealedHostFiles,
	SealedBackupStorage, SealedDatabases, SealedSQLResults, SealedOwnCommands, SealedPictureKeys, SealedConnection}

// SealedCell is one nonce with its ciphertext. For a table that is Text,
// Ciphertext is the column's text and there is no nonce.
type SealedCell struct{ Nonce, Ciphertext []byte }

// SealedRow is one row of a table.
type SealedRow struct {
	Table SealedTable
	// ID names the row, and holds what its values are bound to: project, set and
	// key; the row's number, project, set and key; project and name; project and
	// host; host, name and version; organization and id; project and id; id;
	// id; name; id; id.
	ID []string
	// Cells are the row's sealed values. A registry's second one is its refresh
	// token.
	Cells []SealedCell
	// KeyVersion is 0 for a table that is Text.
	KeyVersion int
}

// SealedCount is how many rows hold a sealed value, and how many of them are not
// sealed for the keys asked about.
type SealedCount struct{ Old, Total int }

// SealedRowStore finds and replaces sealed values.
type SealedRowStore interface {
	// ListOldSealed is the next rows of a table, after the row named after (nil
	// for the first), whose values do not begin with prefix, the mark of the keys
	// in use. An empty prefix is the mark of no keys: every row counts as old.
	ListOldSealed(ctx context.Context, table SealedTable, prefix []byte, after []string, limit int) ([]SealedRow, error)
	// ReplaceSealed writes next over old, unless the row changed since. It says
	// whether it did. No other column changes, and no replaced env value is kept.
	ReplaceSealed(ctx context.Context, old, next SealedRow) (bool, error)
	// CountSealed counts every table.
	CountSealed(ctx context.Context, prefix []byte) (SealedCount, error)
	// CountFirstForm is how many values are in the form of one key for everything.
	CountFirstForm(ctx context.Context) (int, error)
}
