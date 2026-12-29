/**
 * SQL on a project's database (api-v1 v1.129 and v1.130, docs/spec-sql-runs.md): a run, its rows and what the SQL page shows beside
 * them. Rows are whatever stands in the database: text to show, never HTML or a link. Anything unexpected fails closed.
 */
import { notedOf, oneOf, record, RUN_STATES, time, URL_REF, type Noted } from './database-shape';
import { boundedText, isRequestId, UUID } from './request-shape';

export const SQL_MAX = 20_000;

/** Which login a run uses. `privileged` is null when nobody looked yet. */
export type SqlLogin = { which: 'full' | 'read'; ref: string; privileged: boolean | null };

export type SqlStatement = { row_count: number; cut: boolean; affected: number | null; ms: number };
/** Every value is the text Postgres prints; null is a NULL. */
export type SqlResult = { columns: string[]; rows: Array<Array<string | null>> };
export type SqlTable = { schema: string; name: string; columns: string[] };

export type SqlRun = {
	id: string;
	/** A `try` ran and was rolled back, a `change` is kept. */
	kind: 'read' | 'tables' | 'try' | 'change';
	sql: string;
	via: 'console' | 'mcp';
	state: (typeof RUN_STATES)[number];
	wait: Noted | null;
	reason: Noted | null;
	/** What Postgres said. `statement` and `position` count from 1, 0 when not known; `position` is in the whole text. */
	error: { code: string; message: string; statement: number; position: number } | null;
	/** Whoever ran it, or whose agent did; '' for a person who is gone. */
	person: string;
	client_name: string;
	created_at: string;
	/** A try without its last guard, because the login may not create temporary tables. */
	unguarded: boolean;
	statements: SqlStatement[];
};

export type SqlOutcome = SqlRun & { results: SqlResult[]; tables: SqlTable[]; tables_cut: boolean; rows_gone: boolean };

/** `id` is '' for an access that someone else allowed: only they can end it here. */
export type SqlAccess = { id: string; client_name: string; until: string };
export type SqlOverview = { runs: SqlRun[]; login: SqlLogin; change_login: SqlLogin; access: SqlAccess[]; blocked: Noted | null };

/** Whether a run may change data, also when it is rolled back. */
export function sqlWrites(kind: SqlRun['kind']): boolean {
	return kind === 'try' || kind === 'change';
}

function count(value: unknown): number | null {
	return typeof value === 'number' && Number.isSafeInteger(value) && value >= 0 ? value : null;
}

/** Every item parsed, or null when one is not what it should be. */
function all<T>(value: unknown, parse: (item: unknown) => T | null): T[] | null {
	if (!Array.isArray(value)) return null;
	const items = value.map(parse);
	return items.every((item) => item != null) ? (items as T[]) : null;
}

const text = (value: unknown) => (typeof value === 'string' ? value : null);

function statementOf(value: unknown): SqlStatement | null {
	const rec = record(value);
	const row_count = count(rec?.row_count);
	const ms = count(rec?.ms);
	const affected = rec?.affected === null ? null : (count(rec?.affected) ?? undefined);
	if (!rec || row_count == null || ms == null || affected === undefined || typeof rec.cut !== 'boolean') return null;
	return { row_count, ms, affected, cut: rec.cut };
}

function errorOf(value: unknown): SqlRun['error'] | undefined {
	if (value === null) return null;
	const rec = record(value);
	const code = rec && boundedText(rec, 'code', 5);
	const message = rec && boundedText(rec, 'message', 1000);
	const statement = count(rec?.statement);
	const position = count(rec?.position);
	return code != null && message != null && statement != null && position != null ? { code, message, statement, position } : undefined;
}

export function parseSqlRun(value: unknown): SqlRun | null {
	const rec = record(value);
	if (!rec) return null;
	const id = boundedText(rec, 'id', 36);
	const kind = oneOf(['read', 'tables', 'try', 'change'], rec.kind);
	const sql = boundedText(rec, 'sql', 2 * SQL_MAX);
	const via = oneOf(['console', 'mcp'], rec.via);
	const state = oneOf(RUN_STATES, rec.state);
	const error = errorOf(rec.error);
	const name = boundedText(rec, 'by_name', 200);
	const email = boundedText(rec, 'by_email', 320);
	const client_name = boundedText(rec, 'client_name', 200);
	const created_at = time(rec.created_at);
	const statements = all(rec.statements, statementOf);
	if (!id || !UUID.test(id) || !kind || sql == null || !via || !state || error === undefined || name == null || email == null) return null;
	if (client_name == null || !created_at || !statements || typeof rec.unguarded !== 'boolean') return null;
	return { id, kind, sql, via, state, wait: notedOf(rec.wait), reason: notedOf(rec.reason), error, person: name || email, client_name, created_at, unguarded: rec.unguarded, statements };
}

