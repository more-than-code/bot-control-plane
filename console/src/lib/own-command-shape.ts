/** One approved command on Deploybot's own server as the host's page lists it (`$lib/own-command` has the rest). */
import { oneOf, record, time } from './database-shape.ts';
import { boundedText, UUID } from './request-shape.ts';

const STATES = ['pending', 'running', 'held', 'unknown', 'sent', 'deleted', 'declined', 'withdrawn', 'expired', 'failed'] as const;
export type CommandState = (typeof STATES)[number];

export type OwnCommand = {
	command_id: string;
	host_id: string;
	host_name: string;
	state: CommandState;
	/** Why it never started, as the API's code. */
	failure: string;
	code: string;
	reason: string;
	timeout_seconds: number;
	/** Whether it may use the internet. */
	network: boolean;
	created_at: string;
	expires_at: string;
	user_name: string;
	client_name: string;
	started_at: string | null;
	ended_at: string | null;
	decided_at: string | null;
};

/** One command as the host's page lists it. */
export function parseOwnCommand(value: unknown): OwnCommand | null {
	const rec = record(value);
	const state = oneOf(STATES, rec?.state);
	if (!rec || !state) return null;
	const [command_id, host_id, host_name] = [boundedText(rec, 'command_id', 36), boundedText(rec, 'host_id', 36), boundedText(rec, 'host_name', 80)];
	const [failure, code, reason] = [boundedText(rec, 'failure', 40), boundedText(rec, 'code', 9), boundedText(rec, 'reason', 1000)];
	const [user_name, client_name] = [boundedText(rec, 'user_name', 200), boundedText(rec, 'client_name', 200)];
	const [created_at, expires_at, started_at, ended_at, decided_at] = [time(rec.created_at), time(rec.expires_at), time(rec.started_at), time(rec.ended_at), time(rec.decided_at)];
	const { timeout_seconds, network } = rec;
	if (!command_id || !UUID.test(command_id) || !host_id || !UUID.test(host_id) || !host_name || failure == null || !code || reason == null || user_name == null || client_name == null) return null;
	if (!created_at || !expires_at || started_at === undefined || ended_at === undefined || decided_at === undefined) return null;
	if (typeof timeout_seconds !== 'number' || !Number.isInteger(timeout_seconds) || timeout_seconds < 1 || typeof network !== 'boolean') return null;
	return { command_id, host_id, host_name, state, failure, code, reason, timeout_seconds, network, created_at, expires_at, user_name, client_name, started_at, ended_at, decided_at };
}
