// Run with Node's TypeScript support: node web/scripts/panel.check.mjs
import assert from 'node:assert/strict';
import { mock } from 'node:test';
import { fetchLiveRoster } from '../src/data/liveMesh.ts';
import { panelRequest, retryDeadline, scheduleAt } from '../src/data/panelRequest.ts';

const now = Date.UTC(2026, 11, 15);
mock.timers.enable({ apis: ['Date', 'setTimeout'], now });
globalThis.window = globalThis;
const room = { baseUrl: '', token: 'fixture' };
const other = { baseUrl: 'https://other.invalid', token: 'other' };
const previous = { discovery_status: 'connected', is_cached: false, members: [{ device_id: 'alpha' }] };
const calls = [];
const responses = [
  new Response('too many requests\n', { status: 429, headers: { 'Retry-After': '7' } }),
  Response.json(previous),
  new Response('too many failed token attempts\n', { status: 429 }),
  new Response('', { status: 401 }),
  new Response('a probe is already running; wait for it to finish\n', { status: 429 }),
  Response.json(previous),
];
globalThis.fetch = async (url, options) => {
  calls.push([url, options.method, options.headers['X-Panel-Token']]);
  return responses.shift();
};

assert.equal(retryDeadline(' 7 '), now + 7000);
assert.equal(retryDeadline(new Date(now + 8000).toUTCString()), now + 8000);
assert.equal(retryDeadline('0'), now + 1000);
for (const invalid of [null, '', '-1', '2.5', '7 seconds', '9'.repeat(30)]) {
  assert.equal(retryDeadline(invalid), now + 5000);
}
const limited = await fetchLiveRoster(previous, room);
assert.equal(limited.error, null);
assert.equal(limited.needsToken, false);
assert.equal(limited.data.retry_in_seconds, 7);
assert.equal(limited.data.is_cached, true);
assert.equal(previous.is_cached, false);
assert.equal(limited.data.members, previous.members);
let retries = 0;
scheduleAt(limited.limit.retryAt, () => retries++);
const cancel = scheduleAt(limited.limit.retryAt, () => assert.fail('cancelled timer fired'));
cancel();
mock.timers.tick(6000);
assert.equal(retries, 0);
assert.equal(await panelRequest(room, '/api/probe?device=alpha'), limited.limit);
assert.equal((await fetchLiveRoster(null, room)).data.is_cached, false);
assert.equal(calls.length, 1);
assert.equal((await fetchLiveRoster(null, other)).error, null);
mock.timers.tick(1000);
assert.equal(retries, 1);
const failed = await fetchLiveRoster(null, room);
assert.equal(failed.limit.failedToken, true);
assert.equal(failed.data.retry_in_seconds, 5);
mock.timers.tick(5000);
assert.equal((await fetchLiveRoster(null, room)).error, 'data.errCredentialRejected');
const busy = await panelRequest(room, '/api/probe?device=alpha');
assert.equal(busy.retryAt, Date.now() + 5000);
assert.equal((await fetchLiveRoster(null, room)).error, null);
assert.deepEqual(calls[1], ['https://other.invalid/api/mesh', 'GET', 'other']);
assert.deepEqual(calls[4], ['/api/probe?device=alpha', 'POST', 'fixture']);
assert.equal(calls.length, 6);
globalThis.fetch = async () => { throw new TypeError('Failed to fetch'); };
assert.equal((await fetchLiveRoster(previous, room)).error, 'data.errUnreachable');
await assert.rejects(fetchLiveRoster(null, room, AbortSignal.abort()), { name: 'AbortError' });
mock.timers.reset();
console.log('panel: Retry-After, cache, shared budgets, network isolation, auth and cancellation OK');
