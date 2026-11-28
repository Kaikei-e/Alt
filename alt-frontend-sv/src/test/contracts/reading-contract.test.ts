import {
	create,
	enumToJson,
	fromBinary,
	fromJson,
	type JsonObject,
	toBinary,
	toJson,
} from "@bufbuild/protobuf";
import { timestampFromDate } from "@bufbuild/protobuf/wkt";
import { createConnectTransport } from "@connectrpc/connect-web";
import { describe, expect, it, vi } from "vitest";
import {
	getReadTodayQueue,
	hideTakeawayFromRevisit,
	judgeArticleConnection,
	listArticleConnections,
	listRevisitTakeaways,
	listTakeaways,
	queueArticle,
	recordReadingEvents,
	resolveTakeawayQuestion,
	unqueueArticle,
} from "#lib/connect/reading.js";
import {
	ConnectionJudgment,
	GetReadTodayQueueRequestSchema,
	HideTakeawayFromRevisitRequestSchema,
	JudgeArticleConnectionRequestSchema,
	ListArticleConnectionsRequestSchema,
	ListRevisitTakeawaysRequestSchema,
	ListTakeawaysRequestSchema,
	OpenedSchema,
	QueueArticleOutcome,
	QueueArticleRequestSchema,
	ReachedEndSchema,
	ReadingEventSchema,
	ReadingSurface,
	ReadingSurfaceSchema,
	RecordReadingEventsRequestSchema,
	RecordReadingEventsResponseSchema,
	ResolveTakeawayQuestionRequestSchema,
	RevisitReason,
	SessionEndedSchema,
	SurfaceViewedSchema,
	UnqueueArticleRequestSchema,
} from "#lib/gen/alt/reading/v1/reading_pb.js";
import { createReadingEventQueue } from "#lib/reading/reading-events.js";
import { createReadingSession } from "#lib/reading/reading-session.js";

