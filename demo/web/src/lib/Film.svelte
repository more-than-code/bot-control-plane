<script lang="ts">
	import { FILM_COVER_URL, FILM_URL, SITE_URL } from '$lib/site';
</script>

<figure class="space-y-2">
	<!-- Every line the voice speaks is on screen, so there is no caption track. -->
	<!-- svelte-ignore a11y_media_has_caption -->
	<video controls preload="none" playsinline poster={FILM_COVER_URL} src={FILM_URL} class="aspect-video w-full rounded-xl border"></video>
	<figcaption class="text-muted-foreground text-sm">
		Deploybot in one minute. More at <a class="text-primary underline-offset-4 hover:underline" href={SITE_URL}>deploybot.dev</a>.
	</figcaption>
</figure>
