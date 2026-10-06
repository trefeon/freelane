// Post-processor: reads results.json from the completed sweep and prints the final
// table + summary. No network calls (the one-request-per-model budget is already spent).
import { readFileSync } from 'node:fs';

const r = JSON.parse(readFileSync('C:/tmp/ffsmoke/results.json', 'utf8'));
const kind = (x) => {
  if (x.skipped) return 'SKIPPED';
  if (typeof x.status === 'number' && x.status >= 200 && x.status < 300) return x.text ? 'OK' : 'OK-NO-TEXT';
  return 'ERROR';
};
const esc = (s) => String(s == null ? '' : s).replace(/\|/g, '\\|').replace(/\s+/g, ' ').trim();

console.log('| id | wire path | HTTP | first useful signal (~80) | latency ms | class |');
console.log('|---|---|---|---|---|---|');
for (const x of r.rows) {
  const st = x.skipped ? 'SKIPPED' : String(x.status);
  const sig = x.text ? x.text.slice(0, 80) : (x.signal || '<empty body>').slice(0, 80);
  console.log(`| ${esc(x.id)} | ${x.path} | ${st} | ${esc(sig)} | ${x.ms == null ? '-' : x.ms} | ${kind(x)} |`);
}

const k = {};
for (const x of r.rows) k[kind(x)] = (k[kind(x)] || 0) + 1;
console.log('');
console.log('SUMMARY', JSON.stringify(k), `total=${r.rows.length}`, `wallClock=${r.wallClockMs}ms`);
console.log('cross-check: catalog-only', JSON.stringify(r.onlyCatalog), '| live-only', JSON.stringify(r.onlyLive));

const bad = r.rows.filter((x) => kind(x) !== 'OK');
console.log('');
console.log('NON-OK DETAIL (raw upstream body, first 200 chars; OK-NO-TEXT = 2xx whose assistant text was empty):');
for (const x of bad) {
  const label = x.skipped ? 'skipped' : `${x.status} in ${x.ms}ms`;
  console.log(`- ${x.id} [${x.path}] ${label} :: ${esc(x.text ? x.text.slice(0, 200) : x.signal).slice(0, 200) || '<no body>'}`);
}
