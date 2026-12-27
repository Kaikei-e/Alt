/**
 * Client-side per-host concurrency gate for OG image proxy fetches.
 *
 * The backend image proxy rate-limits per UPSTREAM host (1 req/s/host). A
 * visual-preview grid loads many images from the same few hosts at once, which
 * saturates that limiter and yields 429s. This queue mirrors the constraint on
 * the client: never more than `perHost` in-flight fetches to one host, and never
 * more than `global` overall — turning a burst into an orderly drip.
 *
 * It gates fetch() calls (not <img> elements) so the loader can read the HTTP
 * status and retry a transient rate-limit instead of collapsing to a fallback.
 */

const UNKNOWN_HOST = "unknown";

function decodeBase64(segment: string): string {
	// Tolerate both standard and URL-safe base64, with or without padding.
	let b = segment.replace(/-/g, "+").replace(/_/g, "/");
	while (b.length % 4) b += "=";
	return atob(b);
}

/**
 * Decode the upstream host from a `/v1/images/proxy/<sig>/<base64-url>` path.
 * Returns null when the URL is not a proxy URL or the segment is undecodable.
 */
export function extractImageHost(proxyUrl: string): string | null {
	const marker = "/images/proxy/";
	const i = proxyUrl.indexOf(marker);
	if (i === -1) return null;

	const rest = proxyUrl.slice(i + marker.length);
	const slash = rest.indexOf("/");
	if (slash === -1) return null;

	const encoded = rest.slice(slash + 1).split(/[?#]/)[0];
	if (!encoded) return null;

	try {
		const host = new URL(decodeBase64(encoded)).host;
		return host || null;
	} catch {
		return null;
	}
}

interface Waiter {
	host: string;
	resolve: (release: () => void) => void;
}

export class ImageLoadQueue {
	private readonly perHost: number;
	private readonly globalMax: number;
	private active = 0;
	private readonly hostActive = new Map<string, number>();
	private readonly waiters: Waiter[] = [];

	constructor(opts?: { perHost?: number; global?: number }) {
		this.perHost = opts?.perHost ?? 2;
		this.globalMax = opts?.global ?? 8;
	}

	/** Acquire a slot for the given proxy URL. Resolves with a release callback. */
	acquire(proxyUrl: string): Promise<() => void> {
		return this.acquireHost(extractImageHost(proxyUrl) ?? UNKNOWN_HOST);
	}

	/** Acquire a slot for a request that will wait on this site. */
	acquireHost(host: string): Promise<() => void> {
		return new Promise((resolve) => {
			this.waiters.push({ host, resolve });
			this.pump();
		});
	}

	private pump(): void {
		for (let i = 0; i < this.waiters.length; ) {
			if (this.active >= this.globalMax) break;
			const w = this.waiters[i];
			if (w === undefined) break;
			if ((this.hostActive.get(w.host) ?? 0) < this.perHost) {
				this.waiters.splice(i, 1);
				this.start(w.host, w.resolve);
				// Do not advance i: the array shifted left under us.
			} else {
				i++;
			}
		}
	}

	private start(host: string, resolve: (release: () => void) => void): void {
		this.active++;
		this.hostActive.set(host, (this.hostActive.get(host) ?? 0) + 1);

		let released = false;
		const release = () => {
			if (released) return;
			released = true;
			this.active--;
			const remaining = (this.hostActive.get(host) ?? 1) - 1;
			if (remaining <= 0) this.hostActive.delete(host);
			else this.hostActive.set(host, remaining);
			this.pump();
		};

		resolve(release);
	}
}

/** Shared singleton tuned to the backend per-host image-proxy rate limit. */
export const imageLoadQueue = new ImageLoadQueue({ perHost: 2, global: 8 });
