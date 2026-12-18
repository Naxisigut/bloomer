import { displayModelName } from './models.js';
import { formatUsdPerHourMicro } from './network-rates.js';

export const SURGE_REFRESH_MS = 30_000;
export const SURGE_DURATION_MIN = 1;
export const SURGE_DURATION_MAX = 240;
export const SURGE_RESIDENT_MAX = 16;

const object = value => value !== null && typeof value === 'object' && !Array.isArray(value);
const micro = value => typeof value === 'string' && /^-?\d+$/.test(value);
const time = value => value === null || (typeof value === 'string' && Number.isFinite(Date.parse(value)));
const modelID = value => typeof value === 'string' && /^[A-Za-z0-9][A-Za-z0-9._/-]{0,199}$/.test(value) && !/(^|\/)\.\.?(\/|$)/.test(value);

const reasons = {
  tier_unavailable: '设备端未配置同档（tier_chips 为空），无法计算同档平均收益。',
  insufficient_samples: '全网数据样本还不够，最近 2 分钟的同档估算尚未就绪。',
  stale_data: '全网数据已过期，Agent 可能暂时拉不到统计，恢复后重新计时。',
  baseline_unavailable: '尚未识别本机身份，无法计算本机常态收益。设备产生收益后会自动恢复。',
  bark_disabled: '设备端未开启 Bark 告警，会照常判断高价潮但不会推送。请先在设备端配置 Bark 并重启 Agent。',
};

export function validateSurgeAlertResponse(body) {
  const row = item => object(item) && modelID(item.model) && typeof item.resident === 'boolean' && typeof item.downloaded === 'boolean'
    && Number.isFinite(item.avg_providers) && micro(item.usd_per_hour_micro) && typeof item.above === 'boolean'
    && time(item.surging_since) && typeof item.alerted === 'boolean';
  if (!object(body) || typeof body.available !== 'boolean' || typeof body.enabled !== 'boolean' || typeof body.bark_enabled !== 'boolean'
    || !Number.isInteger(body.duration_minutes) || !Array.isArray(body.resident_models) || !body.resident_models.every(modelID)
    || !Number.isInteger(body.window_minutes) || !Number.isInteger(body.min_providers) || !Number.isInteger(body.baseline_hours)
    || !Array.isArray(body.tier_chips) || !body.tier_chips.every(chip => typeof chip === 'string')
    || !(body.baseline_usd_per_hour_micro === null || micro(body.baseline_usd_per_hour_micro))
    || !time(body.evaluated_at) || !(body.blocked_reason === null || typeof body.blocked_reason === 'string')
    || !Array.isArray(body.models) || !body.models.every(row)) throw new Error('invalid');
  return body;
}

export function validateSurgeAlertSettings(body) {
  if (!object(body) || Object.keys(body).some(key => !['enabled', 'duration_minutes', 'resident_models'].includes(key))
    || typeof body.enabled !== 'boolean' || !Number.isInteger(body.duration_minutes)
    || body.duration_minutes < SURGE_DURATION_MIN || body.duration_minutes > SURGE_DURATION_MAX
    || !Array.isArray(body.resident_models) || body.resident_models.length > SURGE_RESIDENT_MAX
    || new Set(body.resident_models).size !== body.resident_models.length || !body.resident_models.every(modelID)) {
    throw new Error('invalid');
  }
  return { enabled: body.enabled, duration_minutes: body.duration_minutes, resident_models: [...body.resident_models] };
}

// Resident models stay listed even when no same-tier machine runs them right now.
export function surgeModelChoices(status) {
  const ids = new Set(status?.resident_models || []);
  for (const row of status?.models || []) ids.add(row.model);
  return [...ids].sort((a, b) => displayModelName(a).localeCompare(displayModelName(b)));
}

export function surgeElapsedMinutes(since, now = Date.now()) {
  const at = Date.parse(since);
  if (!Number.isFinite(at)) return null;
  return Math.max(0, Math.floor((now - at) / 60_000));
}

