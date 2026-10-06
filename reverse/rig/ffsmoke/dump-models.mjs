// Read-only inspector: dumps freeflow catalog ids + api flavor from src/models.ts.
import { writeFileSync } from 'node:fs';
const mod = await import('file:///D:/github_repo/pi-freeflow/src/models.ts');
const { ALL_MODELS, MODEL_MAP } = mod;
const rows = ALL_MODELS.map((m) => {
  const def = MODEL_MAP.get(m.id);
  return { id: m.id, api: def ? (def.api ?? null) : '__MISSING_DEF__' };
});
writeFileSync('C:/tmp/ffsmoke/catalog.json', JSON.stringify(rows, null, 1));
console.log('models', rows.length, 'mapSize', MODEL_MAP.size);
const tally = {};
for (const r of rows) { const k = r.api === null ? '(default->chat)' : r.api; tally[k] = (tally[k] || 0) + 1; }
console.log('flavors', JSON.stringify(tally));
