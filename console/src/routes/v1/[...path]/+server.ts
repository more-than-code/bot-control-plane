import { passThrough } from '$lib/server/api';
import type { RequestHandler } from './$types';

// The Node console's own-origin /v1 for ported pages (spec-console-embedded §9); goes with lib/server in PR 7.
export const GET: RequestHandler = (event) => passThrough(event);
export const POST: RequestHandler = (event) => passThrough(event);
export const PUT: RequestHandler = (event) => passThrough(event);
export const PATCH: RequestHandler = (event) => passThrough(event);
export const DELETE: RequestHandler = (event) => passThrough(event);
