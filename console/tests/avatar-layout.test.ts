// The avatar helpers are the kit's (account-menu, tested there); the layout load still filters the API's avatar_url
// through the kit's avatarSrc before the account menu shows it (DD yich).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { load as layoutLoad } from '../src/routes/+layout.ts';
import { envelope, installFetch, ORG, PROJECT, runLayoutLoad, USER } from './harness.ts';

const AVATAR = 'https://lh3.googleusercontent.com/a/example=s96-c';

test('the layout load passes the avatar URL only when it is https or on our own origin', async () => {
	const load = async (url: string, avatar: string | null, signedIn = true) => {
		installFetch(() =>
			signedIn ? envelope({ user: { ...USER, avatar_url: avatar }, projects: [PROJECT], orgs: [ORG] }) : envelope(null, 401, 'unauthorized', 'sign in')
		);
		return (await runLayoutLoad(layoutLoad as never, url)) as { user: { avatarUrl: string | null } | null };
	};
	assert.equal((await load('http://console.example/projects', AVATAR)).user?.avatarUrl, AVATAR);
	// A picture the person uploaded (api-v1 v1.123).
	const own = `/v1/users/${USER.id}/avatar?v=0123456789abcdef`;
	assert.equal((await load('http://console.example/projects', own)).user?.avatarUrl, own);
	for (const bad of ['//evil.example/a.png', 'http://example.com/a.png', 'javascript:alert(1)', 'data:image/png;base64,AAAA', 'not a url', ''])
		assert.equal((await load('http://console.example/projects', bad)).user?.avatarUrl, null, bad);
	assert.equal((await load('http://console.example/projects', null)).user?.avatarUrl, null);
	assert.equal((await load('http://console.example/signin', null, false)).user, null);
});
