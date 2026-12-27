import { isImagePattern } from './host-policy';
import { t } from './i18n';

/**
 * Instructions an admin pastes into their own AI agent. The agent runs every step, enrols the host with
 * `--approve` and gives the person the `approve:` link it prints; only the person approves the host.
 * With `server` (already checked by `acceptedServerUrl`) the agent puts it in `--server`; the URL sits on its own
 * line so it cannot run into the sentence. Without it the agent gets the URL from Deploybot MCP `list_orgs`.
 * `slug` is interpolated as is: `parseProject` accepts only `^[a-z0-9-]+$`.
 */
export function agentPrompt(slug: string, server?: string | null): string {
	return [
		t('addhost_prompt_project', { slug }),
		t('addhost_prompt_follow', { url: 'https://deploybot.dev/llms.txt' }),
		t('addhost_prompt_stop', { slug }),
		...(server ? [t('addhost_prompt_enrol_server'), server] : [t('addhost_prompt_enrol')]),
		t('addhost_prompt_never')
	].join('\n');
}

/** The agent accepts ws:// only for a loopback dev server, and only with --insecure-dev. */
export function loopbackWs(server: string | null): boolean {
	if (!server) return false;
	try {
		const url = new URL(server);
		return url.protocol === 'ws:' && !url.username && !url.password && (url.hostname === '127.0.0.1' || url.hostname === 'localhost' || url.hostname === '[::1]');
	} catch {
		return false;
	}
}

/** Unpacks the downloaded bundle, whatever its version, and checks its files. It stops at the first failure. */
export const UNPACK_COMMAND = 'tar -xzf bot-agent-v*.tar.gz && cd bot-agent-v*/ && sha256sum -c SHA256SUMS';

export const PLACEHOLDER_SERVER = '<your server URL>';

/**
 * The enrol command (api-v1 v1.70, bot-agent v0.2.22): the host prints a link to approve it. `server` was checked
 * by `acceptedServerUrl` (no quotes or shell characters), so it is safe inside the single quotes. Null shows a placeholder.
 */
export function enrolCommand(server: string | null): string {
	return `sudo ./install.sh enroll --server '${server ?? PLACEHOLDER_SERVER}' --runner${loopbackWs(server) ? ' --insecure-dev' : ''} --approve`;
}

/**
 * The runner.toml image patterns for what a person typed: one or more images, with spaces or commas between them, as
 * they write them for `docker pull`. A tag or digest goes, and a Docker Hub name gets its registry. `bad` is the first
 * part that is not an image.
 */
export function typedImages(text: string): { images: string[]; bad: string | null } {
	const images: string[] = [];
	for (const typed of text.split(/[\s,]+/).filter(Boolean)) {
		const path = typed.toLowerCase().replace(/^https?:\/\//, '').replace(/@sha256:[0-9a-f]{64}$/, '').replace(/:[a-z0-9_][a-z0-9_.-]{0,127}$/, '');
		const [first, ...rest] = path.split('/');
		const registry = /[.:]/.test(first) || first === 'localhost';
		const image = registry ? path : rest.length > 0 ? `docker.io/${path}` : `docker.io/library/${path}`;
		// A bare * would read as "any image" but mean Docker's official ones.
		if (first === '*' || !isImagePattern(image)) return { images: [], bad: typed };
		if (!images.includes(image)) images.push(image);
	}
	return { images, bad: null };
}

/** `install.sh` takes no more `--image` flags than this. */
export const MAX_IMAGES = 20;

/** Where the images a server may run come from. */
export const IMAGE_SOURCES = ['official', 'github', 'hub', 'other'] as const;
export type ImageSource = (typeof IMAGE_SOURCES)[number];
export type ImageChoice = { sources: readonly ImageSource[]; github: string; hub: string; other: string };

/**
 * The patterns for what was picked: Docker's official images, everything of one GitHub or Docker Hub account, or
 * images typed one by one. `wrong` names the sources whose text is not usable; `images` is null until every picked
 * source has what it needs, so a command is whole or not there. `many`: more than install.sh takes.
 */
export function chosenImages(choice: ImageChoice): { images: string[] | null; wrong: ImageSource[]; bad: string | null; many: boolean } {
	const images: string[] = [];
	const wrong: ImageSource[] = [];
	let missing = choice.sources.length === 0;
	let bad: string | null = null;
	const add = (list: readonly string[]) => images.push(...list.filter((image) => !images.includes(image)));
	if (choice.sources.includes('official')) add(['docker.io/library/*']);
	for (const [source, registry, text] of [
		['github', 'ghcr.io', choice.github],
		['hub', 'docker.io', choice.hub]
	] as const) {
		if (!choice.sources.includes(source)) continue;
		const account = text.trim().toLowerCase().replace(/^@/, '');
		const image = `${registry}/${account}/*`;
		if (account === '') missing = true;
		else if (account === '*' || account.includes('/') || !isImagePattern(image)) wrong.push(source);
		else add([image]);
	}
	if (choice.sources.includes('other')) {
		const typed = typedImages(choice.other);
		bad = typed.bad;
		if (bad !== null) wrong.push('other');
		else if (typed.images.length === 0) missing = true;
		else add(typed.images);
	}
	const many = images.length > MAX_IMAGES;
	return { images: missing || many || wrong.length > 0 ? null : images, wrong, bad, many };
}

/**
 * The install command with the policy flags. Slugs and patterns hold no quote or shell character
 * (`parseProject`, `isImagePattern`), so they are safe in the command.
 */
export function installCommand(slug: string, images: readonly string[]): string {
	return `sudo ./install.sh install --runner --project ${slug} ${images.map((image) => `--image '${image}'`).join(' ')} --enable`;
}

export type AddHostWay = 'agent' | 'self';
export type AddHostStep = 'project' | 'way' | 'ask' | 'approve' | 'download' | 'install' | 'connect';

/** The steps of the Add a host dialog. With one project there is none to choose. */
export function addHostSteps(projects: number, way: AddHostWay): AddHostStep[] {
	return [...(projects > 1 ? (['project'] as const) : []), 'way', ...(way === 'agent' ? (['ask', 'approve'] as const) : (['download', 'install', 'connect'] as const))];
}
