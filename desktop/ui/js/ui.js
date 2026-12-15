// Shared components: menus, dialogs, toasts, form controls.
import { el, icon, clear, add } from './dom.js';
import { call } from './bridge.js';
import { ui, setUI } from './state.js';

const layer = () => document.getElementById('layer');

// ----- Toasts -----
let toastBox;
export function toast(message, kind = '', ms = 3200) {
  if (!toastBox) { toastBox = el('div', { class: 'toasts', role: 'status', 'aria-live': 'polite' }); layer().append(toastBox); }
  const t = el('div', { class: 'toast ' + kind }, kind === 'danger' ? icon('alert') : kind === 'ok' ? icon('check') : null,
    el('div', { class: 'selectable', text: message }));
  toastBox.append(t);
  setTimeout(() => t.remove(), ms);
}
export function toastProblem(p) { toast(p.fix ? p.title + '. ' + p.fix : p.detail ? p.title + '. ' + p.detail : p.title, 'danger', 6000); }

export async function copyText(text, done = 'Copied') {
  try { await call('clipboard.write', { text }); toast(done, 'ok', 1400); }
  catch (e) { toastProblem(e); }
}

// ----- Menus -----
let openMenuEl = null;
export function closeMenu() {
  if (openMenuEl) { openMenuEl.remove(); openMenuEl._cleanup(); openMenuEl = null; }
}

// items: {label, icon, keys, run, danger, disabled, checked} | {sep:true} | {head:'text'} | {note:'text'} | {node: Node}
export function openMenu(at, items, opts = {}) {
  closeMenu();
  const m = el('div', { class: 'menu ' + (opts.class || ''), role: 'menu' });
  const buttons = [];
  for (const it of items) {
    if (!it) continue;
    if (it.sep) { m.append(el('div', { class: 'msep' })); continue; }
    if (it.head) { m.append(el('div', { class: 'mhead selectable', text: it.head })); continue; }
    if (it.note) { m.append(el('div', { class: 'mhead', text: it.note })); continue; }
    if (it.node) { m.append(it.node); continue; }
    const b = el('button', { class: 'mi' + (it.danger ? ' danger' : ''), role: 'menuitem', disabled: !!it.disabled,
      on: { click: () => { closeMenu(); it.run && it.run(); } } },
      'checked' in it ? el('span', { class: 'check' }, it.checked ? icon('check', 14) : null) : (it.icon ? icon(it.icon, 15) : null),
      el('span', { class: 'grow ellipsis', text: it.label }), it.badge || null,
      it.keys ? el('span', { class: 'keys', text: it.keys }) : null);
    buttons.push(b); m.append(b);
  }
  layer().append(m);
  place(m, at);
  let focus = -1;
  const move = (d) => {
    if (!buttons.length) return;
    focus = (focus + d + buttons.length) % buttons.length;
    buttons.forEach((b, i) => b.classList.toggle('focus', i === focus));
    buttons[focus].focus();
  };
  const onKey = (e) => {
    if (e.key === 'Escape') { e.stopPropagation(); closeMenu(); opts.onClose && opts.onClose(); }
    else if (e.key === 'ArrowDown') { e.preventDefault(); move(1); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); move(-1); }
    else if (opts.onKey) opts.onKey(e);
  };
  const onDown = (e) => { if (!m.contains(e.target)) { closeMenu(); opts.onClose && opts.onClose(); } };
  document.addEventListener('keydown', onKey, true);
  setTimeout(() => document.addEventListener('mousedown', onDown, true), 0);
  window.addEventListener('blur', closeMenu);
  m._cleanup = () => {
    document.removeEventListener('keydown', onKey, true);
    document.removeEventListener('mousedown', onDown, true);
    window.removeEventListener('blur', closeMenu);
  };
  openMenuEl = m;
  return m;
}

export function place(m, at) {
  const r = m.getBoundingClientRect();
  let x = at.x, y = at.y;
  if (at.alignRight) x = at.x - r.width;
  if (x + r.width > innerWidth - 8) x = innerWidth - r.width - 8;
  if (y + r.height > innerHeight - 8) y = Math.max(8, (at.top ?? at.y) - r.height - 4);
  m.style.left = Math.max(8, x) + 'px'; m.style.top = Math.max(8, y) + 'px';
}

export function menuButton(button, itemsFn, opts) {
  button.addEventListener('click', (e) => {
    e.stopPropagation();
    const r = button.getBoundingClientRect();
    openMenu({ x: r.left, y: r.bottom + 4, top: r.top }, itemsFn(), opts);
  });
  return button;
}

