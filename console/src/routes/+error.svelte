<script lang="ts">
	import { page } from '$app/state';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
</script>

<svelte:head>
	<title>{page.status} · Deploybot</title>
</svelte:head>

<PageHeader title={String(page.status)} subtitle={page.error?.message ?? 'Something went wrong'} />
<p><Button href="/projects" variant="link">Projects</Button></p>
