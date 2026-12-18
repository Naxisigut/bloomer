// Development-only synthetic Agents. Never executes Darkbloom or touches Agent files.
// node dev/mock-agent.mjs -- serves ports 18190/18191 for the static-browser checklist.
import http from 'node:http';
import { demoQuery } from '../public/demo.js';
import { validateControl, validateLongTaskRestartSettings, validateNoTaskRestartSettings } from '../public/agent-client.js';

function mockNetworkRates(autoSwitch) {
  const now = new Date();
  const stamp = now.toISOString();
  return {
    enabled: true,
    auto_switch: autoSwitch,
    auto_switch_since: autoSwitch ? new Date(+now - 45 * 60_000).toISOString() : null,
    window_samples: 5,
    samples: 5,
    updated_at: stamp,
    snapshot_at: stamp,
    current_model: 'mock/model-a',
    recommendation: { model: 'mock/model-b', usd_per_hour_micro: '88000', fallback: false },
    candidates: [
      { model: 'mock/model-b', downloaded: true, avg_providers: 20, requests_per_hour: 100, tokens_per_hour: 300000, usd_per_hour_micro: '88000', price_source: 'official', insufficient: false, tier_avg_providers: 20, all_avg_providers: 34, cohort: 'tier', all: { samples: 5, avg_providers: 34, busy_ratio: 0.4, requests_per_hour: 70, tokens_per_hour: 210000, usd_per_hour_micro: '62000', trimmed_usd_per_hour_micro: '50000' }, tier: { samples: 5, avg_providers: 20, busy_ratio: 0.55, requests_per_hour: 100, tokens_per_hour: 300000, usd_per_hour_micro: '88000', trimmed_usd_per_hour_micro: '71000' } },
      { model: 'mock/model-a', downloaded: true, avg_providers: 18, requests_per_hour: 80, tokens_per_hour: 240000, usd_per_hour_micro: '65000', price_source: 'official', insufficient: false, tier_avg_providers: 18, all_avg_providers: 30, cohort: 'tier', all: { samples: 5, avg_providers: 30, busy_ratio: 0.36, requests_per_hour: 55, tokens_per_hour: 165000, usd_per_hour_micro: '45000', trimmed_usd_per_hour_micro: '38000' }, tier: { samples: 5, avg_providers: 18, busy_ratio: 0.5, requests_per_hour: 80, tokens_per_hour: 240000, usd_per_hour_micro: '65000', trimmed_usd_per_hour_micro: '54000' } },
    ],
    switch: { next_eligible_at: new Date(+now + 20 * 60_000).toISOString(), blocked_reason: autoSwitch ? 'warming_up' : 'auto_switch_off', backoff_until: null },
    last_error: null,
    cohort_chips: ['M5 Ultra', 'M5 Max', 'M5 Pro', 'M3 Ultra'],
    tier_chips: ['M5 Pro', 'M3 Ultra'],
    min_providers: 3,
  };
}

