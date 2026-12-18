import test from 'node:test';
import assert from 'node:assert/strict';
import { queryAgent, submitSurgeAlert } from '../public/agent-client.js';
import { demoQuery } from '../public/demo.js';
import { surgeElapsedMinutes, surgeModelChoices, surgeRowState, validateSurgeAlertResponse, validateSurgeAlertSettings } from '../public/surge-ui.js';

const device = { url: 'https://mac.tail123.ts.net:8443', token: 'synthetic-test-token' };
const status = () => demoQuery('surge-alert', new URLSearchParams(), new Date('2026-12-18T02:00:00Z'));

test('surge status validation accepts the agent shape and rejects malformed rows', () => {
  const body = status();
  assert.equal(validateSurgeAlertResponse(body), body);
  assert.deepEqual(body.tier_chips, ['M5 Pro', 'M3 Ultra']);
  assert.throws(() => validateSurgeAlertResponse({ ...body, enabled: 'yes' }));
  assert.throws(() => validateSurgeAlertResponse({ ...body, baseline_usd_per_hour_micro: 12 }));
  assert.throws(() => validateSurgeAlertResponse({ ...body, models: [{ ...body.models[0], usd_per_hour_micro: '1.5' }] }));
  assert.throws(() => validateSurgeAlertResponse({ ...body, resident_models: ['../x'] }));
  assert.doesNotThrow(() => validateSurgeAlertResponse({ ...body, baseline_usd_per_hour_micro: null, evaluated_at: null, blocked_reason: 'baseline_unavailable', models: [] }));
});

test('surge settings validation enforces bounds and unique models', () => {
  assert.deepEqual(validateSurgeAlertSettings({ enabled: true, duration_minutes: 15, resident_models: ['gpt-oss-20b'] }), { enabled: true, duration_minutes: 15, resident_models: ['gpt-oss-20b'] });
  for (const bad of [
    { enabled: true, duration_minutes: 0, resident_models: [] },
    { enabled: true, duration_minutes: 241, resident_models: [] },
    { enabled: true, duration_minutes: 10.5, resident_models: [] },
    { enabled: true, duration_minutes: 10, resident_models: ['a', 'a'] },
    { enabled: true, duration_minutes: 10 },
    { enabled: true, duration_minutes: 10, resident_models: [], extra: 1 },
  ]) assert.throws(() => validateSurgeAlertSettings(bad));
});

test('model choices keep residents and list every same-tier model once', () => {
  const choices = surgeModelChoices({ resident_models: ['only-resident', 'gpt-oss-20b'], models: [{ model: 'gpt-oss-20b' }, { model: 'qwen3.5-35b-a3b' }] });
  assert.deepEqual([...choices].sort(), ['gpt-oss-20b', 'only-resident', 'qwen3.5-35b-a3b']);
});

test('row state explains resident, counting, alerted and below-baseline models', () => {
  const now = Date.parse('2026-12-18T02:00:00Z');
  const since = new Date(now - 6 * 60_000).toISOString();
  assert.equal(surgeElapsedMinutes(since, now), 6);
  assert.equal(surgeRowState({ resident: true }, 10, now).text, '常态驻守');
  assert.equal(surgeRowState({ resident: false, surging_since: since, alerted: false, above: true }, 10, now).text, '高价潮 · 6/10 分钟');
  assert.equal(surgeRowState({ resident: false, surging_since: since, alerted: true, above: true }, 10, now).text, '已提醒 · 持续 6 分钟');
  assert.equal(surgeRowState({ resident: false, surging_since: null, alerted: false, above: true }, 10, now).text, '高于常态');
  assert.equal(surgeRowState({ resident: false, surging_since: null, alerted: false, above: false }, 10, now).text, '低于常态');
});

test('surge endpoint posts validated settings and maps old agents to unsupported', async () => {
  let request;
  const ok = async (url, init) => { request = { url: String(url), init }; return new Response(JSON.stringify(status()), { status: 200 }); };
  await submitSurgeAlert(device, { enabled: true, duration_minutes: 12, resident_models: ['gpt-oss-20b'] }, { fetcher: ok });
  assert.equal(request.url, 'https://mac.tail123.ts.net:8443/v1/device/surge-alert');
  assert.equal(request.init.method, 'POST');
  assert.deepEqual(JSON.parse(request.init.body), { enabled: true, duration_minutes: 12, resident_models: ['gpt-oss-20b'] });
  assert.throws(() => submitSurgeAlert(device, { enabled: true, duration_minutes: 0, resident_models: [] }, { fetcher: ok }), /高价潮设置格式无效/);
  const old = async () => new Response(JSON.stringify({ code: 'not_found' }), { status: 404 });
  await assert.rejects(queryAgent(device, 'surge-alert', new URLSearchParams(), { fetcher: old }), error => error.code === 'surge_alert_unsupported');
  const malformed = async () => new Response(JSON.stringify({ enabled: true }), { status: 200 });
  await assert.rejects(queryAgent(device, 'surge-alert', new URLSearchParams(), { fetcher: malformed }), error => error.code === 'invalid_response');
});
