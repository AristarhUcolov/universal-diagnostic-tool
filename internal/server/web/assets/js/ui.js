import { t } from './i18n.js';

// Pages build their content with optional parts (cond ? node : null).
// The DOM's append() would print "null" for those, so skip empty values.
const nativeAppend = Element.prototype.append;
Element.prototype.append = function (...nodes) {
  nativeAppend.apply(this, nodes.flat(Infinity).filter(n => n !== null && n !== undefined && n !== false));
};

// Where the program can be supported.
export const supportLinks = [
  { name: 'Ko-fi', url: 'https://ko-fi.com/AristarhUcolov', label: 'ko-fi.com/AristarhUcolov', key: 'support.kofi', color: '#ff5e5b' },
  { name: 'Buy Me a Coffee', url: 'https://buymeacoffee.com/aristarh.ucolov', label: 'buymeacoffee.com/aristarh.ucolov', key: 'support.bmc', color: '#ffdd00' },
  { name: 'DonationAlerts', url: 'https://www.donationalerts.com/c/aristarh_ucolov', label: 'donationalerts.com/c/aristarh_ucolov', key: 'support.da', color: '#f57d07' },
];

// el builds DOM elements: el('div.card', {onclick}, child, 'text', ...).
export function el(spec, attrs, ...children) {
  const [tagPart, ...classes] = spec.split('.');
  const [tag, id] = tagPart.split('#');
  const node = document.createElement(tag || 'div');
  if (id) node.id = id;
  if (classes.length) node.className = classes.join(' ');
  if (attrs && (typeof attrs !== 'object' || attrs instanceof Node || Array.isArray(attrs))) {
    children.unshift(attrs);
    attrs = null;
  }
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v === undefined || v === null || v === false) continue;
    if (k.startsWith('on')) node.addEventListener(k.slice(2), v);
    else if (k === 'style' && typeof v === 'object') Object.assign(node.style, v);
    else if (k === 'dataset') Object.assign(node.dataset, v);
    else if (k in node && typeof v !== 'string') node[k] = v;
    else node.setAttribute(k, v === true ? '' : v);
  }
  append(node, children);
  return node;
}

function append(node, children) {
  for (const c of children.flat(Infinity)) {
    if (c === null || c === undefined || c === false) continue;
    node.appendChild(c instanceof Node ? c : document.createTextNode(String(c)));
  }
}

export function clear(node) {
  while (node.firstChild) node.removeChild(node.firstChild);
  return node;
}

// icon is a picture from the sprite in index.html: icon('play').
export function icon(name, cls) {
  const ns = 'http://www.w3.org/2000/svg';
  const svg = document.createElementNS(ns, 'svg');
  svg.setAttribute('class', 'ic' + (cls ? ' ' + cls : ''));
  svg.setAttribute('aria-hidden', 'true');
  const use = document.createElementNS(ns, 'use');
  use.setAttribute('href', '#i-' + name);
  svg.appendChild(use);
  return svg;
}

const toastIcons = { bad: 'alert', good: 'check-circle' };

export function toast(msg, kind = '') {
  const box = document.getElementById('toasts');
  const close = el('button.x', { type: 'button', title: t('common.close'), 'aria-label': t('common.close') }, icon('x', 'sm'));
  const n = el('div.toast' + (kind ? '.' + kind : ''), { role: kind === 'bad' ? 'alert' : 'status' },
    icon(toastIcons[kind] || 'info'), el('div.msg', msg), close);
  close.onclick = () => n.remove();
  box.appendChild(n);
  while (box.children.length > 4) box.firstChild.remove();
  setTimeout(() => n.remove(), kind === 'bad' ? 9000 : 4500);
}

// showDialog opens a window over the page: a title, content and buttons
// [{label, kind, value, onclick}]. It resolves to the value of the button
// pressed (undefined when closed with Esc).
export function showDialog({ title, body, actions = [], wide = false }) {
  const dlg = el('dialog' + (wide ? '.wide' : ''));
  const menu = el('menu');
  return new Promise(resolve => {
    let result;
    for (const a of actions) {
      menu.append(el('button' + (a.kind ? '.' + a.kind : ''), {
        type: 'button',
        onclick: async () => {
          if (a.onclick && await a.onclick() === false) return;
          result = a.value;
          dlg.close();
        },
      }, a.icon ? icon(a.icon) : null, a.label));
    }
    dlg.append(el('h3', title), el('div.dlg-body', body), actions.length ? menu : null);
    dlg.addEventListener('close', () => { dlg.remove(); resolve(result); });
    document.body.appendChild(dlg);
    dlg.showModal();
  });
}

