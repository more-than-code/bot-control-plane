import assert from 'node:assert/strict';
import { test } from 'node:test';
import { agentPrompt } from '../src/lib/add-host.ts';
import { PROJECT } from './harness.ts';

test('the agent prompt names the slug, the guide, the approval step and the stop rules, and carries no server', () => {
	const prompt = agentPrompt(PROJECT.slug);
	assert.match(prompt, /Deploybot project "lab"/);
	assert.equal(prompt.includes('--project lab'), true);
	assert.equal(prompt.includes('https://deploybot.dev/llms.txt'), true);
	assert.equal(prompt.includes('the AI agent enrol runbook it links'), true);
	assert.match(prompt, /show me the install command and stop until I agree\. If this host only runs catalog images, it uses the policy flags \(--project lab, the --image patterns, --enable\)/);
	assert.match(prompt, /Enrol it with "install\.sh enroll --approve"[^\n]*give me the "approve:" link it prints\. I will approve the host myself\./);
	assert.match(prompt, /Never approve the host yourself\./);
	assert.doesNotMatch(prompt, /join token|--join-token|[A-Za-z0-9_-]{24,}/i);
	assert.doesNotMatch(prompt, /wss?:\/\/|api\.deploybot|api2\.|--server|127\.0\.0\.1|localhost/);
	const urls = [...prompt.matchAll(/https?:\/\/\S+/g)].map((match) => match[0]);
	assert.deepEqual(urls, ['https://deploybot.dev/llms.txt']);
});
