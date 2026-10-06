// Live smoke of every freeflow catalog model through the local daemon.
// One request per model, bodies <= 4 output tokens for chat, 90s timeout, 10min wall clock.
// Read-only: no repo writes, no daemon lifecycle, no credential files touched.
import { writeFileSync } from 'node:fs';

const BASE = 'http://127.0.0.1:28180';
const PER_REQ_TIMEOUT_MS = 90_000;
const WALL_CLOCK_MS = 10 * 60_000;
const started = Date.now();

// ---- 1. model list from source of truth (pure data module, no I/O) ----
const mod = await import('file:///D:/github_repo/pi-freeflow/src/models.ts');
const catalog = mod.ALL_MODELS.map((m) => {
  const def = mod.MODEL_MAP.get(m.id);
  return { id: m.id, api: (def && def.api) || null };
});
const catalogIds = catalog.map((c) => c.id);

// ---- 2. model list from the running daemon ----
let liveIds = [];
let listErr = null;
try {
  const res = await fetch(`${BASE}/v1/models`, { signal: AbortSignal.timeout(PER_REQ_TIMEOUT_MS) });
  const json = await res.json();
  liveIds = (json.data || []).map((m) => m.id);
} catch (e) {
  listErr = String((e && e.message) || e);
}

// ---- 3. cross-check: ids present in exactly one of the two sets ----
const onlyCatalog = catalogIds.filter((id) => !liveIds.includes(id));
const onlyLive = liveIds.filter((id) => !catalogIds.includes(id));

// ---- 4. wire path per flavor ----
const pathFor = (api) =>
  api === 'openai-responses'
    ? '/v1/responses'
    : api === 'anthropic-messages'
      ? '/v1/messages'
      : '/v1/chat/completions';

const bodyFor = (api, id) => {
  const p = pathFor(api);
  if (p === '/v1/responses') {
    return { model: id, input: [{ role: 'user', content: [{ type: 'input_text', text: 'hi' }] }], max_output_tokens: 16 };
  }
  if (p === '/v1/messages') {
    return { model: id, max_tokens: 16, messages: [{ role: 'user', content: [{ type: 'text', text: 'hi' }] }] };
  }
  return { model: id, messages: [{ role: 'user', content: 'hi' }], max_tokens: 4 };
};

// ---- 5. assistant-text extraction per flavor ----
const flat = (v) => {
  if (typeof v === 'string') return v;
  if (Array.isArray(v)) return v.map(flat).join('');
  if (v && typeof v === 'object') {
    for (const k of ['text', 'content', 'output_text']) {
      if (typeof v[k] === 'string') return v[k];
      if (v[k] != null && typeof v[k] === 'object') {
        const inner = flat(v[k]);
        if (inner) return inner;
      }
    }
  }
  return '';
};

function assistantText(path, json) {
  if (!json || typeof json !== 'object') return '';
  if (path === '/v1/chat/completions') {
    const c = json.choices && json.choices[0];
    return c ? flat(c.message ? c.message.content : c.text) : '';
  }
  if (path === '/v1/responses') {
    if (typeof json.output_text === 'string' && json.output_text) return json.output_text;
    const out = Array.isArray(json.output) ? json.output : [];
    return out.map((o) => flat(o.content)).join('');
  }
  const content = Array.isArray(json.content) ? json.content : [];
  return content.map((c) => flat(c.text != null ? c.text : c)).join('');
}

function errorSignal(json, raw) {
  if (json && typeof json === 'object') {
    if (json.error) {
      const e = json.error;
      const bits = [e.type, e.code, e.message || e.error].filter(Boolean).map(String);
      if (bits.length) return bits.join(': ');
      if (typeof e === 'string') return e;
    }
    if (json.message || json.code || json.type) {
      return [json.type, json.code, json.message].filter(Boolean).map(String).join(': ');
    }
  }
  return String(raw || '').replace(/\s+/g, ' ').trim();
}

// ---- 6. sequential sweep ----
const order = [...catalog];
for (const id of onlyLive) order.push({ id, api: null });

const rows = [];
for (const { id, api } of order) {
  const path = pathFor(api);
  const row = { id, api: api || '(default)', path, status: null, text: '', signal: '', ms: null, skipped: false };

  if (Date.now() - started > WALL_CLOCK_MS) {
    row.skipped = true;
    rows.push(row);
    continue;
  }

  const t0 = Date.now();
  try {
    const res = await fetch(`${BASE}${path}`, {
      method: 'POST',
      headers: { 'content-type': 'application/json' },
      body: JSON.stringify(bodyFor(api, id)),
      signal: AbortSignal.timeout(PER_REQ_TIMEOUT_MS),
    });
    row.status = res.status;
    const raw = await res.text();
    let json = null;
    try { json = JSON.parse(raw); } catch { /* keep raw */ }
    row.text = assistantText(path, json).trim();
    if (!row.text) row.signal = errorSignal(json, raw).slice(0, 200);
    row.ms = Date.now() - t0;
  } catch (e) {
    row.ms = Date.now() - t0;
    row.status = e && e.name === 'TimeoutError' ? 'timeout' : 'network-error';
    row.signal = String((e && e.message) || e).slice(0, 200);
  }
  rows.push(row);
}

// ---- 7. report ----
const ok = (r) => !r.skipped && typeof r.status === 'number' && r.status >= 200 && r.status < 300 && r.text !== '';
const okCount = rows.filter(ok).length;
const failed = rows.filter((r) => !ok(r));

const esc = (s) => String(s).replace(/\|/g, '\\|').replace(/\n/g, ' ');
console.log('SMOKE TABLE (id | path | status | first signal | latency ms)');
console.log('---');
for (const r of rows) {
  const st = r.skipped ? 'SKIPPED' : String(r.status);
  const sig = r.text ? r.text.slice(0, 80) : (r.signal || '<empty>');
  const ms = r.ms == null ? '-' : String(r.ms);
  console.log(`${esc(r.id)} | ${r.path} | ${st} | ${esc(sig)} | ${ms}`);
}
console.log('---');
console.log(`TOTAL ${rows.length} | OK ${okCount} | FAILED ${failed.length}${rows.some((r) => r.skipped) ? ` | SKIPPED ${rows.filter((r) => r.skipped).length}` : ''}`);
console.log(`cross-check: catalog-only [${onlyCatalog.join(', ') || 'none'}] | live-only [${onlyLive.join(', ') || 'none'}]` +
  (listErr ? ` | /v1/models error: ${listErr}` : ''));
console.log('---');
console.log('FAILURES (raw upstream text, <=200 chars):');
if (!failed.length) console.log('(none)');
for (const r of failed) {
  const label = r.skipped ? 'skipped' : `${r.status} ${r.ms}ms`;
  const detail = r.signal || (r.status && r.status >= 200 ? '<2xx with empty assistant text>' : '<no body>');
  console.log(`- ${r.id} [${r.path}] ${label} :: ${esc(detail).slice(0, 200)}`);
}
console.log('---');
console.log(`script: C:/tmp/ffsmoke/smoke.mjs (delete after use; results also at C:/tmp/ffsmoke/results.json)`);

writeFileSync('C:/tmp/ffsmoke/results.json', JSON.stringify({ startedAt: new Date(started).toISOString(), wallClockMs: Date.now() - started, onlyCatalog, onlyLive, rows }, null, 1));
