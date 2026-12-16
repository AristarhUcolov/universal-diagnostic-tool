import { api } from '../api.js';
import { t, tr } from '../i18n.js';
import { el, icon } from '../ui.js';
import { store, currentECU } from '../app.js';

let hintsCache = null;

// repairHints loads the repair advice once: id -> hint.
export async function repairHints() {
  if (!hintsCache) {
    const r = await api.get('/api/repair');
    hintsCache = Object.fromEntries((r.hints || []).map(h => [h.id, h]));
  }
  return hintsCache;
}

// sevBadge shows how urgent a fault is, with an icon so that it does
// not rely on colour alone.
export function sevBadge(sev) {
  const cls = { stop: '.bad', soon: '.warn', info: '.info' }[sev] || '';
  const icon = { stop: '⚠', soon: '!', info: 'i' }[sev] || '';
  return el('span.badge' + cls, icon + ' ' + t('sev.' + sev));
}

// hintCard is the "what to check" advice for a trouble code.
export function hintCard(h) {
  return el('div.hint-card',
    el('div.hint-title', el('b', tr(h.title)), sevBadge(h.severity)),
    el('p', tr(h.what)),
    el('p.secondary.small', el('b', t('hint.symptoms') + ': '), tr(h.symptoms)),
    el('div.hint-cols',
      el('div', el('h4', t('hint.causes')), el('ul', (h.causes || []).map(c => el('li', tr(c))))),
      el('div', el('h4', t('hint.checks')), el('ol', (h.checks || []).map(c => el('li', tr(c)))))),
    el('p.muted.small', t('hint.note')));
}

// ecuName names a control unit: what it usually is, when only its
// address tells (found by the system scan), and what it calls itself.
export function ecuName(e) {
  if (!e) return '';
  return e.desc.role ? tr(e.desc.role) + ' — ' + e.desc.name : e.desc.name;
}

// findingsCard shows what several trouble codes point to together; inline
// makes it a section of the card it is put in.
export function findingsCard(findings, inline = false) {
  if (!findings || !findings.length) return null;
  return el(inline ? 'div.findings.inline' : 'div.card.findings',
    el('h2', icon('sparkle'), ' ', t('find.title')),
    el('p.muted.small', t('find.lead')),
    findings.map(f => el('div.finding',
      el('div.hint-title', el('b', tr(f.title)), el('span.mono.small.muted', (f.codes || []).join(', '))),
      el('p', tr(f.text)),
      f.checks && f.checks.length ? el('ol', f.checks.map(c => el('li', tr(c)))) : null)));
}

// ecuSelect shows a selector when the session has several control units.
export function ecuSelect(onChange) {
  const ecus = store.status.ecus || [];
  if (ecus.length < 2) return null;
  return el('label.field', t('dash.unit'),
    el('select', {
      onchange: e => { store.ecu = e.target.value; onChange(); },
    }, ecus.map(e => el('option', { value: e.id, selected: (currentECU() || {}).id === e.id }, ecuName(e)))));
}

export function ecuPath(suffix) {
  const e = currentECU();
  return `/api/ecu/${e ? e.id : 'e1'}/${suffix}`;
}

// groupName translates a parameter group id such as "fuel".
export function groupName(g) {
  const key = 'group.' + g;
  const s = t(key);
  return s === key ? g : s;
}

export function hasCap(cap) {
  const e = currentECU();
  return !!(e && (e.desc.capabilities || []).includes(cap));
}

// keyParams picks the parameters shown as tiles on the overview.
export function keyParams(params) {
  const byOBD = {};
  for (const p of params) if (p.obd && !byOBD[p.obd] && p.kind === 'num') byOBD[p.obd] = p;
  const order = ['0C', '05', '0D', '42', '11', '0E', '10', '14', '5E', '0F'];
  let out = order.map(o => byOBD[o]).filter(Boolean);
  // Trucks: the same quantities on J1939 (SPN) and J1708/J1587 (PID).
  for (const prefix of ['j1939.spn', 'j1587.pid']) {
    if (out.length) break;
    out = [190, 110, 84, 168, 100, 183, 96, 247].map(n => params.find(p => p.id === prefix + n)).filter(Boolean);
  }
  if (!out.length) out = params.filter(p => p.kind === 'num').slice(0, 8);
  return out.slice(0, 8);
}

// supply remembers, per value, whether the vehicle has a 12 V or a 24 V
// system. Trucks, buses and machinery have either, so the first
// plausible reading decides and the choice then stays: a 12 V system
// whose regulator fails must keep warning, not turn into a 24 V one.
const supply = {};

// forgetSupply is called when a new vehicle is connected.
export function forgetSupply() {
  for (const k of Object.keys(supply)) delete supply[k];
}

function supplySystem(p, v) {
  if (!supply[p.id] && typeof v === 'number' && isFinite(v)) {
    if (v > 18 && v < 36) supply[p.id] = 24;
    else if (v > 6 && v < 16) supply[p.id] = 12;
  }
  return supply[p.id] || 12;
}

// kind is what the user diagnoses (chosen on the connection page).
function kind() { return (store.settings && store.settings.vehicleKind) || 'car'; }

// limits returns warning thresholds for well-known quantities. v, the
// current value, tells a 12 V system from a 24 V one.
export function limitsFor(p, v) {
  const name = tr(p.name).toLowerCase();
  // Liquid-cooled motorcycles run hotter before the fan starts.
  if (p.obd === '05' || p.id === 'j1939.spn110' || p.id === 'j1587.pid110' || (p.unit === '°C' && /coolant|охлажд/.test(name))) return kind() === 'moto' ? { warn: 112, bad: 120 } : { warn: 105, bad: 115 };
  // Supply voltage only: a sensor's voltage (oxygen sensor, 0–1 V) has
  // nothing to do with the battery's limits.
  if (p.obd === '42' || p.id === 'j1939.spn168' || p.id === 'j1587.pid168' || (p.unit === 'V' && /battery|supply|бортсет|бортов|аккумул|питани/.test(name))) {
    if (v === undefined && store.live[p.id] && store.live[p.id].ok) v = store.live[p.id].v;
    return supplySystem(p, v) === 24 ? { warnBelow: 24, badBelow: 23, warn: 29.5, bad: 30.5 } : { warnBelow: 12.0, badBelow: 11.5, warn: 14.8, bad: 15.2 };
  }
  // Heavy diesels (J1939, J1587) are governed near 2100–2500 rpm.
  if (p.id === 'j1939.spn190' || p.id === 'j1587.pid190') return { warn: 2700, bad: 3100 };
  // Motorcycles are governed anywhere from 6000 to 16000 rpm: no common
  // limit fits them all.
  if (p.obd === '0C') return kind() === 'moto' ? {} : { warn: 5500, bad: 6500 };
  return {};
}
