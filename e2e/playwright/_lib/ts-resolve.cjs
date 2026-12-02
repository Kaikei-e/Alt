// Lets offline tests import suite TypeScript directly. Node strips the types
// itself (TypeScript 7 ships no JS compiler API to transpile with); the only
// gap is that the suites import siblings by their emitted ".js" name.
const { registerHooks } = require("node:module");
const { existsSync } = require("node:fs");
const { fileURLToPath } = require("node:url");

registerHooks({
	resolve(specifier, context, nextResolve) {
		if (specifier.startsWith(".") && specifier.endsWith(".js") && context.parentURL?.endsWith(".ts")) {
			const tsURL = new URL(`${specifier.slice(0, -3)}.ts`, context.parentURL);
			if (existsSync(fileURLToPath(tsURL))) {
				return nextResolve(tsURL.href, context);
			}
		}
		return nextResolve(specifier, context);
	},
});