export function surgeRowState(row, durationMinutes, now = Date.now()) {
  if (row.resident) return { text: '常态驻守', className: 'warning' };
  if (row.alerted) return { text: `已提醒 · 持续 ${surgeElapsedMinutes(row.surging_since, now)} 分钟`, className: '' };
  if (row.surging_since) return { text: `高价潮 · ${surgeElapsedMinutes(row.surging_since, now)}/${durationMinutes} 分钟`, className: '' };
  if (row.above) return { text: '高于常态', className: '' };
  return { text: '低于常态', className: 'offline' };
}

function ratioText(row, baseline) {
  if (baseline === null) return '—';
  const base = Number(baseline), value = Number(row.usd_per_hour_micro);
  if (!(base > 0)) return value > 0 ? '常态为 0' : '—';
  return `${(value / base).toFixed(1)}×`;
}

export function createSurgeUI({ query, submit, selectedDevice, currentView, currentTab, escape, dateTime }) {
  const $ = selector => document.querySelector(selector);
  let deviceID, status = null, error = '', unsupported = false, loading = false, saving = false, dirty = false, generation = 0, timer = null;
  let draft = null;

  function editable() {
    return deviceID && deviceID !== 'demo' && !unsupported && status?.available && !loading && !saving;
  }
  function draftFrom(value) {
    return { duration: String(value.duration_minutes), residents: new Set(value.resident_models) };
  }
  function renderChoices() {
    const box = $('#surge-resident-models');
    const choices = surgeModelChoices(status);
    box.innerHTML = choices.length
      ? choices.map(id => `<label class="surge-model-choice" title="${escape(id)}"><input type="checkbox" value="${escape(id)}" ${draft?.residents.has(id) ? 'checked' : ''} ${editable() ? '' : 'disabled'}><span>${escape(displayModelName(id))}</span></label>`).join('')
      : '<p class="control-note">还没有同档模型数据，等待全网数据采集后再选择。</p>';
  }
  function renderTable() {
    const body = $('#surge-models-body');
    const rows = status?.models || [];
    if (!rows.length) { body.innerHTML = `<tr><td colspan="5"><div class="empty-state">${loading ? '正在读取…' : '暂无同档模型数据'}</div></td></tr>`; return; }
    const baseline = status.baseline_usd_per_hour_micro;
    body.innerHTML = rows.map(row => {
      const state = surgeRowState(row, status.duration_minutes);
      return `<tr><td title="${escape(row.model)}">${escape(displayModelName(row.model))}${row.downloaded ? '' : '<small class="surge-model-note">未下载</small>'}</td><td class="amount-cell">${escape(formatUsdPerHourMicro(row.usd_per_hour_micro))}</td><td>${escape(row.avg_providers.toFixed(1))}</td><td>${escape(ratioText(row, baseline))}</td><td><span class="status-tag ${state.className}">${escape(state.text)}</span></td></tr>`;
    }).join('');
  }
  function render() {
    const device = selectedDevice();
    if (device?.id !== deviceID) {
      deviceID = device?.id; status = null; error = ''; unsupported = false; loading = false; saving = false; dirty = false; draft = null; generation++;
      if (currentView() === 'devices') queueMicrotask(() => refresh());
    }
    const demo = deviceID === 'demo';
    const toggle = $('#surge-enabled');
    toggle.checked = Boolean(status?.enabled);
    toggle.disabled = !editable();
    const duration = $('#surge-duration');
    if (!dirty && status) draft = draftFrom(status);
    duration.value = draft?.duration ?? '';
    duration.disabled = !editable();
    $('#surge-save').disabled = !editable() || !dirty;
    $('#surge-reset').disabled = !editable() || !dirty;
    renderChoices();
    renderTable();
    const baseline = status?.baseline_usd_per_hour_micro;
    $('#surge-baseline').textContent = baseline == null ? '—' : formatUsdPerHourMicro(baseline);
    $('#surge-baseline-note').textContent = status ? `本机近 ${status.baseline_hours} 小时任务实收 ÷ ${status.baseline_hours}，不含基础奖励` : '';
    $('#surge-window').textContent = status ? `同档 ${status.tier_chips.length ? status.tier_chips.join('/') : '—'} · 近 ${status.window_minutes} 分钟 · 至少 ${status.min_providers} 台` : '—';
    $('#surge-evaluated').textContent = status?.evaluated_at ? dateTime(status.evaluated_at) : '尚未判断';
    const note = demo ? '演示设备不会推送高价潮。'
      : unsupported ? '当前设备 Agent 不支持高价潮提醒，请升级 Agent。'
        : status && !status.available ? '设备端未开启全网数据采集（network_rates.enabled），高价潮提醒不可用。'
          : error || (status?.blocked_reason ? reasons[status.blocked_reason] || '暂时无法判断高价潮。' : '');
    const message = $('#surge-message');
    message.textContent = note;
    message.hidden = !note;
    message.className = `state-message${error || status?.blocked_reason === 'bark_disabled' ? ' warning' : ''}`;
    $('#surge-panel').setAttribute('aria-busy', String(loading || saving));
  }
  function schedule() {
    if (timer) clearTimeout(timer);
    timer = null;
    if (currentView() !== 'devices' || currentTab() !== 'surge' || document.hidden || unsupported || deviceID === 'demo') return;
    timer = setTimeout(() => { timer = null; refresh(); }, SURGE_REFRESH_MS);
  }
  async function refresh() {
    render();
    if (!deviceID || loading || saving) { schedule(); return; }
    const id = deviceID, request = ++generation;
    loading = true; error = ''; render();
    try {
      const response = await query('surge-alert', null, id);
      if (id !== deviceID || request !== generation) return;
      status = response; unsupported = false;
    } catch (failure) {
      if (id !== deviceID || request !== generation) return;
      if (failure.code === 'surge_alert_unsupported') { unsupported = true; status = null; }
      else error = failure.message;
    } finally {
      if (id === deviceID && request === generation) { loading = false; render(); schedule(); }
    }
  }
  async function save(settings) {
    const id = deviceID;
    if (!editable()) return;
    const request = ++generation;
    saving = true; error = ''; render();
    try {
      const response = await submit(id, settings);
      if (id !== deviceID || request !== generation) return;
      status = response; dirty = false; draft = draftFrom(response);
    } catch (failure) {
      if (id !== deviceID || request !== generation) return;
      error = failure.message;
    } finally {
      if (id === deviceID && request === generation) { saving = false; render(); }
    }
  }
  function settingsFrom(enabled) {
    const residents = surgeModelChoices(status).filter(id => draft.residents.has(id));
    return { enabled, duration_minutes: Number(draft.duration), resident_models: residents };
  }
  $('#surge-enabled').addEventListener('change', event => {
    const next = event.target.checked;
    event.target.checked = !next;
    if (!status) return;
    // The toggle applies the saved settings; unsaved edits stay in the form.
    save({ enabled: next, duration_minutes: status.duration_minutes, resident_models: status.resident_models });
  });
  $('#surge-duration').addEventListener('input', event => {
    if (!draft) return;
    draft.duration = event.target.value; dirty = true; render();
  });
  $('#surge-resident-models').addEventListener('change', event => {
    const input = event.target.closest('input[type="checkbox"]');
    if (!input || !draft) return;
    if (input.checked) draft.residents.add(input.value); else draft.residents.delete(input.value);
    dirty = true; render();
  });
  $('#surge-form').addEventListener('submit', event => {
    event.preventDefault();
    if (!draft || !status) return;
    const duration = Number(draft.duration);
    if (!Number.isInteger(duration) || duration < SURGE_DURATION_MIN || duration > SURGE_DURATION_MAX) { error = `持续时间需为 ${SURGE_DURATION_MIN}～${SURGE_DURATION_MAX} 的整数分钟。`; render(); return; }
    if (draft.residents.size > SURGE_RESIDENT_MAX) { error = `常态驻守模型最多 ${SURGE_RESIDENT_MAX} 个。`; render(); return; }
    save(settingsFrom(status.enabled));
  });
  $('#surge-reset').addEventListener('click', () => { dirty = false; draft = status ? draftFrom(status) : null; error = ''; render(); });
  $('#surge-refresh').addEventListener('click', refresh);
  document.addEventListener('visibilitychange', () => { if (document.hidden) { if (timer) clearTimeout(timer); timer = null; } else schedule(); });
  return { render, refresh, stop() { if (timer) clearTimeout(timer); timer = null; } };
}
