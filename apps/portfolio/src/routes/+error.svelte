<script lang="ts">
	import { page } from '$app/state';
	import { resolve } from '$app/paths';
	import Terminal from '#lib/components/Terminal.svelte';
</script>

<svelte:head>
	<title>{page.status} · Radosław Kazior-Papiernik</title>
</svelte:head>

<h1>{page.status}</h1>

<Terminal title="error" command={`cd ${page.url.pathname}`}>
	<p>bash: cd: {page.url.pathname}: No such file or directory</p>
	<p><a href={resolve('/')}>cd ~</a></p>
</Terminal>
