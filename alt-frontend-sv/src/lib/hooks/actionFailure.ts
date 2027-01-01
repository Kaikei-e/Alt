/** An operation the reader asked for that did not happen. */
export interface ActionFailure {
	kind: string;
	/** Completes "Could not …". */
	what: string;
	reason: string;
}
