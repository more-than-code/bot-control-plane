<script lang="ts">
	import { messageText, textLang } from '$lib/i18n';

	/** A failure's message: the console's own sentence in the person's language, or the API's, marked as English. */
	let { text }: { text: string } = $props();
	const shown = $derived(messageText(text));
</script>

<span lang={textLang(shown)}>{shown}</span>
