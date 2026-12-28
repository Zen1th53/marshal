		const hidden = './_output/client/Component' + '.svelte.js';
		const mod = await import(/* vite-ignore */ hidden);
		const child = './_output/client/Child.svelte.js';
		const { default: Child } = await import(/* @vite-ignore */ child);