export function contextMenu(e, items) {
  e.preventDefault();
  openMenu({ x: e.clientX, y: e.clientY }, items);
}

// ----- Dialogs -----
// dialog({title, body, actions:[{label, kind, value, focus, run}], wide}) resolves with the chosen value,
// or null when dismissed. An action's run may return false to keep the dialog open.
export function dialog({ title, body, actions = [], wide = false, icon: ic, dismiss = true }) {
  return new Promise((resolve) => {
    const prev = document.activeElement;
    const close = (v) => { scrim.remove(); document.removeEventListener('keydown', onKey, true); prev && prev.focus && prev.focus(); resolve(v); };
    const foot = el('footer');
    let focusEl = null;
    for (const a of actions) {
      const b = el('button', { class: 'btn ' + (a.kind || '') + (a.left ? ' left' : ''), text: a.label,
        on: { click: async () => {
          if (a.run) {
            b.disabled = true; let keep;
            try { keep = await a.run(); } finally { b.disabled = false; }
            if (keep === false) return;
            // A run that produces a value closes the dialog with it.
            if (keep !== undefined && keep !== true) { close(keep); return; }
          }
          close(a.value === undefined ? a.label : a.value);
        } } });
      if (a.focus) focusEl = b;
      foot.append(b);
    }
    const box = el('div', { class: 'dialog' + (wide ? ' wide' : ''), role: 'dialog', 'aria-modal': 'true', 'aria-label': title },
      el('header', null, ic ? icon(ic, 18) : null, el('h2', { text: title })),
      el('div', { class: 'body' }, typeof body === 'string' ? el('p', { class: 'muted selectable', text: body }) : body),
      actions.length ? foot : null);
    const scrim = el('div', { class: 'scrim', on: { mousedown: (e) => { if (e.target === scrim && dismiss) close(null); } } }, box);
    const onKey = (e) => {
      if (openMenuEl) return;
      if (e.key === 'Escape' && dismiss) { e.stopPropagation(); close(null); }
      if (e.key === 'Tab') {
        const f = [...box.querySelectorAll('button, input, select, textarea, [tabindex="0"]')].filter(x => !x.disabled && x.offsetParent);
        if (!f.length) return;
        const first = f[0], last = f[f.length - 1];
        if (e.shiftKey && document.activeElement === first) { e.preventDefault(); last.focus(); }
        else if (!e.shiftKey && document.activeElement === last) { e.preventDefault(); first.focus(); }
      }
    };
    document.addEventListener('keydown', onKey, true);
    layer().append(scrim);
    box.close = close;
    const auto = box.querySelector('[data-autofocus]') || focusEl || box.querySelector('input, textarea, select') || foot.lastChild;
    auto && auto.focus();
  });
}

export function confirm(title, text, action = 'Delete', kind = 'danger solid') {
  return dialog({ title, body: text, actions: [{ label: 'Cancel', value: false, focus: kind.includes('danger') }, { label: action, kind, value: true, focus: !kind.includes('danger') }] })
    .then(v => v === true);
}

export async function promptText(title, label, value = '', action = 'Save') {
  const input = el('input', { class: 'input', value, 'data-autofocus': true, spellcheck: 'false' });
  let box;
  const p = dialog({ title, body: field(label, input), actions: [{ label: 'Cancel', value: null }, { label: action, kind: 'primary', value: true }] });
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter') { box = input.closest('.dialog'); box.close(true); } });
  input.select();
  const ok = await p;
  return ok ? input.value.trim() : null;
}

// ----- Form pieces -----
export function field(label, control, hint) {
  return el('div', { class: 'field' }, el('label', { text: label }), control, hint ? el('div', { class: 'hint', text: hint }) : null);
}

export function toggle(checked, onChange, label) {
  const b = el('button', { class: 'switch', role: 'switch', 'aria-checked': String(!!checked), 'aria-label': label || null,
    on: { click: () => { const v = b.getAttribute('aria-checked') !== 'true'; b.setAttribute('aria-checked', String(v)); onChange(v); } } });
  b.set = (v) => b.setAttribute('aria-checked', String(!!v));
  return b;
}

export function segmented(options, value, onChange) {
  const wrap = el('div', { class: 'segmented', role: 'group' });
  for (const o of options) {
    wrap.append(el('button', { 'aria-pressed': String(o.value === value), text: o.label, on: { click: (e) => {
      [...wrap.children].forEach(c => c.setAttribute('aria-pressed', 'false'));
      e.currentTarget.setAttribute('aria-pressed', 'true'); onChange(o.value);
    } } }));
  }
  return wrap;
}