// emptyState explains why a place is empty and what to do about it.
export function emptyState(iconName, title, text, ...actions) {
  return el('div.card.empty-state', icon(iconName, 'xl'), el('h2', title), text ? el('p', text) : null,
    actions.length ? el('div.row', actions) : null);
}

// confirmBox shows a modal question and resolves to true or false.
export function confirmBox(title, text, okText, danger) {
  const dlg = document.getElementById('dialog');
  document.getElementById('dlg-title').textContent = title;
  clear(document.getElementById('dlg-body')).appendChild(el('p', text));
  const ok = document.getElementById('dlg-ok');
  ok.textContent = okText || t('common.ok');
  ok.className = danger ? 'danger' : 'primary';
  document.getElementById('dlg-cancel').textContent = t('common.cancel');
  return new Promise(resolve => {
    dlg.onclose = () => resolve(dlg.returnValue === 'ok');
    dlg.showModal();
  });
}

// errText explains an error in the interface language where the server
// gave a reason code (an output test that needs the engine stopped).
export function errText(e) {
  if (e && e.code) {
    const key = 'err.' + e.code;
    const s = t(key);
    if (s !== key) return s;
  }
  return e && e.message ? e.message : String(e);
}

// pageHeader is the title row of a page: title, a lead line and the
// page's main actions on the right.
export function pageHeader(title, lead, ...actions) {
  return el('div.page-head', el('div', el('h1', title), lead ? el('p.secondary.lead', lead) : null),
    actions.length ? el('div.row.page-actions', actions) : null);
}

// busy disables a button while an async action runs and shows a
// spinner on it; the button keeps its label and icon.
export async function busy(btn, fn) {
  btn.disabled = true;
  btn.classList.add('busy');
  btn.setAttribute('aria-busy', 'true');
  try {
    return await fn();
  } catch (e) {
    toast(errText(e), 'bad');
    return undefined;
  } finally {
    btn.disabled = false;
    btn.classList.remove('busy');
    btn.removeAttribute('aria-busy');
  }
}

export function fmt(v, digits) {
  if (v === null || v === undefined || Number.isNaN(v)) return '—';
  const d = digits === undefined ? 2 : digits;
  let s = Number(v).toFixed(d);
  if (s.includes('.')) s = s.replace(/0+$/, '').replace(/\.$/, '');
  return s === '-0' ? '0' : s;
}

// convert applies the unit preference to a value.
export function convert(value, unit, units) {
  if (units !== 'imperial') return { v: value, unit };
  switch (unit) {
    case '°C': return { v: value * 9 / 5 + 32, unit: '°F' };
    case 'km/h': return { v: value * 0.621371, unit: 'mph' };
    case 'kPa': return { v: value * 0.145038, unit: 'psi' };
    case 'km': return { v: value * 0.621371, unit: 'mi' };
    case 'l/100km': return { v: value > 0 ? 235.215 / value : 0, unit: 'mpg' };
    case 'l/h': return { v: value * 0.264172, unit: 'gal/h' };
    default: return { v: value, unit };
  }
}

export function statusBadge(status) {
  const cls = { verified: 'good', partial: 'info', unverified: 'warn', generic: 'info' }[status] || '';
  return el('span.badge' + (cls ? '.' + cls : ''), t('status.' + status) || status);
}

// copyText copies to the clipboard. The asynchronous clipboard needs a
// secure page; on a phone opening the interface by the computer's
// address it is missing, so a hidden text field is copied instead.
export function copyText(text) {
  const done = () => toast(t('common.copied'), 'good');
  const fallback = () => {
    const ta = el('textarea', { style: { position: 'fixed', top: '-1000px', opacity: '0' } });
    ta.value = text;
    document.body.append(ta);
    ta.select();
    let ok = false;
    try { ok = document.execCommand('copy'); } catch (e) { /* not allowed */ }
    ta.remove();
    if (ok) done(); else toast(t('common.copyFailed'), 'bad');
  };
  if (navigator.clipboard && window.isSecureContext) navigator.clipboard.writeText(text).then(done, fallback);
  else fallback();
}

// button builds a button with an icon: button('play', t('live.start'), fn, 'primary').
export function button(iconName, label, onclick, kind = '') {
  return el('button' + (kind ? '.' + kind.split(' ').join('.') : ''), { type: 'button', onclick }, iconName ? icon(iconName) : null, label);
}
