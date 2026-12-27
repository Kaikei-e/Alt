/** Answers whether the request it was made for may still write to the screen. */
export type IsCurrent = () => boolean;

/**
 * Keeps an answer to an older question off the screen.
 *
 * A question is what the list is about: the words searched, the tag, the
 * filters. `next()` asks a new one, or none at all when the reader clears it,
 * and every answer still on its way belongs to an older one from then on.
 * `current()` is for another request about the same question, such as page two.
 */
export function createLatestRequest() {
	let question = 0;
	const isStill =
		(asked: number): IsCurrent =>
		() =>
			asked === question;
	return {
		next: (): IsCurrent => isStill(++question),
		current: (): IsCurrent => isStill(question),
	};
}

export type LatestRequest = ReturnType<typeof createLatestRequest>;
