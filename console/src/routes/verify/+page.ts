import { readMethods } from '$lib/account';
import type { PageLoad } from './$types';

export const load: PageLoad = async ({ fetch }) => ({ humanCheck: (await readMethods(fetch))?.humanCheck });