export function select(options, value, onChange, attrs = {}) {
  const s = el('select', { class: 'select', ...attrs, on: { change: () => onChange(s.value) } },
    options.map(o => el('option', { value: o.value, text: o.label, selected: o.value === value })));
  return s;
}

export function settingRow(name, hint, ...controls) {
  return el('div', { class: 'item' }, el('div', { class: 'what' }, el('div', { class: 'name', text: name }),
    hint ? el('div', { class: 'hint', text: hint }) : null), el('div', { class: 'ctl' }, controls));
}

export function searchInput(placeholder, onInput, attrs = {}) {
  const input = el('input', { class: 'input', type: 'text', placeholder, spellcheck: 'false', ...attrs, on: { input: () => onInput(input.value) } });
  const wrap = el('div', { class: 'input-wrap' }, el('span', { class: 'lead' }, icon('search', 14)), input);
  wrap.input = input;
  return wrap;
}

export const LOCATION = {
  'on-device': { label: 'This computer', short: 'Local', cls: 'device', icon: 'device', text: 'Runs on this computer. Nothing leaves it.' },
  'private-server': { label: 'Private server', short: 'Private', cls: 'private', icon: 'server', text: 'Runs on an Ollama server you set up. Messages go to that server.' },
  'ollama-cloud': { label: 'Ollama cloud', short: 'Cloud', cls: 'cloud', icon: 'cloud', text: 'Runs on Ollama’s servers. Messages leave this computer.' },
  'recorded': { label: 'Recorded', short: 'Recorded', cls: '', icon: 'history', text: 'A replay of recorded output. No model was contacted.' },
};
export function locationBadge(loc, long = false) {
  const l = LOCATION[loc] || { label: loc || 'Unknown', short: loc || 'Unknown', cls: '', icon: 'info', text: '' };
  return el('span', { class: 'badge ' + l.cls, title: l.text }, icon(l.icon, 11), long ? l.label : l.short);
}

export function problemPanel(p, actions = []) {
  return el('div', { class: 'problem selectable', role: 'alert' },
    el('div', { class: 'title' }, icon('alert', 15), p.title),
    p.detail ? el('div', { class: 'detail', text: p.detail }) : null,
    p.fix ? el('div', { class: 'fix', text: p.fix }) : null,
    p.raw && p.raw !== p.detail ? el('details', null, el('summary', { text: 'Technical details' }), el('pre', { text: p.raw })) : null,
    actions.length ? el('div', { class: 'actions' }, actions) : null);
}

export function emptyState({ glyph, title, text, actions = [] }) {
  return el('div', { class: 'empty' }, el('div', { class: 'glyph' }, icon(glyph, 22)),
    el('h2', { text: title }), text ? el('p', { text }) : null,
    actions.length ? el('div', { class: 'actions' }, actions) : null);
}

export function button(label, onClick, { kind = '', ic, title, small } = {}) {
  return el('button', { class: 'btn ' + kind + (small ? ' small' : ''), title: title || null, on: { click: onClick } }, ic ? icon(ic, small ? 13 : 15) : null, label);
}
export function iconButton(ic, title, onClick, { kind = 'ghost', small = false, size } = {}) {
  return el('button', { class: 'btn icon ' + kind + (small ? ' small' : ''), title, 'aria-label': title, on: { click: onClick } }, icon(ic, size || (small ? 14 : 16)));
}

export function inspSection(title, body, key, extra) {
  const closed = ui('insp.' + key, false) === true;
  const chev = icon(closed ? 'right' : 'down', 12);
  const sec = el('section', { class: 'insp-section' + (closed ? ' closed' : '') },
    el('header', null, el('button', { 'aria-expanded': String(!closed), on: { click: () => {
      const c = sec.classList.toggle('closed');
      setUI('insp.' + key, c);
      sec.querySelector('header svg path').setAttribute('d', c ? 'M9 6l6 6-6 6' : 'M6 9l6 6 6-6');
    } } }, chev, title), extra || null),
    el('div', { class: 'body' }, body));
  return sec;
}

export function progressBar(fraction, kind = '') {
  return el('div', { class: 'progress ' + kind, role: 'progressbar', 'aria-valuenow': Math.round(fraction * 100) },
    el('i', { style: { width: Math.max(0, Math.min(100, fraction * 100)).toFixed(1) + '%' } }));
}

export { clear, add };
