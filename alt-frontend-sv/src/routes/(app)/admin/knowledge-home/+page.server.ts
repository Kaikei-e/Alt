import { redirect } from "@sveltejs/kit";
import { fetchKnowledgeHomeAdminSnapshot } from "#lib/server/knowledge-home-admin.js";
import { getUserRole } from "#lib/server/user-role.js";

export const load = async ({ locals }) => {
	if (getUserRole(locals.user) !== "admin") {
		throw redirect(303, "/dashboard");
	}

	if (!locals.backendToken) {
		return {
			adminData: {
				health: null,
				flags: null,
				sloStatus: null,
				reprojectRuns: null,
				systemMetrics: null,
			},
			error: "Could not load admin data.",
		};
	}

	try {
		return {
			adminData: await fetchKnowledgeHomeAdminSnapshot(locals.backendToken),
			error: null,
		};
	} catch (error) {
		console.error(
			"[knowledge-home-admin] Failed to load admin snapshot:",
			error,
		);
		return {
			adminData: {
				health: null,
				flags: null,
				sloStatus: null,
				reprojectRuns: null,
				systemMetrics: null,
			},
			error: "Could not load admin data.",
		};
	}
};
