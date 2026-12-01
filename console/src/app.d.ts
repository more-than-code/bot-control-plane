import type { Org, Project, User } from '$lib/api-types';
import type { ApiTransport } from '$lib/request-api';

declare global {
	namespace App {
		// interface Error {}
		interface Locals {
			user: User | null;
			projects: Project[];
			/** The caller's organizations from `/v1/me` (api-v1 v1.24). */
			orgs: Org[];
			sessionUnavailable: boolean;
			/** How shared page code calls the API (`$lib/request-api`); set in hooks.server.ts and by `$lib/browser-event`. */
			api?: ApiTransport;
		}
		// interface PageData {}
		// interface PageState {}
		// interface Platform {}
	}
}

export {};
