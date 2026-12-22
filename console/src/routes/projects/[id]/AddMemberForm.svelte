<script lang="ts">
	import type { Snippet } from 'svelte';
	import { enhance } from '$lib/forms';
	import { t } from '$lib/i18n';
	import MessageText from '$lib/components/MessageText.svelte';
	import { Notice } from '@more-than-code/product-kit-web/notice';
	import { Button } from '@more-than-code/product-kit-web/button';
	import { Input } from '@more-than-code/product-kit-web/input';
	import { Label } from '@more-than-code/product-kit-web/label';
	import * as Select from '@more-than-code/product-kit-web/select';

	let {
		action,
		error = null,
		onAdded,
		onSettled,
		cancel
	}: {
		action: string;
		/** The addMember failure message. */
		error?: string | null;
		/** The added email, after a successful add. */
		onAdded: (email: string) => void;
		onSettled: (resultType: string) => void;
		/** The dialog's Cancel button. */
		cancel?: Snippet;
	} = $props();

	const roles = $derived([
		{ value: 'viewer', label: t('role_viewer') },
		{ value: 'admin', label: t('role_admin') }
	]);
</script>

<form
	method="POST"
	{action}
	class="grid gap-3"
	use:enhance={({ formData }) => {
		const email = String(formData.get('email') ?? '').trim();
		return async ({ result, update }) => {
			await update();
			if (result.type === 'redirect') onAdded(email);
			onSettled(result.type);
			document.getElementById('add-member-error')?.focus();
		};
	}}
>
	{#if error}
		<div id="add-member-error" tabindex="-1" class="max-w-full min-w-0 break-words focus-visible:ring-3 focus-visible:ring-ring">
			<Notice tone="error"><MessageText text={error} /></Notice>
		</div>
	{/if}
	<Label class="grid gap-1.5" for="member-email">
		{t('member_email')}
		<Input
			id="member-email"
			name="email"
			type="email"
			required
			maxlength={254}
			autocomplete="off"
			aria-invalid={error ? true : undefined}
			aria-describedby={error ? 'add-member-error' : undefined}
		/>
	</Label>
	<div class="grid gap-1.5">
		<Label for="member-role">{t('member_role')}</Label>
		<Select.Root type="single" name="role" items={roles} value="viewer">
			<Select.Trigger id="member-role" class="w-full sm:w-40">
				<Select.Value />
			</Select.Trigger>
			<Select.Content>
				<Select.Item value="viewer">{t('role_viewer')}</Select.Item>
				<Select.Item value="admin">{t('role_admin')}</Select.Item>
			</Select.Content>
		</Select.Root>
	</div>
	<div class="flex flex-wrap items-center gap-2">
		<Button type="submit">{t('member_add')}</Button>
		{@render cancel?.()}
	</div>
</form>