function resultOf(value: unknown): SqlResult | null {
	const rec = record(value);
	const columns = all(rec?.columns, text);
	const rows = rec?.rows;
	if (!columns || !Array.isArray(rows)) return null;
	const fits = (row: unknown) => Array.isArray(row) && row.length === columns.length && row.every((cell) => cell === null || typeof cell === 'string');
	return rows.every(fits) ? { columns, rows } : null;
}

function tableOf(value: unknown): SqlTable | null {
	const rec = record(value);
	const schema = text(rec?.schema);
	const name = text(rec?.name);
	const columns = all(rec?.columns, text);
	return schema != null && name != null && columns ? { schema, name, columns } : null;
}

/** `GET /v1/sql-runs/{id}`. */
export function parseSqlOutcome(value: unknown): SqlOutcome | null {
	const rec = record(value);
	const run = parseSqlRun(value);
	const results = all(rec?.results, resultOf);
	const tables = all(rec?.tables, tableOf);
	if (!rec || !run || !results || !tables || typeof rec.tables_cut !== 'boolean' || typeof rec.rows_gone !== 'boolean') return null;
	return { ...run, results, tables, tables_cut: rec.tables_cut, rows_gone: rec.rows_gone };
}

export function parseSqlLogin(value: unknown): SqlLogin | null {
	const rec = record(value);
	const which = oneOf(['full', 'read'], rec?.which);
	const ref = rec && boundedText(rec, 'ref', 120);
	if (!rec || !which || !ref || !URL_REF.test(ref) || (rec.privileged !== null && typeof rec.privileged !== 'boolean')) return null;
	return { which, ref, privileged: rec.privileged };
}

function accessOf(value: unknown): SqlAccess | null {
	const rec = record(value);
	const id = rec && boundedText(rec, 'id', 66);
	const client_name = rec && boundedText(rec, 'client_name', 200);
	const until = time(rec?.until);
	return id != null && (id === '' || isRequestId(id)) && client_name != null && until ? { id, client_name, until } : null;
}

/** `GET …/databases/{name}/sql-runs`. */
export function parseSqlOverview(value: unknown): SqlOverview | null {
	const rec = record(value);
	const runs = all(rec?.items, parseSqlRun);
	const login = parseSqlLogin(rec?.login);
	const change_login = parseSqlLogin(rec?.change_login);
	const access = all(rec?.access, accessOf);
	if (!rec || !runs || !login || !change_login || !access) return null;
	return { runs, login, change_login, access, blocked: notedOf(rec.blocked) };
}

/** A result as tab-separated text, for a spreadsheet: a tab or a line break inside a value becomes a space. */
export function resultText(result: SqlResult): string {
	const cell = (value: string | null) => (value ?? '').replace(/[\t\r\n]+/g, ' ');
	return [result.columns, ...result.rows].map((row) => row.map(cell).join('\t')).join('\n');
}

/** The line of the whole text, from 1, that a position from 1 stands on. Postgres counts characters, not UTF-16 units. */
export function lineAt(sql: string, position: number): number {
	return [...sql].slice(0, position - 1).filter((char) => char === '\n').length + 1;
}

export function tableName(table: Pick<SqlTable, 'schema' | 'name'>): string {
	return `${table.schema}.${table.name}`;
}

/** After the dot any plain lower-case word stands as it is, a reserved one too; before it only `public` surely does. */
export function tableSelect(table: Pick<SqlTable, 'schema' | 'name'>): string {
	const quoted = (name: string) => `"${name.replaceAll('"', '""')}"`;
	const schema = table.schema === 'public' ? table.schema : quoted(table.schema);
	const name = /^[a-z_][a-z0-9_]*$/.test(table.name) ? table.name : quoted(table.name);
	return `select * from ${schema}.${name} limit 50`;
}