for (const port of [18190, 18191]) {
  const jobs = []; let loseFirstResponse = true; let longTaskRestart = false; let noTaskRestart = false;
  const server = http.createServer(async (req, res) => {
    res.setHeader('Cache-Control', 'no-store'); res.setHeader('Access-Control-Allow-Origin', '*');
    res.setHeader('Content-Type', 'application/json');
    const send = (status, body) => { res.writeHead(status); res.end(JSON.stringify(body)); };
    if (req.method === 'OPTIONS') {
      res.setHeader('Access-Control-Allow-Methods', 'GET, POST');
      res.setHeader('Access-Control-Allow-Headers', 'Authorization, Content-Type');
      res.writeHead(204); res.end(); return;
    }
    if (req.headers.authorization !== 'Bearer bloomer-mock-only') { send(401, { code: 'unauthorized' }); return; }
    const url = new URL(req.url, `http://127.0.0.1:${port}`);
    // Log method/path only; no headers, bodies or tokens.
    console.log(`${port} ${req.method} ${url.pathname}`);
    if (url.pathname.startsWith('/v1/device/network-rates')) {
      if (req.method === 'GET' && url.pathname === '/v1/device/network-rates/token-trend') { send(200, demoQuery('network-rates-token-trend')); return; }
      if (req.method === 'GET' && url.pathname === '/v1/device/network-rates') { send(200, mockNetworkRates(false)); return; }
      send(404, { code: 'not_found' }); return;
    }
    if (url.pathname === '/v1/device/long-task-restart') {
      if (req.method === 'GET') { send(200, { enabled: longTaskRestart }); return; }
      if (req.method === 'POST') {
        try {
          const chunks = []; for await (const chunk of req) chunks.push(chunk);
          const input = validateLongTaskRestartSettings(JSON.parse(Buffer.concat(chunks).toString()));
          longTaskRestart = input.enabled;
          send(200, { enabled: longTaskRestart });
        } catch { send(400, { code: 'invalid_request' }); }
        return;
      }
      send(405, { code: 'method_not_allowed' }); return;
    }
    if (url.pathname === '/v1/device/no-task-restart') {
      if (req.method === 'GET') { send(200, { enabled: noTaskRestart }); return; }
      if (req.method === 'POST') {
        try {
          const chunks = []; for await (const chunk of req) chunks.push(chunk);
          const input = validateNoTaskRestartSettings(JSON.parse(Buffer.concat(chunks).toString()));
          noTaskRestart = input.enabled;
          send(200, { enabled: noTaskRestart });
        } catch { send(400, { code: 'invalid_request' }); }
        return;
      }
      send(405, { code: 'method_not_allowed' }); return;
    }
    if (url.pathname.startsWith('/v1/device/control')) {
      if (req.method === 'POST' && url.pathname === '/v1/device/control/jobs') {
        try {
          const chunks = []; for await (const chunk of req) chunks.push(chunk);
          const input = validateControl(JSON.parse(Buffer.concat(chunks).toString()));
          let job = jobs.find(job => job.request_id === input.request_id);
          if (job && JSON.stringify(job.models || []) !== JSON.stringify(input.models || []) || job && job.action !== input.action) { send(409, { code: 'request_conflict' }); return; }
          if (!job) {
            job = { ...input, id: `mock-job-${jobs.length+1}`, status: 'running', created_at: new Date().toISOString() }; jobs.unshift(job);
            setTimeout(() => { job.status = 'succeeded'; job.finished_at = new Date().toISOString(); }, 6000);
          }
          if (loseFirstResponse) { loseFirstResponse = false; res.destroy(); return; }
          send(202, job);
        } catch { send(400, { code: 'invalid_request' }); }
      } else if (url.pathname.endsWith('/models')) send(200, { local: [{ id: 'mock/model-a', display_name: '模拟本地模型 A' }], catalog: [{ id: 'mock/model-b', display_name: '模拟目录模型 B' }] });
      else send(200, { enabled: true, available: true, jobs });
      return;
    }
    const routes = { '/v1/alerts': 'alerts', '/v1/health': 'health', '/v1/account/overview': 'overview', '/v1/account/summary': 'summary', '/v1/earnings': 'earnings', '/v1/earnings/stats': 'stats', '/v1/earnings/analysis': 'analysis', '/v1/device/state': 'device-state' };
    try {
      if (!routes[url.pathname] || req.method !== 'GET') { send(404, { code: 'not_found' }); return; }
      const body = demoQuery(routes[url.pathname], url.searchParams);
      if (url.pathname === '/v1/health') {
        const now = new Date();
        body.version = `mock-${port}`;
        body.server_time = now.toISOString();
        body.next_collection_at = new Date(+now + 45_000).toISOString();
      }
      send(200, body);
    } catch (error) { send(error.status || 500, { code: error.code || 'internal_error' }); }
  });
  server.listen(port, '127.0.0.1', () => console.log(`Synthetic Agent http://127.0.0.1:${port}; allow any origin`));
  for (const signal of ['SIGINT', 'SIGTERM']) process.on(signal, () => server.close());
}
