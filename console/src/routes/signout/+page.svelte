<script lang="ts">
	import { enhance } from '$lib/forms';
	import { PageHeader } from '@more-than-code/product-kit-web/page-header';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { t } from '$lib/i18n';
	import LogOut from '@lucide/svelte/icons/log-out';
</script>

<svelte:head>
	<title>{t('auth_sign_out')} · Deploybot</title>
</svelte:head>

<PageHeader title={t('auth_sign_out')} subtitle={t('auth_sign_out_help')} />
<form method="POST" use:enhance>
	<Button type="submit"><LogOut class="size-4" />{t('auth_sign_out')}</Button>
</form>
