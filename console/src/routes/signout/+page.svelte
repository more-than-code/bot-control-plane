<script lang="ts">
	import { enhance } from '$lib/forms';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Button } from '@more-than-code/product-kit-web/button';
	import LogOut from '@lucide/svelte/icons/log-out';
</script>

<svelte:head>
	<title>Sign out · Deploybot</title>
</svelte:head>

<PageHeader title="Sign out" subtitle="This ends the console session on this browser." />
<form method="POST" use:enhance>
	<Button type="submit"><LogOut class="size-4" />Sign out</Button>
</form>
