<script lang="ts">
	import { ReleaseList } from '@more-than-code/product-kit-web/release-notes';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';

	let { data } = $props();
</script>

<svelte:head>
	<title>What's new · Deploybot</title>
</svelte:head>

<PageHeader title="What's new" subtitle="Changes in each Deploybot release, newest first." />
<!-- The kit's list: one section per release, id v0.2.56 (the bell links to it), the date, code spans. -->
<ReleaseList releases={data.releases} unreleasedLabel="Not released yet" />
