import assert from 'node:assert/strict';
import { test } from 'node:test';
import { checkKitGuard, formatViolations } from '@more-than-code/product-kit-web/guard';

test('no local copies of kit components, no colour literals (kit guard)', () => {
	const violations = checkKitGuard({ root: new URL('..', import.meta.url) });
	assert.deepEqual(violations, [], formatViolations(violations));
});
