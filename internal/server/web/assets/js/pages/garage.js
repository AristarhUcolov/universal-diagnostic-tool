import { api } from '../api.js';
import { t, tr, lang, fill, count } from '../i18n.js';
import { el, clear, busy, pageHeader, errText, icon, button, toast, confirmBox, showDialog, emptyState } from '../ui.js';
import { store, subscribe } from '../app.js';

// The garage: the history of the vehicles diagnosed. For every connection
// it shows the codes each control unit had, whether they were cleared and
// which came back, and what changed since the visit before. The history
// stays on this computer (garage.json in the data folder).

const when = d => new Date(d).toLocaleString(lang(), { dateStyle: 'medium', timeStyle: 'short' });
const time = d => new Date(d).toLocaleTimeString(lang(), { timeStyle: 'short' });
const set = d => !!d && !String(d).startsWith('0001-');

// The vehicle whose history is open stays open when the page is drawn again.
let openID = null;

export function render(view) {
  const box = el('div');
  const refresh = button('refresh', t('common.refresh'), null);
  refresh.onclick = () => busy(refresh, load);
  view.append(pageHeader(t('garage.title'), t('garage.lead'), refresh), box);
  let started = store.status.started;

  async function load() {
    let g;
    try {
      g = await api.get('/api/garage');
    } catch (e) {
      clear(box).append(el('p.status-line.bad', errText(e)));
      return;
    }
    clear(box);
    if (!g.enabled) {
      box.append(el('div.card.row', icon('info'), el('span.grow', t('garage.off')),
        button('settings', t('nav.settings'), () => { location.hash = '#/settings'; }, 'small')));
    }
    if (!g.vehicles.length) {
      box.append(emptyState('car', t('garage.empty'), t('garage.emptyText')));
      return;
    }
    box.append(el('div.garage-list', g.vehicles.map(v => vehicleCard(v, v.id === g.current))),
      el('p.muted.small', t('garage.note')));
  }

  function vehicleCard(v, current) {
    const history = el('div.garage-history');
    const toggle = button('journal', t('garage.history'), null, 'small');
    const card = el('div.card.garage-car' + (current ? '.current' : ''),
      el('div.garage-head',
        icon('car', 'lg'),
        el('div.grow',
          el('div.garage-title', el('b', v.name || tr(v.title) || v.id), current ? el('span.badge.good', t('garage.current')) : null),
          v.name && tr(v.title) ? el('div.secondary.small', tr(v.title)) : null,
          v.vin ? el('div.mono.small', 'VIN ' + v.vin) : el('div.muted.small', t('garage.noVin'))),
        el('div.garage-meta.small',
          el('div', fill(t('garage.last'), { d: when(v.last) })),
          el('div.muted', count(v.visits, 'garage.visitsN')),
          v.codes.length
            ? el('div.status-line.bad', icon('alert'), v.codes.slice(0, 6).join(', ') + (v.codes.length > 6 ? ', …' : ''), v.cleared ? el('span.muted', ' · ' + t('garage.clearedShort')) : null)
            : el('div.status-line.good', icon('check-circle'), t('garage.noCodes')))),
      el('div.row.garage-actions', toggle,
        button('settings', t('garage.rename'), () => rename(v), 'small ghost'),
        button('trash', t('garage.delete'), () => remove(v), 'small ghost')),
      history);
    toggle.onclick = () => busy(toggle, async () => {
      if (openID === v.id) { openID = null; clear(history); return; }
      openID = v.id;
      await showHistory(v.id, history);
    });
    if (openID === v.id) showHistory(v.id, history);
    return card;
  }

  async function showHistory(id, into) {
    clear(into).append(el('p.muted', '…'));
    let v;
    try {
      v = await api.get('/api/garage/' + encodeURIComponent(id));
    } catch (e) {
      clear(into).append(el('p.status-line.bad', errText(e)));
      return;
    }
    clear(into);
    if (!v.visits.length) { into.append(el('p.muted', t('garage.noVisits'))); return; }
    // Visits come latest first; each is compared with the one before it.
    v.visits.forEach((visit, i) => into.append(visitBlock(visit, v.visits[i + 1])));
  }

  function visitBlock(visit, before) {
    const units = (visit.units || []).map(u => {
      // A unit is the same on every visit by its key; ids follow the
      // order the units were found in.
      const prev = before && (before.units || []).find(x => (u.key ? x.key === u.key : x.id === u.id));
      const had = new Set(prev ? codesOf(prev).map(c => c.code) : []);
      const found = u.found || [];
      // Gone are the codes the unit had at the end of the visit before and
      // did not show when read this time; the clearing in this visit is
      // told by its own badge. A unit cleared without a reading first
      // tells nothing about that.
      const seen = new Set(found.map(c => c.code));
      const gone = prev && (found.length || !set(u.cleared)) ? [...had].filter(c => !seen.has(c)) : [];
      return el('div.garage-unit',
        el('div.garage-unit-name', el('b', u.role && tr(u.role) ? tr(u.role) + ' — ' + u.name : u.name)),
        el('div.garage-codes',
          found.length ? found.map(c => chip(c, prev && !had.has(c.code))) : el('span.status-line.good', icon('check-circle'), t('garage.noCodes')),
          set(u.cleared) ? el('span.badge.info', fill(t('garage.cleared'), { t: time(u.cleared) })) : null,
          set(u.cleared) && u.rechecked && (u.after || []).length ? el('span.small', ' ' + t('garage.cameBack') + ' ', (u.after || []).map(c => chip(c, false))) : null,
          set(u.cleared) && u.rechecked && !(u.after || []).length ? el('span.small.muted', ' ' + t('garage.stayedAway')) : null),
        gone.length ? el('div.small.secondary', fill(t('garage.gone'), { codes: gone.join(', ') })) : null);
    });
    return el('div.garage-visit',
      el('div.garage-visit-head', el('b', when(visit.start)), visit.adapter ? el('span.muted.small', ' · ' + visit.adapter) : null),
      units.length ? units : el('p.muted.small', t('garage.noUnits')));
  }

  // codesOf are the codes a unit showed at the end of the visit: those
  // that came back after a clearing (when it was read again), or those
  // found.
  function codesOf(u) {
    return set(u.cleared) && u.rechecked ? (u.after || []) : (u.found || []);
  }

  function chip(c, isNew) {
    return el('span.code-chip' + (isNew ? '.new' : ''), { title: tr(c.desc) || '' }, c.code, isNew ? el('span.chip-new', t('garage.new')) : null);
  }

  async function rename(v) {
    const inp = el('input', { type: 'text', value: v.name || '', maxLength: 80, placeholder: tr(v.title) || '' });
    const ok = await showDialog({
      title: t('garage.rename'),
      body: el('div', el('p.secondary.small', t('garage.renameHint')), inp),
      actions: [{ label: t('common.cancel'), value: false }, { label: t('common.save'), kind: 'primary', value: true }],
    });
    if (!ok) return;
    try {
      await api.patch('/api/garage/' + encodeURIComponent(v.id), { name: inp.value });
      await load();
    } catch (e) {
      toast(errText(e), 'bad');
    }
  }

  async function remove(v) {
    if (!await confirmBox(t('garage.delete'), fill(t('garage.deleteConfirm'), { name: v.name || tr(v.title) || v.id }), t('garage.delete'), true)) return;
    try {
      await api.del('/api/garage/' + encodeURIComponent(v.id));
      if (openID === v.id) openID = null;
      toast(t('garage.deleted'), 'good');
      await load();
    } catch (e) {
      toast(errText(e), 'bad');
    }
  }

  // A new connection: its vehicle may be new to the garage.
  const unsub = subscribe('status', () => {
    if (store.status.started !== started) { started = store.status.started; load(); }
  });
  load();
  return () => unsub();
}