describe("Reading API Contract", () => {
	describe("ReadingSurface enum", () => {
		it("pins numeric and JSON names for every surface", () => {
			expect(ReadingSurface.UNSPECIFIED).toBe(0);
			expect(ReadingSurface.GALLERY).toBe(1);
			expect(ReadingSurface.SWIPE).toBe(2);
			expect(ReadingSurface.ARTICLE_PAGE).toBe(3);
			expect(ReadingSurface.OTHER).toBe(4);
			expect(ReadingSurface.TODAY_REVISIT).toBe(5);
			expect(ReadingSurface.TODAY_QUEUE).toBe(6);
			expect(ReadingSurface.THEME_PAGE).toBe(7);
			expect(ReadingSurface.TAKEAWAY_INDEX).toBe(8);

			expect(enumToJson(ReadingSurfaceSchema, ReadingSurface.UNSPECIFIED)).toBe(
				"READING_SURFACE_UNSPECIFIED",
			);
			expect(enumToJson(ReadingSurfaceSchema, ReadingSurface.GALLERY)).toBe(
				"READING_SURFACE_GALLERY",
			);
			expect(enumToJson(ReadingSurfaceSchema, ReadingSurface.SWIPE)).toBe(
				"READING_SURFACE_SWIPE",
			);
			expect(
				enumToJson(ReadingSurfaceSchema, ReadingSurface.ARTICLE_PAGE),
			).toBe("READING_SURFACE_ARTICLE_PAGE");
			expect(enumToJson(ReadingSurfaceSchema, ReadingSurface.OTHER)).toBe(
				"READING_SURFACE_OTHER",
			);
		});
	});

	describe("RecordReadingEventsRequest JSON shape", () => {
		it("serializes surface_viewed, reached_end and session_ended oneof variants with exact field names", () => {
			const occurredAt = timestampFromDate(
				new Date("2026-11-18T04:05:06.000Z"),
			);
			const request = create(RecordReadingEventsRequestSchema, {
				events: [
					create(ReadingEventSchema, {
						clientEventId: "01938e82-7c00-7a7b-9b10-000000000001",
						occurredAt,
						event: {
							case: "surfaceViewed",
							value: create(SurfaceViewedSchema, {
								surface: ReadingSurface.GALLERY,
							}),
						},
					}),
					create(ReadingEventSchema, {
						clientEventId: "01938e82-7c00-7a7b-9b10-000000000002",
						occurredAt,
						event: {
							case: "reachedEnd",
							value: create(ReachedEndSchema, {
								articleId: "article-77",
								surface: ReadingSurface.SWIPE,
							}),
						},
					}),
					create(ReadingEventSchema, {
						clientEventId: "01938e82-7c00-7a7b-9b10-000000000003",
						occurredAt,
						event: {
							case: "sessionEnded",
							value: create(SessionEndedSchema, {
								articleId: "article-77",
								surface: ReadingSurface.ARTICLE_PAGE,
								activeDwellMs: 45000n,
								maxScrollRatio: 0.92,
								bodyLengthChars: 3200,
								reachedEnd: true,
							}),
						},
					}),
				],
			});

			const json = toJson(RecordReadingEventsRequestSchema, request);

			expect(json).toEqual({
				events: [
					{
						clientEventId: "01938e82-7c00-7a7b-9b10-000000000001",
						occurredAt: "2026-11-18T04:05:06Z",
						surfaceViewed: {
							surface: "READING_SURFACE_GALLERY",
						},
					},
					{
						clientEventId: "01938e82-7c00-7a7b-9b10-000000000002",
						occurredAt: "2026-11-18T04:05:06Z",
						reachedEnd: {
							articleId: "article-77",
							surface: "READING_SURFACE_SWIPE",
						},
					},
					{
						clientEventId: "01938e82-7c00-7a7b-9b10-000000000003",
						occurredAt: "2026-11-18T04:05:06Z",
						sessionEnded: {
							articleId: "article-77",
							surface: "READING_SURFACE_ARTICLE_PAGE",
							activeDwellMs: "45000",
							maxScrollRatio: 0.92,
							bodyLengthChars: 3200,
							reachedEnd: true,
						},
					},
				],
			});

			const jsonEvents = ((json as JsonObject).events ?? []) as JsonObject[];
			expect(Object.keys(jsonEvents[0] ?? {})).toEqual([
				"clientEventId",
				"occurredAt",
				"surfaceViewed",
			]);
			expect(Object.keys(jsonEvents[1] ?? {})).toEqual([
				"clientEventId",
				"occurredAt",
				"reachedEnd",
			]);
			expect(Object.keys(jsonEvents[2] ?? {})).toEqual([
				"clientEventId",
				"occurredAt",
				"sessionEnded",
			]);

			const restoredFromJson = fromJson(RecordReadingEventsRequestSchema, json);
			expect(restoredFromJson.events).toHaveLength(3);
			expect(restoredFromJson.events[2]?.event).toMatchObject({
				case: "sessionEnded",
				value: {
					articleId: "article-77",
					surface: ReadingSurface.ARTICLE_PAGE,
					activeDwellMs: 45000n,
					maxScrollRatio: 0.92,
					bodyLengthChars: 3200,
					reachedEnd: true,
				},
			});
		});

		it("round-trips through binary serialization", () => {
			const original = create(RecordReadingEventsRequestSchema, {
				events: [
					create(ReadingEventSchema, {
						clientEventId: "01938e82-7c00-7a7b-9b10-000000000010",
						occurredAt: timestampFromDate(new Date("2026-11-18T05:00:00.123Z")),
						event: {
							case: "sessionEnded",
							value: create(SessionEndedSchema, {
								articleId: "article-binary",
								surface: ReadingSurface.GALLERY,
								activeDwellMs: 1250n,
								maxScrollRatio: 0.5,
								bodyLengthChars: 1800,
								reachedEnd: false,
							}),
						},
					}),
				],
			});

			const restored = fromBinary(
				RecordReadingEventsRequestSchema,
				toBinary(RecordReadingEventsRequestSchema, original),
			);

			expect(restored.events).toHaveLength(1);
			expect(restored.events[0]?.clientEventId).toBe(
				"01938e82-7c00-7a7b-9b10-000000000010",
			);
			expect(restored.events[0]?.event).toMatchObject({
				case: "sessionEnded",
				value: {
					articleId: "article-binary",
					surface: ReadingSurface.GALLERY,
					activeDwellMs: 1250n,
					maxScrollRatio: 0.5,
					bodyLengthChars: 1800,
					reachedEnd: false,
				},
			});
		});
	});

	describe("Wire payload from ReadingService client", () => {
		it("sends the expected Connect JSON payload from queue and session", async () => {
			let capturedUrl = "";
			let capturedBody = "";
			const stubFetch = vi.fn(
				async (input: RequestInfo | URL, init?: RequestInit) => {
					capturedUrl = String(input);
					if (typeof init?.body === "string") {
						capturedBody = init.body;
					} else if (init?.body instanceof Uint8Array) {
						capturedBody = new TextDecoder().decode(init.body);
					}
					return new Response(JSON.stringify({ accepted: 3, duplicates: 0 }), {
						status: 200,
						headers: { "Content-Type": "application/json" },
					});
				},
			);

			const transport = createConnectTransport({
				baseUrl: "http://127.0.0.1/api/v2",
				fetch: stubFetch,
			});

			let seq = 0;
			const ids = [
				"01938e82-7c00-7a7b-9b10-100000000001",
				"01938e82-7c00-7a7b-9b10-100000000002",
				"01938e82-7c00-7a7b-9b10-100000000003",
			];
			const queue = createReadingEventQueue({
				clock: () => new Date("2026-11-18T06:00:00.000Z"),
				generateId: () => ids[seq++] ?? "01938e82-7c00-7a7b-9b10-100000000099",
				send: (events) => recordReadingEvents(transport, events),
			});

			const wireArticleId = "01938e82-7c00-7a7b-9b10-000000000077";
			queue.enqueueSurfaceViewed(ReadingSurface.SWIPE);
			const session = createReadingSession({
				articleId: wireArticleId,
				surface: ReadingSurface.SWIPE,
				bodyLengthChars: 2500,
				queue,
				dwell: { stop: () => 18400 },
			});
			session.onScroll(0.96);
			session.markReachedEnd();
			session.end();

			await queue.flush({ keepalive: false });

			expect(capturedUrl).toBe(
				"http://127.0.0.1/api/v2/alt.reading.v1.ReadingService/RecordReadingEvents",
			);
			expect(JSON.parse(capturedBody)).toEqual({
				events: [
					{
						clientEventId: "01938e82-7c00-7a7b-9b10-100000000001",
						occurredAt: "2026-11-18T06:00:00Z",
						surfaceViewed: {
							surface: "READING_SURFACE_SWIPE",
						},
					},
					{
						clientEventId: "01938e82-7c00-7a7b-9b10-100000000002",
						occurredAt: "2026-11-18T06:00:00Z",
						reachedEnd: {
							articleId: wireArticleId,
							surface: "READING_SURFACE_SWIPE",
						},
					},
					{
						clientEventId: "01938e82-7c00-7a7b-9b10-100000000003",
						occurredAt: "2026-11-18T06:00:00Z",
						sessionEnded: {
							articleId: wireArticleId,
							surface: "READING_SURFACE_SWIPE",
							activeDwellMs: "18400",
							maxScrollRatio: 0.96,
							bodyLengthChars: 2500,
							reachedEnd: true,
						},
					},
				],
			});
		});

		it("excludes titles, URLs and text fields from every event schema", () => {
			const forbiddenFields = new Set([
				"title",
				"url",
				"text",
				"body",
				"content",
				"excerpt",
				"summary",
			]);

			for (const schema of [
				ReadingEventSchema,
				SurfaceViewedSchema,
				ReachedEndSchema,
				SessionEndedSchema,
			]) {
				for (const field of schema.fields) {
					expect(forbiddenFields.has(field.localName)).toBe(false);
					expect(forbiddenFields.has(field.name)).toBe(false);
				}
			}
		});
	});

	describe("RecordReadingEventsResponse", () => {
		it("carries accepted and duplicates counts and defaults both to zero", () => {
			const empty = create(RecordReadingEventsResponseSchema, {});
			expect(empty.accepted).toBe(0);
			expect(empty.duplicates).toBe(0);

			const populated = create(RecordReadingEventsResponseSchema, {
				accepted: 12,
				duplicates: 3,
			});
			expect(toJson(RecordReadingEventsResponseSchema, populated)).toEqual({
				accepted: 12,
				duplicates: 3,
			});
		});

		it("surfaces readArticleIds returned by RecordReadingEvents", async () => {
			const stubFetch = vi.fn(async () => {
				return new Response(
					JSON.stringify({
						accepted: 1,
						duplicates: 0,
						readArticleIds: ["art-10", "art-20"],
					}),
					{
						status: 200,
						headers: { "Content-Type": "application/json" },
					},
				);
			});
			const transport = createConnectTransport({
				baseUrl: "http://127.0.0.1/api/v2",
				fetch: stubFetch,
			});

			const res = await recordReadingEvents(transport, []);
			expect(res).toEqual({
				accepted: 1,
				duplicates: 0,
				readArticleIds: ["art-10", "art-20"],
			});
		});
	});

	describe("Opened event schema", () => {
		it("serializes opened event without title, url, or text fields", () => {
			const request = create(RecordReadingEventsRequestSchema, {
				events: [
					create(ReadingEventSchema, {
						clientEventId: "01938e82-7c00-7a7b-9b10-000000000020",
						occurredAt: timestampFromDate(new Date("2026-11-18T07:00:00.000Z")),
						event: {
							case: "opened",
							value: create(OpenedSchema, {
								articleId: "article-opened-1",
								surface: ReadingSurface.SWIPE,
							}),
						},
					}),
				],
			});

			expect(toJson(RecordReadingEventsRequestSchema, request)).toEqual({
				events: [
					{
						clientEventId: "01938e82-7c00-7a7b-9b10-000000000020",
						occurredAt: "2026-11-18T07:00:00Z",
						opened: {
							articleId: "article-opened-1",
							surface: "READING_SURFACE_SWIPE",
						},
					},
				],
			});
		});
	});

	describe("Read Today Queue RPCs", () => {
		it("QueueArticle sends request and returns mapped outcome, items, and cap", async () => {
			let capturedUrl = "";
			let capturedBody = "";
			const stubFetch = vi.fn(
				async (input: RequestInfo | URL, init?: RequestInit) => {
					capturedUrl = String(input);
					if (typeof init?.body === "string") {
						capturedBody = init.body;
					} else if (init?.body instanceof Uint8Array) {
						capturedBody = new TextDecoder().decode(init.body);
					}
					return new Response(
						JSON.stringify({
							outcome: "QUEUE_ARTICLE_OUTCOME_QUEUED",
							cap: 7,
							items: [
								{
									articleId: "art-1",
									title: "Queued Article",
									url: "https://example.com/1",
									sourceName: "Example Feed",
									imageUrl: "/v1/images/proxy/abc",
									queuedAt: "2026-11-18T08:00:00Z",
									expiresAt: "2026-11-20T08:00:00Z",
								},
							],
						}),
						{ status: 200, headers: { "Content-Type": "application/json" } },
					);
				},
			);
			const transport = createConnectTransport({
				baseUrl: "http://127.0.0.1/api/v2",
				fetch: stubFetch,
			});

			const result = await queueArticle(transport, {
				articleId: "art-1",
				surface: ReadingSurface.SWIPE,
				clientEventId: "01938e82-7c00-7a7b-9b10-000000000030",
				occurredAt: new Date("2026-11-18T08:00:00.000Z"),
			});

			expect(capturedUrl).toBe(
				"http://127.0.0.1/api/v2/alt.reading.v1.ReadingService/QueueArticle",
			);
			expect(JSON.parse(capturedBody)).toEqual({
				articleId: "art-1",
				clientEventId: "01938e82-7c00-7a7b-9b10-000000000030",
				occurredAt: "2026-11-18T08:00:00Z",
				surface: "READING_SURFACE_SWIPE",
			});
			expect(result.outcome).toBe(QueueArticleOutcome.QUEUED);
			expect(result.cap).toBe(7);
			expect(result.items).toHaveLength(1);
			expect(result.items[0]).toMatchObject({
				articleId: "art-1",
				title: "Queued Article",
				url: "https://example.com/1",
				sourceName: "Example Feed",
				imageUrl: "/v1/images/proxy/abc",
			});
			expect(result.items[0]?.queuedAt?.toISOString()).toBe(
				"2026-11-18T08:00:00.000Z",
			);
			expect(result.items[0]?.expiresAt?.toISOString()).toBe(
				"2026-11-20T08:00:00.000Z",
			);
		});

		it("UnqueueArticle sends articleId, clientEventId, and occurredAt", async () => {
			let capturedUrl = "";
			let capturedBody = "";
			const stubFetch = vi.fn(
				async (input: RequestInfo | URL, init?: RequestInit) => {
					capturedUrl = String(input);
					if (typeof init?.body === "string") {
						capturedBody = init.body;
					} else if (init?.body instanceof Uint8Array) {
						capturedBody = new TextDecoder().decode(init.body);
					}
					return new Response(JSON.stringify({}), {
						status: 200,
						headers: { "Content-Type": "application/json" },
					});
				},
			);
			const transport = createConnectTransport({
				baseUrl: "http://127.0.0.1/api/v2",
				fetch: stubFetch,
			});

			await unqueueArticle(transport, {
				articleId: "art-1",
				clientEventId: "01938e82-7c00-7a7b-9b10-000000000031",
				occurredAt: new Date("2026-11-18T09:00:00.000Z"),
			});

			expect(capturedUrl).toBe(
				"http://127.0.0.1/api/v2/alt.reading.v1.ReadingService/UnqueueArticle",
			);
			expect(JSON.parse(capturedBody)).toEqual({
				articleId: "art-1",
				clientEventId: "01938e82-7c00-7a7b-9b10-000000000031",
				occurredAt: "2026-11-18T09:00:00Z",
			});
		});

		it("GetReadTodayQueue sends readSince and returns items, cap, and readCountSince", async () => {
			let capturedUrl = "";
			let capturedBody = "";
			const stubFetch = vi.fn(
				async (input: RequestInfo | URL, init?: RequestInit) => {
					capturedUrl = String(input);
					if (typeof init?.body === "string") {
						capturedBody = init.body;
					} else if (init?.body instanceof Uint8Array) {
						capturedBody = new TextDecoder().decode(init.body);
					}
					return new Response(
						JSON.stringify({
							items: [],
							cap: 7,
							readCountSince: 4,
						}),
						{ status: 200, headers: { "Content-Type": "application/json" } },
					);
				},
			);
			const transport = createConnectTransport({
				baseUrl: "http://127.0.0.1/api/v2",
				fetch: stubFetch,
			});

			const readSince = new Date("2026-11-18T15:00:00.000Z");
			const result = await getReadTodayQueue(transport, readSince);

			expect(capturedUrl).toBe(
				"http://127.0.0.1/api/v2/alt.reading.v1.ReadingService/GetReadTodayQueue",
			);
			expect(JSON.parse(capturedBody)).toEqual({
				readSince: "2026-11-18T15:00:00Z",
			});
			expect(result).toEqual({
				items: [],
				cap: 7,
				readCountSince: 4,
			});
		});

		it("pins schema fields for queue request messages", () => {
			expect(QueueArticleRequestSchema.fields.map((f) => f.localName)).toEqual([
				"articleId",
				"clientEventId",
				"occurredAt",
				"surface",
			]);
			expect(
				UnqueueArticleRequestSchema.fields.map((f) => f.localName),
			).toEqual(["articleId", "clientEventId", "occurredAt"]);
			expect(
				GetReadTodayQueueRequestSchema.fields.map((f) => f.localName),
			).toEqual(["readSince"]);
		});
	});

	describe("Takeaway revisit and connection RPCs", () => {
		function stub(responseBody: unknown) {
			const captured = { url: "", body: "" };
			const stubFetch = vi.fn(
				async (input: RequestInfo | URL, init?: RequestInit) => {
					captured.url = String(input);
					if (typeof init?.body === "string") {
						captured.body = init.body;
					} else if (init?.body instanceof Uint8Array) {
						captured.body = new TextDecoder().decode(init.body);
					}
					return new Response(JSON.stringify(responseBody), {
						status: 200,
						headers: { "Content-Type": "application/json" },
					});
				},
			);
			const transport = createConnectTransport({
				baseUrl: "http://127.0.0.1/api/v2",
				fetch: stubFetch,
			});
			return { captured, transport };
		}
		const base = "http://127.0.0.1/api/v2/alt.reading.v1.ReadingService/";

		const takeawayJson = {
			annotation: {
				annotationId: "01938e82-7c00-7a7b-9b20-000000000001",
				articleId: "01938e82-7c00-7a7b-9b10-000000000001",
				stance: "ANNOTATION_STANCE_QUESTION",
				excerpt: "an excerpt",
				note: "a note",
				createdAt: "2026-11-10T08:00:00Z",
			},
			articleTitle: "Source article",
			articleUrl: "https://example.com/a",
			themeIds: ["theme-1"],
			resolvedAt: "2026-11-12T08:00:00Z",
			resolutionNote: "answered",
		};

		it("ListRevisitTakeaways sends localDate and maps items, reasons and counts", async () => {
			const { captured, transport } = stub({
				items: [
					{
						takeaway: takeawayJson,
						reason: "REVISIT_REASON_RELATED_RECENT_READ",
						daysSinceSaved: 18,
						relatedArticleId: "01938e82-7c00-7a7b-9b10-000000000002",
						relatedArticleTitle: "Recent read",
					},
				],
				selectorVersion: 1,
				totalCount: 500,
				totalCountCapped: true,
			});
			const offsetSpy = vi
				.spyOn(Date.prototype, "getTimezoneOffset")
				.mockReturnValue(-540);
			let result: Awaited<ReturnType<typeof listRevisitTakeaways>>;
			try {
				// 15:30Z is already the next day in JST (+09:00).
				result = await listRevisitTakeaways(
					transport,
					new Date("2026-11-28T15:30:00Z"),
				);
			} finally {
				offsetSpy.mockRestore();
			}
			expect(captured.url).toBe(`${base}ListRevisitTakeaways`);
			expect(JSON.parse(captured.body)).toEqual({
				localDate: "2026-11-29",
				utcOffsetMinutes: 540,
			});
			expect(result.totalCount).toBe(500);
			expect(result.totalCountCapped).toBe(true);
			expect(result.items).toHaveLength(1);
			expect(result.items[0]).toMatchObject({
				reason: RevisitReason.RELATED_RECENT_READ,
				daysSinceSaved: 18,
				relatedArticleId: "01938e82-7c00-7a7b-9b10-000000000002",
				relatedArticleTitle: "Recent read",
				annotationId: "01938e82-7c00-7a7b-9b20-000000000001",
				articleTitle: "Source article",
				articleUrl: "https://example.com/a",
				themeIds: ["theme-1"],
				note: "a note",
				excerpt: "an excerpt",
				resolutionNote: "answered",
			});
			expect(result.items[0]?.resolvedAt?.toISOString()).toBe(
				"2026-11-12T08:00:00.000Z",
			);
			expect(result.items[0]?.hiddenAt).toBeNull();
		});

		it("ListTakeaways sends pageSize/pageToken and maps hidden and resolved state", async () => {
			const { captured, transport } = stub({
				items: [{ ...takeawayJson, hiddenAt: "2026-11-11T08:00:00Z" }],
				nextPageToken: "tok-2",
			});
			const result = await listTakeaways(transport, {
				pageSize: 30,
				pageToken: "tok-1",
			});
			expect(captured.url).toBe(`${base}ListTakeaways`);
			expect(JSON.parse(captured.body)).toEqual({
				pageSize: 30,
				pageToken: "tok-1",
			});
			expect(result.nextPageToken).toBe("tok-2");
			expect(result.items[0]?.hiddenAt?.toISOString()).toBe(
				"2026-11-11T08:00:00.000Z",
			);
			expect(result.items[0]?.articleTitle).toBe("Source article");
		});

		it("ListTakeaways and ListRevisitTakeaways drop items without an annotation id", async () => {
			const orphan = {
				articleTitle: "No annotation",
				articleUrl: "https://example.com/x",
			};
			const list = stub({
				items: [orphan, takeawayJson],
				nextPageToken: "",
			});
			const page = await listTakeaways(list.transport);
			expect(page.items).toHaveLength(1);
			expect(page.items[0]?.annotationId).toBe(
				"01938e82-7c00-7a7b-9b20-000000000001",
			);

			const revisit = stub({
				items: [
					{ takeaway: orphan, reason: "REVISIT_REASON_OPEN_QUESTION" },
					{ takeaway: takeawayJson, reason: "REVISIT_REASON_OPEN_QUESTION" },
				],
				selectorVersion: 1,
				totalCount: 2,
				totalCountCapped: false,
			});
			const result = await listRevisitTakeaways(revisit.transport, new Date());
			expect(result.items).toHaveLength(1);
		});

		it("HideTakeawayFromRevisit sends annotationId and a UUIDv7 clientEventId", async () => {
			const { captured, transport } = stub({});
			await hideTakeawayFromRevisit(
				transport,
				"01938e82-7c00-7a7b-9b20-000000000001",
			);
			expect(captured.url).toBe(`${base}HideTakeawayFromRevisit`);
			const body = JSON.parse(captured.body);
			expect(body.annotationId).toBe("01938e82-7c00-7a7b-9b20-000000000001");
			expect(body.clientEventId).toMatch(
				/^[0-9a-f]{8}-[0-9a-f]{4}-7[0-9a-f]{3}-[0-9a-f]{4}-[0-9a-f]{12}$/,
			);
		});

		it("ResolveTakeawayQuestion sends annotationId, resolutionNote and clientEventId", async () => {
			const { captured, transport } = stub({});
			await resolveTakeawayQuestion(
				transport,
				"01938e82-7c00-7a7b-9b20-000000000001",
				"Settled by the follow-up piece",
				{ clientEventId: "01938e82-7c00-7a7b-9b10-000000000040" },
			);
			expect(captured.url).toBe(`${base}ResolveTakeawayQuestion`);
			expect(JSON.parse(captured.body)).toEqual({
				annotationId: "01938e82-7c00-7a7b-9b20-000000000001",
				resolutionNote: "Settled by the follow-up piece",
				clientEventId: "01938e82-7c00-7a7b-9b10-000000000040",
			});
		});

		it("ListArticleConnections sends articleId and maps rows with takeaways and judgment", async () => {
			const { captured, transport } = stub({
				connections: [
					{
						targetArticleId: "01938e82-7c00-7a7b-9b10-000000000009",
						title: "Earlier read",
						url: "https://example.com/earlier",
						readAt: "2026-11-03T08:00:00Z",
						takeaways: [takeawayJson.annotation],
						judgment: "CONNECTION_JUDGMENT_CONNECTED",
					},
				],
			});
			const result = await listArticleConnections(
				transport,
				"01938e82-7c00-7a7b-9b10-000000000001",
			);
			expect(captured.url).toBe(`${base}ListArticleConnections`);
			expect(JSON.parse(captured.body)).toEqual({
				articleId: "01938e82-7c00-7a7b-9b10-000000000001",
			});
			expect(result).toHaveLength(1);
			expect(result[0]).toMatchObject({
				targetArticleId: "01938e82-7c00-7a7b-9b10-000000000009",
				title: "Earlier read",
				url: "https://example.com/earlier",
				judgment: ConnectionJudgment.CONNECTED,
			});
			expect(result[0]?.readAt?.toISOString()).toBe("2026-11-03T08:00:00.000Z");
			expect(result[0]?.takeaways[0]?.note).toBe("a note");
		});

		it("JudgeArticleConnection sends origin, target, judgment and clientEventId", async () => {
			const { captured, transport } = stub({});
			await judgeArticleConnection(transport, {
				originArticleId: "01938e82-7c00-7a7b-9b10-000000000001",
				targetArticleId: "01938e82-7c00-7a7b-9b10-000000000009",
				judgment: ConnectionJudgment.NOT_CONNECTED,
				clientEventId: "01938e82-7c00-7a7b-9b10-000000000041",
			});
			expect(captured.url).toBe(`${base}JudgeArticleConnection`);
			expect(JSON.parse(captured.body)).toEqual({
				originArticleId: "01938e82-7c00-7a7b-9b10-000000000001",
				targetArticleId: "01938e82-7c00-7a7b-9b10-000000000009",
				judgment: "CONNECTION_JUDGMENT_NOT_CONNECTED",
				clientEventId: "01938e82-7c00-7a7b-9b10-000000000041",
			});
		});

		it("pins schema fields for the new request messages", () => {
			const names = (s: { fields: { localName: string }[] }) =>
				s.fields.map((f) => f.localName);
			expect(names(ListRevisitTakeawaysRequestSchema)).toEqual([
				"localDate",
				"utcOffsetMinutes",
			]);
			expect(names(ListTakeawaysRequestSchema)).toEqual([
				"pageSize",
				"pageToken",
			]);
			expect(names(HideTakeawayFromRevisitRequestSchema)).toEqual([
				"annotationId",
				"clientEventId",
			]);
			expect(names(ResolveTakeawayQuestionRequestSchema)).toEqual([
				"annotationId",
				"resolutionNote",
				"clientEventId",
			]);
			expect(names(ListArticleConnectionsRequestSchema)).toEqual(["articleId"]);
			expect(names(JudgeArticleConnectionRequestSchema)).toEqual([
				"originArticleId",
				"targetArticleId",
				"judgment",
				"clientEventId",
			]);
		});
	});
});
