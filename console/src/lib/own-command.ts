/**
 * One approved command on the server that runs Deploybot itself (api-v1 v1.145, docs/spec-ssh-own-server.md). The
 * command, its reason and the agent's name are the agent's words, and the output is the server's: plain text, never a
 * link. Anything unexpected fails closed (null).
 */
import { oneOf, record, time } from './database-shape.ts';
import { t, type TextKey } from './i18n.ts';
import { parseOwnCommand, type CommandState, type OwnCommand } from './own-command-shape.ts';
import { boundedText, nameField, UUID } from './request-shape.ts';
import { APPROVE_AT, parseClient, parseRelayState, whyText, type RelayState, type SessionPage } from './ssh-access.ts';

/** A stream as it is stored: its start, its end, and how many bytes between them were not kept. */
export type CommandStream = { head: string; tail: string; cut: number };
export type CommandResult = { ended: 'exit' | 'time' | 'stopped' | 'unknown'; exit_code: number | null; stdout: CommandStream; stderr: CommandStream };

export type CommandPage = OwnCommand & {
	org_id: string;
	org_name: string;
	address: string;
	/** Null once it is forgotten. */
	command: string | null;
	result: CommandResult | null;
	/** Names this result: the passkey for Send counts for it alone. */
	output_hash: string;
	/** Files that protect the server and differ after the command. */
	changed: string[];
	delete_at: string | null;
	relay: RelayState;
	/** Why it cannot be approved any more, in the API's words; '' when it can. */
	blocked: string;
	client: SessionPage['client'];
	approve_at: string;
};

function parseStream(value: unknown): CommandStream | null {
	const rec = record(value);
	return rec && typeof rec.head === 'string' && typeof rec.tail === 'string' && typeof rec.cut === 'number' ? { head: rec.head, tail: rec.tail, cut: rec.cut } : null;
}

/** Undefined for a result this console can't show in full: then nothing is offered to send. */
function parseResult(value: unknown): CommandResult | null | undefined {
	if (value === null) return null;
	const rec = record(value);
	const ended = oneOf(['exit', 'time', 'stopped', 'unknown'], rec?.ended);
	const [stdout, stderr] = [parseStream(rec?.stdout), parseStream(rec?.stderr)];
	const code = rec?.exit_code;
	if (!ended || !stdout || !stderr || (code !== null && typeof code !== 'number')) return undefined;
	return { ended, exit_code: code, stdout, stderr };
}

/** `GET /v1/host-commands/{id}/page`, or null when any part is missing or unknown. */
export function parseCommandPage(payload: unknown): CommandPage | null {
	const rec = record(payload);
	const row = parseOwnCommand(payload);
	const relay = parseRelayState(rec?.relay);
	const client = parseClient(rec?.client);
	const result = parseResult(rec?.result);
	const delete_at = time(rec?.delete_at);
	if (!rec || !row || !relay || client === undefined || result === undefined || delete_at === undefined) return null;
	const [org_id, org_name, address, blocked, approve_at] = [boundedText(rec, 'org_id', 36), nameField(rec, 'org_name'), boundedText(rec, 'address', 60), boundedText(rec, 'blocked', 1000), boundedText(rec, 'approve_at', 100)];
	const { command, output_hash, changed } = rec;
	if (!org_id || !UUID.test(org_id) || !org_name || address == null || blocked == null || !approve_at || !APPROVE_AT.test(approve_at)) return null;
	if ((command !== null && typeof command !== 'string') || typeof output_hash !== 'string' || !/^([0-9a-f]{64})?$/.test(output_hash) || (result != null) !== (output_hash !== '')) return null;
	if (!Array.isArray(changed) || !changed.every((file) => typeof file === 'string')) return null;
	return { ...row, org_id, org_name, address, command, result, output_hash, changed, delete_at, relay, blocked, client, approve_at };
}

/** Whether the terms that came back are of this command. */
export function commandIsFor(terms: string, commandId: string): boolean {
	try {
		const read = record(JSON.parse(terms));
		return read?.act === 'command' && read.request === commandId;
	} catch {
		return false;
	}
}

/** The person has not decided yet about what came back. */
export function commandHeld(command: Pick<OwnCommand, 'state'>): boolean {
	return command.state === 'held' || command.state === 'unknown';
}

const WHY: Record<string, TextKey> = {
	host_off: 'ssh_why_host_off',
	busy: 'cmd_why_busy',
	not_saved: 'cmd_why_not_saved',
	used: 'cmd_why_used',
	host_file: 'cmd_why_host_file',
	no_start: 'cmd_why_no_start'
};

/** Why it never started, or '' for a reason this console does not know. */
export function commandWhy(command: Pick<OwnCommand, 'state' | 'failure'>): string {
	if (command.state !== 'failed') return '';
	return Object.hasOwn(WHY, command.failure) ? t(WHY[command.failure]) : whyText(command.failure);
}

export function commandStateText(state: CommandState): string {
	return t(`cmd_state_${state}`);
}

/** How it ended, in a sentence. */
export function resultText(result: CommandResult, seconds: number): string {
	if (result.ended === 'exit' && result.exit_code != null) return t('cmd_ended_exit', { code: result.exit_code });
	if (result.ended === 'time') return t('cmd_ended_time', { seconds });
	return t(result.ended === 'stopped' ? 'cmd_ended_stopped' : 'cmd_ended_unknown');
}

/** The command's colour, by the status words of `StatusBadge`. */
export const COMMAND_TONE: Record<CommandState, string> = {
	pending: 'in_flight', running: 'in_flight', held: 'in_flight', unknown: 'failed', sent: 'up', deleted: 'stopped', declined: 'stopped', withdrawn: 'stopped', expired: 'stopped', failed: 'failed'
};
