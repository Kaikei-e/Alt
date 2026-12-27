/** Answers whether the request it was made for may still write to the screen. */
export type IsCurrent = () => boolean;

/** Keeps an answer to an older question off the screen: `next()` asks a new question or none, `current()` is one more request about the same. */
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
