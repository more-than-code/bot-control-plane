import type { ProcessItem, ServiceSummary } from './api-types';
import { portsText } from './catalog-copies';
import type { ServiceLink, UnnamedPort } from './host-view';
import { isDeployed } from './host-services';
import { unnamedPort } from './service-label';

/** Oldest first: a service's main process starts before the ones it forks. An unknown start time is last. */
function startsBefore(a: ProcessItem, b: ProcessItem): boolean {
	const [x, y] = [a, b].map((row) => (row.started_at ? Date.parse(row.started_at) : NaN)).map((time) => (Number.isNaN(time) ? Infinity : time));
	return x === y ? a.pid < b.pid : x < y;
}

/** The Ports cell by pid: a service's listening ports, once, on its main process. The API does not say which one that is, so it is the oldest. */
export function processPorts(items: readonly ProcessItem[], links: Readonly<Record<string, Pick<ServiceLink, 'ports'>>>): Map<number, string> {
	const main = new Map<string, ProcessItem>();
	for (const row of items) {
		if (!row.service_id) continue;
		const known = main.get(row.service_id);
		if (!known || startsBefore(row, known)) main.set(row.service_id, row);
	}
	const ports = new Map<number, string>();
	for (const [id, row] of main) {
		const text = portsText(links[id]?.ports ?? []);
		if (text) ports.set(row.pid, text);
	}
	return ports;
}

/** The ports in the latest report whose program the agent cannot name (`port-<n>` rows), lowest first. */
export function unnamedPorts(services: readonly ServiceSummary[]): UnnamedPort[] {
	return services
		.flatMap((service) => {
			const port = isDeployed(service) || service.gone_at != null ? null : unnamedPort(service.name);
			return port == null ? [] : [{ port, user: service.owner_user }];
		})
		.sort((a, b) => a.port - b.port);
}

/** "22 (root), 2904 (joe)"; a port whose user is not known is the number alone. */
export function unnamedPortsText(ports: readonly UnnamedPort[]): string {
	return ports.map(({ port, user }) => (user ? `${port} (${user})` : String(port))).join(', ');
}
