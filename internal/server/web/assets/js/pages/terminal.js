import { api } from '../api.js';
import { t, tr } from '../i18n.js';
import { el, clear, busy } from '../ui.js';
import { currentECU } from '../app.js';
import { ecuSelect, ecuPath } from './common.js';

const history = [];

// Quick requests per protocol, with what they do in both languages.
const q = (req, en, ru) => [req, { en, ru }];
const quick = {
  kwp: [q('1A 80', 'ECU identification', 'идентификация блока'), q('21 01', 'data record 01', 'запись данных 01'),
    q('18 00 FF 00', 'read DTC', 'чтение ошибок'), q('3E 01', 'tester present', 'тестер на связи'), q('10 81', 'default session', 'обычный сеанс')],
  uds: [q('22 F1 90', 'VIN', 'VIN'), q('22 F1 87', 'part number', 'номер детали'), q('19 02 FF', 'read DTC', 'чтение ошибок'),
    q('10 03', 'extended session', 'расширенный сеанс'), q('3E 00', 'tester present', 'тестер на связи')],
  obd: [q('01 00', 'supported PIDs', 'поддерживаемые PID'), q('01 0C', 'engine speed', 'обороты двигателя'), q('03', 'stored DTC', 'сохранённые ошибки'),
    q('09 02', 'VIN', 'VIN'), q('01 01', 'monitor status', 'состояние мониторов')],
  legacy: [q('01', 'version', 'версия'), q('61 1A 29', 'coolant + rpm', 'температура ОЖ + обороты'), q('02', 'faults', 'ошибки'),
    q('51', 'program passport', 'паспорт программы')],
  kw1281: [q('29 01', 'group 1', 'группа 1'), q('29 02', 'group 2', 'группа 2'), q('07', 'read faults', 'чтение ошибок'), q('09', 'ACK', 'подтверждение')],
  j1939: [q('00 FE CA', 'DM1 (PGN 65226)', 'DM1 (PGN 65226)'), q('00 FE EC', 'VIN (PGN 65260)', 'VIN (PGN 65260)'),
    q('00 FE E5', 'engine hours', 'моточасы'), q('00 FE EB', 'component id', 'идентификация узла')],
  // J1587: a parameter number, optionally followed by a unit (MID).
  j1587: [q('C2', 'trouble codes (PID 194)', 'коды неисправностей (PID 194)'), q('C2 80', 'engine codes (MID 128)', 'коды двигателя (MID 128)'),
    q('ED', 'VIN (PID 237)', 'VIN (PID 237)'), q('F3', 'component id (PID 243)', 'идентификация узла (PID 243)'),
    q('EA', 'software (PID 234)', 'ПО (PID 234)'), q('F7 80', 'engine hours (PID 247)', 'моточасы (PID 247)')],
  // Honda motorcycles: the payload of a request, without type, length and checksum.
  honda: [q('71 00', 'table 00 (identification)', 'таблица 00 (идентификация)'), q('71 11', 'table 11 (engine values)', 'таблица 11 (параметры двигателя)'),
    q('71 10', 'table 10 (engine values)', 'таблица 10 (параметры двигателя)'), q('71 D1', 'table D1 (switches)', 'таблица D1 (выключатели)'),
    q('74 01', 'faults now, page 1', 'текущие ошибки, страница 1'), q('73 01', 'stored faults, page 1', 'сохранённые ошибки, страница 1')],
};

function kindOf(desc) {
  const p = (desc.protocol || '').toLowerCase();
  if (desc.id === 'obd') return 'obd';
  if (desc.id === 'j1939') return 'j1939';
  if (desc.id === 'j1587') return 'j1587';
  if (desc.id === 'honda') return 'honda';
  if (p.includes('legacy')) return 'legacy';
  if (p.includes('kw1281')) return 'kw1281';
  if (p.includes('uds') || p.includes('15765') || p.includes('doip') || p.includes('hsfz')) return 'uds';
  return 'kwp';
}

export function render(view) {
  const log = el('div.term-log');
  const input = el('input', { placeholder: t('term.placeholder'), style: { flex: '1', fontFamily: 'var(--mono)' } });
  const sendBtn = el('button.primary', t('common.send'));
  const quickBox = el('div.row');
  // The quick requests follow the control unit chosen above.
  const paintQuick = () => {
    const e = currentECU();
    clear(quickBox).append(...(e ? quick[kindOf(e.desc)] || [] : []).map(([req, label]) =>
      el('button.small', { title: tr(label), onclick: () => { input.value = req; send(); } }, req, el('span.muted', ' · ' + tr(label)))));
    sendBtn.disabled = input.disabled = !e;
  };
  let hpos = history.length;

  view.append(el('h1', t('term.title')), el('p.secondary', t('term.lead')), ecuSelect(paintQuick),
    el('div.card', el('div.row', input, sendBtn), el('div', { style: { margin: '10px 0' } }, el('span.muted.small', t('term.quick') + ': '), quickBox), log));
  paintQuick();
  if (!currentECU()) line('note', t('term.noUnit'));

  function line(cls, text) {
    log.append(el('div' + (cls ? '.' + cls : ''), text));
    log.scrollTop = log.scrollHeight;
  }

  async function send() {
    const hex = input.value.trim();
    if (!hex) return;
    history.push(hex);
    hpos = history.length;
    await busy(sendBtn, async () => {
      line('req', '> ' + hex);
      try {
        const r = await api.post(ecuPath('raw'), { hex });
        for (const a of r.answers || []) {
          line('', '< ' + (a.from ? '[' + a.from + '] ' : '') + a.hex);
          // J1939, J1587 and Honda name their answers in both languages.
          const text = a.text && typeof a.text === 'object' ? tr(a.text) : (a.text || '');
          line('note', '  ' + text + (a.ascii && /[A-Za-z0-9]{3}/.test(a.ascii) ? '  "' + a.ascii + '"' : ''));
        }
        if (r.error) line('err', '! ' + r.error);
        if (!r.answers && !r.error) line('note', '  (no answer)');
      } catch (err) {
        line('err', '! ' + err.message);
      }
    });
    input.select();
  }
  sendBtn.onclick = send;
  input.onkeydown = ev => {
    if (ev.key === 'Enter') send();
    if (ev.key === 'ArrowUp' && hpos > 0) { hpos--; input.value = history[hpos]; ev.preventDefault(); }
    if (ev.key === 'ArrowDown' && hpos < history.length) { hpos++; input.value = history[hpos] || ''; ev.preventDefault(); }
  };
  input.focus();
}
