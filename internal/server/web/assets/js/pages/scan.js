import { api, token } from '../api.js';
import { t, tr, lang, fill, count } from '../i18n.js';
import { el, clear, busy, pageHeader, errText, icon, button, toast } from '../ui.js';
import { store, subscribe } from '../app.js';
import { findingsCard } from './common.js';
import { rememberCodes } from './dashboard.js';

// The system scan page: every control unit of the connection with its
// trouble codes at a glance, and the search on the CAN bus for the units
// a connection does not find by itself (ABS, airbag, instruments).

// Codes read here stay for the connection they belong to: the key holds
// the start of the connection.
const results = {};
let lastScan = null; // {started, units}: the answer of the last search
let lastFindings = null; // {started, list}: what the codes of all units point to
const keyOf = id => (store.status.started || '') + '|' + id;
// repaint draws the page on screen: a scan adds control units, and the
// page is built anew while the scan and the reading go on.
let repaint = () => {};

export function render(view) {
  const progress = el('div');
  const tableBox = el('div');
  const foundBox = el('div');
  const findingsBox = el('div');
  const canScan = () => !!store.status.canBus && !['monitor', 'j1939'].includes((store.status.config || {}).profile);

  const scanBtn = button('scan', t('scan.find'), null, 'primary');
  scanBtn.onclick = () => busy(scanBtn, scan);
  const readBtn = button('refresh', t('scan.readAll'), null);
  readBtn.onclick = () => busy(readBtn, () => readAll(store.status.ecus || []));
  const report = button('printer', t('dtc.report'), () => window.open(`/api/report?lang=${lang()}&t=${encodeURIComponent(token)}`, '_blank'), 'small');
  view.append(pageHeader(t('scan.title'), t('scan.lead'), scanBtn, readBtn, report), progress, tableBox, findingsBox, foundBox);

  async function scan() {
    try {
      const r = await api.post('/api/scan');
      lastScan = { started: store.status.started, units: r.units || [] };
      const added = lastScan.units.filter(u => u.new).length;
      toast(added ? count(added, 'scan.addedN') : t('scan.none'), added ? 'good' : '');
      // The new units come with the next status; read the codes of all.
      const st = await api.get('/api/status');
      await readAll(st.ecus || []);
    } catch (e) {
      toast(errText(e), 'bad');
    }
    repaint();
  }

  async function readAll(ecus) {
    const started = store.status.started;
    for (const e of ecus) {
      if (store.status.started !== started) return; // another connection
      results[keyOf(e.id)] = { reading: true };
      repaint();
      try {
        const r = await api.get(`/api/ecu/${e.id}/dtc`);
        results[keyOf(e.id)] = { codes: r.codes || [] };
        rememberCodes(e.id, r.codes || []);
      } catch (err) {
        results[keyOf(e.id)] = { error: errText(err) };
      }
      repaint();
    }
    await analyze(started);
    repaint();
  }

  // analyze asks what the codes of all units point to together: a weak
  // battery or a broken network shows up as codes in many units.
  async function analyze(started) {
    const all = new Set();
    for (const e of store.status.ecus || []) {
      const r = results[keyOf(e.id)];
      if (r && r.codes) r.codes.forEach(d => all.add(d.code));
    }
    let list = [];
    if (all.size) {
      try {
        list = (await api.get('/api/analyze?codes=' + encodeURIComponent([...all].join(',')))).findings || [];
      } catch (e) { /* the analysis is optional */ }
    }
    if (store.status.started === started) lastFindings = { started, list };
  }

  function codesCell(e) {
    const r = results[keyOf(e.id)];
    if (!r) return el('span.muted', '—');
    if (r.reading) return el('span.muted', t('dash.reading'));
    if (r.error) return el('span.status-line.bad', icon('alert'), r.error);
    if (!r.codes.length) return el('span.status-line.good', icon('check-circle'), t('dtc.none'));
    const shown = r.codes.slice(0, 4).map(d => d.code).join(', ') + (r.codes.length > 4 ? ', …' : '');
    return el('span.status-line.bad', icon('alert'), count(r.codes.length, 'scan.codesN'), el('span.mono.small', ' ' + shown));
  }

  function paintTable() {
    const ecus = store.status.ecus || [];
    let units = 0, withCodes = 0, codes = 0;
    for (const e of ecus) {
      const r = results[keyOf(e.id)];
      if (r && r.codes) { units++; codes += r.codes.length; if (r.codes.length) withCodes++; }
    }
    clear(tableBox).append(el('div.card',
      el('div.row', el('h2', { style: { margin: 0 } }, t('scan.units')), el('span.grow'),
        units ? el('span.badge' + (codes ? '.bad' : '.good'), fill(t('scan.summary'), { units: count(units, 'scan.unitsN'), codes: count(codes, 'scan.codesN'), bad: withCodes })) : null),
      el('div.table-wrap', el('table.scan-table',
        el('thead', el('tr', el('th', t('scan.unit')), el('th', t('common.protocol')), el('th', t('common.address')), el('th', t('scan.codes')), el('th', ''))),
        el('tbody', ecus.map(e => el('tr',
          el('td', el('b', e.desc.role ? tr(e.desc.role) : e.desc.name), e.desc.role ? el('div.muted.small', e.desc.name) : null),
          el('td.small', e.desc.protocol),
          el('td.mono', e.desc.address && e.desc.address !== '-' ? e.desc.address : ''),
          el('td', codesCell(e)),
          el('td', button('arrow', t('scan.open'), () => { store.ecu = e.id; location.hash = '#/dtc'; }, 'small')))))))));
  }

  function paintFindings() {
    clear(findingsBox);
    if (lastFindings && lastFindings.started === store.status.started) findingsBox.append(findingsCard(lastFindings.list));
  }

  function paintFound() {
    clear(foundBox);
    if (!canScan()) {
      foundBox.append(el('p.muted.small', t('scan.noCAN')));
      return;
    }
    if (!lastScan || lastScan.started !== store.status.started) {
      foundBox.append(el('p.muted.small', t('scan.note')));
      return;
    }
    const silent = lastScan.units.filter(u => !u.proto);
    foundBox.append(el('div.card',
      el('h2', t('scan.result')),
      el('ul', lastScan.units.map(u => el('li',
        el('span.mono', u.tx + ' / ' + u.rx), ' — ',
        u.name || (u.usual ? tr(u.usual) : ''),
        u.name && u.usual ? el('span.muted', ' · ' + tr(u.usual)) : null,
        el('span.muted.small', ' · ' + (u.proto === 'known' ? t('scan.known') : u.proto ? (u.new ? t('scan.new') : u.proto.toUpperCase()) : t('scan.noCodes')))))),
      silent.length ? el('p.muted.small', t('scan.silentHint')) : null,
      el('p.muted.small', t('scan.note'))));
  }

  function paintProgress() {
    const s = store.status.scan;
    clear(progress);
    if (!s || !s.total) return;
    progress.append(el('div.card.scan-progress',
      el('div.row', icon('scan'), fill(t('scan.progress'), { done: s.done, total: s.total })),
      el('progress', { max: s.total, value: s.done })));
  }

  function paint() {
    scanBtn.hidden = !canScan();
    scanBtn.disabled = !!(store.status.scan && store.status.scan.total);
    paintProgress();
    paintTable();
    paintFindings();
    paintFound();
  }

  repaint = paint;
  const unsub = subscribe('status', paint);
  paint();
  return () => { unsub(); if (repaint === paint) repaint = () => {}; };
}
