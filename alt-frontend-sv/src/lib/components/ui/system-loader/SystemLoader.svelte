<div class="veil" data-testid="system-loader">
	<p class="a-wait" role="status"><i></i><span>Loading Alt…</span></p>
</div>

<style>
	.veil {
		position: fixed;
		inset: 0;
		z-index: 50;
		display: flex;
		align-items: center;
		justify-content: center;
		background: var(--surface-bg);
		/* Until the words come, the page that was open stays in sight. */
		animation: a-late 1ms 0.4s both;
	}
</style>
