package audit

// SQL runs (api-v1 v1.129, docs/spec-sql-runs.md). No row holds the text of a
// statement or a result. Detail "request" names the request in each of its rows.
const (
	ActionSQLRun           = "sql.run"
	ActionSQLAccessRequest = "sql.access.request"
	ActionSQLAccessApprove = "sql.access.approve"
	ActionSQLAccessDecline = "sql.access.decline"
	ActionSQLAccessEnd     = "sql.access.end"
)
