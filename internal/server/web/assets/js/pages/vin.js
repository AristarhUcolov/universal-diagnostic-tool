import { api } from '../api.js';
import { t, tr, fill } from '../i18n.js';
import { el, clear, icon, errText, button, copyText } from '../ui.js';

// The parts of a VIN, by position (1-based, inclusive).
const segments = [
  { from: 1, to: 3, key: 'vin.segWmi', cls: 'wmi' },
  { from: 4, to: 8, key: 'vin.segVds', cls: 'vds' },
  { from: 9, to: 9, key: 'vin.segCheck', cls: 'chk' },
  { from: 10, to: 10, key: 'vin.segYear', cls: 'year' },
  { from: 11, to: 11, key: 'vin.segPlant', cls: 'plant' },
  { from: 12, to: 17, key: 'vin.segSerial', cls: 'serial' },
];

export function kindName(k) {
  const key = 'vin.kind.' + k;
  return t(key) === key ? k : t(key);
}

// vinCard decodes a VIN offline: manufacturer, country, model year and
// the check digit, with the number split into its parts.
export function vinCard(initial) {
  const out = el('div');
  const inp = el('input.mono', { type: 'search', placeholder: t('vin.placeholder'), size: 24, maxLength: 40, value: initial || '', spellcheck: 'false', autocomplete: 'off' });
  const go = button('search', t('vin.decode'), null, 'primary');
  const run = async () => {
    const v = inp.value.trim();
    clear(out);
    if (!v) return;
    try {
      paint(await api.get('/api/vin?v=' + encodeURIComponent(v)));
    } catch (e) {
      out.append(el('p.status-line.bad', errText(e)));
    }
  };
  go.onclick = run;
  inp.onkeydown = e => { if (e.key === 'Enter') run(); };

  function paint(r) {
    const chars = el('div.vin-chars', [...r.vin].map((c, i) => {
      const seg = segments.find(s => i + 1 >= s.from && i + 1 <= s.to);
      const bad = !/[0-9A-HJ-NPR-Z]/.test(c);
      return el('span.vin-char.' + (seg ? seg.cls : 'extra') + (bad ? '.bad' : ''), { title: (i + 1) + (seg ? ' · ' + t(seg.key) : '') }, c);
    }));
    const legend = el('div.vin-legend', segments.map(s => el('span.vin-key.' + s.cls, t(s.key))));
    let year = '';
    if (r.modelYear) {
      year = String(r.modelYear);
      if (!r.yearSure) {
        const other = (r.years || []).filter(y => y !== r.modelYear);
        year += ' · ' + (other.length ? fill(t('vin.yearOther'), { y: other.join(', ') }) : t('vin.yearNotMandatory'));
      }
    }
    let check = '';
    if (r.check === 'valid') check = el('span.status-line.good', icon('check-circle', 'sm'), t('vin.checkValid'));
    else if (r.check === 'invalid') check = el('span.status-line' + (r.checkRequired ? '.bad' : '.warn'), icon('alert', 'sm'), fill(t('vin.checkInvalid'), { c: r.checkExpected }), r.checkRequired ? '' : ' · ' + t('vin.checkOptional'));
    else if (r.valid) check = el('span.muted', t('vin.checkUnused'));
    const maker = r.manufacturer ? r.manufacturer : t('vin.unknownMaker');
    const rows = [
      [t('vin.maker'), [maker, r.kind ? el('span.badge', { style: { marginLeft: '8px' } }, kindName(r.kind)) : null]],
      r.smallMaker ? [t('vin.small'), r.makerCode || ''] : null,
      [t('vin.region'), tr(r.region)],
      [t('vin.country'), tr(r.country)],
      year ? [t('vin.year'), year] : null,
      check ? [t('vin.check'), check] : null,
      r.plant ? [t('vin.plant'), r.plant] : null,
      r.serial ? [t('vin.serial'), el('span.mono', r.serial)] : null,
    ].filter(Boolean).filter(([, v]) => v !== '' && v !== undefined);
    clear(out).append(
      el('p', r.valid ? el('span.status-line.good', icon('check-circle'), t('vin.valid')) : el('span.status-line.bad', icon('alert'), t('vin.invalid'))),
      chars, legend,
      (r.problems || []).length ? el('div.warnbox', (r.problems || []).map(p => el('div', tr(p)))) : null,
      el('div.kv', rows.map(([k, v]) => [el('div', k), el('div', v)])),
      el('div.row', { style: { marginTop: '10px' } },
        el('button.small', { type: 'button', onclick: () => copyText(rows.map(([k, v]) => k + ': ' + (typeof v === 'string' ? v : (v.textContent || ''))).join('\n')) }, icon('copy'), t('common.copy'))),
      el('p.muted.small', t('vin.note')));
  }

  if (initial) setTimeout(run, 0);
  return el('div#vin-card.card', el('h2', t('vin.title')), el('p.secondary', t('vin.lead')),
    el('div.row', icon('car'), inp, go), out);
}
