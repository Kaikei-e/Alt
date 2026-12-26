import { describe, expect, it } from "vitest";
import { reroute } from "./hooks";

const rerouted = (pathname: string) =>
	reroute({ url: new URL(pathname, "http://localhost"), fetch });

describe("reroute", () => {
	it("hands a missing build script to our own server hook instead of the framework's 404", () => {
		expect(rerouted("/_app/immutable/nodes/12.abc.js")).toBeTypeOf("string");
		expect(rerouted("/_app/immutable/nodes/12.abc.js")).not.toMatch(/^\/_app/);
	});

	it("leaves every other address alone", () => {
		expect(rerouted("/today")).toBeUndefined();
		expect(rerouted("/_app/version.json")).toBeUndefined();
	});
});
