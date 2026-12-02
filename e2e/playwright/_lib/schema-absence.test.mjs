// The suites' zod schemas only ever run against a live staging stack, so a
// change in how zod reads them surfaces in CI and nowhere else. Absence fences
// (`has_more: z.undefined()`) are the fragile case: zod 3 treated a key that
// accepts undefined as optional, zod 4 requires `.optional()`, and the fence
// then rejects the very bodies it exists to accept. JSON cannot carry
// undefined, so a key that admits nothing else must admit being absent or no
// response can ever satisfy it. Walk every exported object schema offline and
// check exactly that.
import "./ts-resolve.cjs";
import { test } from "node:test";
import assert from "node:assert/strict";
import { globSync } from "node:fs";
import { dirname, resolve } from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { z } from "zod";

const root = resolve(dirname(fileURLToPath(import.meta.url)), "..");
const modules = [...globSync("*/src/schemas.ts", { cwd: root }), "_shared/schemas.ts"].sort();
const jsonValues = [null, false, 0, "", [], {}];

function isAbsenceFence(field) {
	return field.safeParse(undefined).success && jsonValues.every((value) => !field.safeParse(value).success);
}

function absenceViolations(name, schema) {
	return Object.entries(schema.shape)
		.filter(([key, field]) => isAbsenceFence(field) && !z.object({ [key]: field }).safeParse({}).success)
		.map(([key]) => `${name}.${key}`);
}

test("schema modules are found", () => {
	assert.ok(modules.length > 1, `expected suite schema modules under ${root}`);
});

for (const rel of modules) {
	test(`${rel}: absence fences accept an absent key`, async () => {
		const exported = await import(pathToFileURL(resolve(root, rel)).href);
		const violations = Object.entries(exported)
			.filter(([, value]) => value instanceof z.ZodObject)
			.flatMap(([name, schema]) => absenceViolations(name, schema));
		assert.deepEqual(violations, [], "write the absence fence as `z.undefined().optional()`");
	});
}
