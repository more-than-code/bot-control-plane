<script lang="ts" module>
	type Turnstile = {
		render: (el: HTMLElement, options: Record<string, unknown>) => string;
		remove: (id: string) => void;
	};
	const SCRIPT = 'https://challenges.cloudflare.com/turnstile/v0/api.js?render=explicit';
	let loading: Promise<Turnstile> | null = null;

	/** Loads Cloudflare's script once, and only on a page that asks for the check. */
	function load(): Promise<Turnstile> {
		loading ??= new Promise<Turnstile>((resolve, reject) => {
			const script = document.createElement('script');
			script.src = SCRIPT;
			script.async = true;
			script.onload = () => resolve((window as unknown as { turnstile: Turnstile }).turnstile);
			script.onerror = () => {
				loading = null;
				script.remove();
				reject(new Error('turnstile'));
			};
			document.head.append(script);
		});
		return loading;
	}
</script>

<script lang="ts">
	import { onMount } from 'svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';

	/** Cloudflare Turnstile. Remount it (a `{#key}`) for a new token: each one works once. */
	let { siteKey, onpass }: { siteKey: string; onpass: (token: string | null) => void } = $props();

	let box: HTMLDivElement;
	let failed = $state(false);

	onMount(() => {
		let id: string | undefined;
		let gone = false;
		load().then(
			(turnstile) => {
				if (gone) return;
				id = turnstile.render(box, {
					sitekey: siteKey,
					action: 'demo',
					theme: document.documentElement.classList.contains('dark') ? 'dark' : 'light',
					size: 'flexible',
					callback: (token: string) => onpass(token),
					'expired-callback': () => onpass(null),
					'error-callback': () => {
						failed = true;
						onpass(null);
					}
				});
			},
			() => (failed = true)
		);
		return () => {
			gone = true;
			const widget = id;
			if (widget) void load().then((turnstile) => turnstile.remove(widget));
		};
	});
</script>

<div bind:this={box} class="min-h-[65px] w-full max-w-sm"></div>
{#if failed}
	<Notice tone="error" text="The check that you are a person did not load. A content blocker may stop it: allow challenges.cloudflare.com and reload the page." />
{/if}
