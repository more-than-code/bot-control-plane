<script lang="ts">
	import { ApprovalLevel, ApprovalStory, ApprovalTouches, ApprovalWho, type ApprovalImpact, type Story, type Who } from '@more-than-code/product-kit-web/approval';

	/** The top of an approve page that waits for its answer: how serious it is, who it is for, what it touches and, where something follows, the whole story. */
	let { impact, who, story = null }: { impact: ApprovalImpact; who: Who; story?: Story | null } = $props();
</script>

<div class="grid gap-4">
	<ApprovalLevel {impact} />
	<ApprovalWho {who} />
	<ApprovalTouches {impact} />
	{#if story}<ApprovalStory {story} status="pending" />{/if}
</div>
