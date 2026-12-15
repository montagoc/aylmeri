// DOM helpers. The interface is built from nodes, never from HTML text:
// nothing in this application assigns innerHTML, so text from a model,
// a file or a server can only ever be text.
const SVG = 'http://www.w3.org/2000/svg';

export function add(parent, kids) {
  for (const k of kids.flat(Infinity)) {
    if (k == null || k === false || k === '') continue;
    parent.append(k instanceof Node ? k : document.createTextNode(String(k)));
  }
  return parent;
}

export function el(tag, attrs, ...kids) {
  const n = document.createElement(tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k === 'innerHTML' || k === 'outerHTML' || /^on[a-z]/.test(k)) throw new Error('refused attribute ' + k);
    if (k === 'class') n.className = v;
    else if (k === 'text') n.textContent = v;
    else if (k === 'on') { for (const [e, f] of Object.entries(v)) if (f) n.addEventListener(e, f); }
    else if (k === 'data') { for (const [d, x] of Object.entries(v)) n.dataset[d] = x; }
    else if (k === 'style') { for (const [p, x] of Object.entries(v)) n.style.setProperty(p, x); }
    else if (k === 'value' || k === 'checked' || k === 'disabled' || k === 'selected' || k === 'open' || k === 'tabIndex' || k === 'readOnly') n[k] = v;
    else n.setAttribute(k, v === true ? '' : String(v));
  }
  return add(n, kids);
}

export function clear(node) { node.replaceChildren(); return node; }
export function set(node, ...kids) { node.replaceChildren(); return add(node, kids); }

const ICONS = {
  chat: 'M4 5h16v11H9l-5 4z',
  hosts: 'M3 5h18v10H3z M8 20h8 M12 15v5',
  evidence: 'M6 3h8l4 4v14H6z M14 3v4h4 M9 12h6 M9 16h6',
  tools: 'M3 5h18v14H3z M7 10l3 2-3 2 M12 15h5',
  reports: 'M5 3h14v18H5z M9 8h6 M9 12h6 M9 16h3',
  history: 'M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18z M12 7v5l3 2',
  settings: 'M4 7h10 M18 7h2 M4 17h4 M12 17h8 M14 7a2 2 0 1 0 4 0a2 2 0 1 0-4 0z M8 17a2 2 0 1 0 4 0a2 2 0 1 0-4 0z',
  plus: 'M12 5v14 M5 12h14',
  search: 'M10.5 4a6.5 6.5 0 1 0 0 13a6.5 6.5 0 1 0 0-13z M15.5 15.5L20 20',
  send: 'M12 19V5 M6 11l6-6 6 6',
  stop: 'M7 7h10v10H7z',
  copy: 'M9 9h11v11H9z M5 15V4h11',
  refresh: 'M20 11a8 8 0 1 0-2.3 5.7 M20 4v7h-7',
  attach: 'M20 11.5l-8.5 8.5a5 5 0 0 1-7-7L13 4.5a3.5 3.5 0 0 1 5 5L9.5 18a2 2 0 0 1-3-3L14 7.5',
  x: 'M6 6l12 12 M18 6L6 18',
  check: 'M5 12.5l4.5 4.5L19 7.5',
  down: 'M6 9l6 6 6-6', right: 'M9 6l6 6-6 6', left: 'M15 6l-6 6 6 6', up: 'M6 15l6-6 6 6',
  more: 'M5 12h.01 M12 12h.01 M19 12h.01',
  panelLeft: 'M3 5h18v14H3z M9 5v14', panelRight: 'M3 5h18v14H3z M15 5v14',
  cloud: 'M7 18a4 4 0 0 1-.5-8A5.5 5.5 0 0 1 17 9.5a4.2 4.2 0 0 1 0 8.5z',
  device: 'M5 6h14v9H5z M3 18h18',
  server: 'M4 5h16v6H4z M4 13h16v6H4z M7 8h.01 M7 16h.01',
  alert: 'M12 4l9 16H3z M12 10v4 M12 17h.01',
  info: 'M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18z M12 11v5 M12 8h.01',
  shield: 'M12 3l7 3v5c0 4.5-3 8-7 10c-4-2-7-5.5-7-10V6z',
  trash: 'M5 7h14 M9 7V4h6v3 M7 7l1 13h8l1-13',
  edit: 'M4 20h4L19 9l-4-4L4 16z M13.5 6.5l4 4',
  download: 'M12 4v11 M7 11l5 5 5-5 M5 20h14',
  import: 'M12 16V5 M7 9l5-5 5 5 M5 20h14',
  export: 'M12 15V4 M8 8l4-4 4 4 M5 13v7h14v-7',
  play: 'M8 5l11 7-11 7z',
  folder: 'M3 6h7l2 2h9v11H3z',
  lock: 'M6 11h12v9H6z M9 11V8a3 3 0 0 1 6 0v3',
  sun: 'M12 8a4 4 0 1 0 0 8a4 4 0 1 0 0-8z M12 2v2 M12 20v2 M2 12h2 M20 12h2 M5 5l1.5 1.5 M17.5 17.5L19 19 M19 5l-1.5 1.5 M6.5 17.5L5 19',
  moon: 'M20 14A8 8 0 1 1 10 4a6.5 6.5 0 0 0 10 10z',
  bolt: 'M13 3L5 14h6l-1 7 8-11h-6z',
  graph: 'M7 7a2 2 0 1 0-4 0a2 2 0 1 0 4 0z M21 7a2 2 0 1 0-4 0a2 2 0 1 0 4 0z M14 18a2 2 0 1 0-4 0a2 2 0 1 0 4 0z M7 7h10 M6 9l5 7 M18 9l-5 7',
  list: 'M4 6h16 M4 12h16 M4 18h16',
  spark: 'M12 4v4 M12 16v4 M4 12h4 M16 12h4 M6.5 6.5L9 9 M15 15l2.5 2.5 M17.5 6.5L15 9 M9 15l-2.5 2.5',
  image: 'M4 5h16v14H4z M4 16l4-4 4 4 3-3 5 5 M9 9h.01',
  help: 'M12 3a9 9 0 1 0 0 18a9 9 0 1 0 0-18z M9.5 9.5a2.5 2.5 0 1 1 3.5 2.3c-.7.4-1 1-1 1.7 M12 17h.01',
  task: 'M4 7l2 2 3-3 M4 15l2 2 3-3 M12 8h8 M12 16h8',
  logo: 'M7 18l5-12 5 12 M9 14h6',
  file: 'M6 3h8l4 4v14H6z M14 3v4h4',
  link: 'M10 14a4 4 0 0 0 5.7 0l3-3a4 4 0 0 0-5.7-5.7l-1 1 M14 10a4 4 0 0 0-5.7 0l-3 3a4 4 0 0 0 5.7 5.7l1-1',
  compare: 'M8 4v16 M16 4v16 M4 8l4-4 4 4 M12 16l4 4 4-4',
  tag: 'M4 4h8l8 8-8 8-8-8z M8.5 8.5h.01',
  eye: 'M2 12s3.5-6 10-6 10 6 10 6-3.5 6-10 6S2 12 2 12z M12 9a3 3 0 1 0 0 6a3 3 0 1 0 0-6z',
};
const FILLED = new Set(['stop', 'play']);

export function icon(name, size = 16) {
  const svg = document.createElementNS(SVG, 'svg');
  svg.setAttribute('viewBox', '0 0 24 24');
  svg.setAttribute('width', size); svg.setAttribute('height', size);
  svg.setAttribute('fill', FILLED.has(name) ? 'currentColor' : 'none');
  svg.setAttribute('stroke', 'currentColor');
  svg.setAttribute('stroke-width', name === 'more' ? '2.6' : '1.75');
  svg.setAttribute('stroke-linecap', 'round'); svg.setAttribute('stroke-linejoin', 'round');
  svg.setAttribute('aria-hidden', 'true');
  svg.classList.add('icon');
  const p = document.createElementNS(SVG, 'path');
  p.setAttribute('d', ICONS[name] || ICONS.info);
  svg.append(p);
  return svg;
}

export function svgEl(tag, attrs, ...kids) {
  const n = document.createElementNS(SVG, tag);
  for (const [k, v] of Object.entries(attrs || {})) {
    if (v == null || v === false) continue;
    if (k === 'on') { for (const [e, f] of Object.entries(v)) n.addEventListener(e, f); }
    else if (k === 'text') n.textContent = v;
    else if (k === 'class') n.setAttribute('class', v);
    else if (/^on[a-z]/.test(k) || k === 'href') throw new Error('refused attribute ' + k);
    else n.setAttribute(k, String(v));
  }
  for (const k of kids.flat(Infinity)) if (k) n.append(k);
  return n;
}

export function fmtBytes(n) {
  if (!n) return '0 B';
  const u = ['B', 'KB', 'MB', 'GB', 'TB'];
  let i = 0; let v = n;
  while (v >= 1000 && i < u.length - 1) { v /= 1000; i++; }
  return (v >= 100 || i === 0 ? Math.round(v) : v.toFixed(1)) + ' ' + u[i];
}
export function fmtNum(n) { return (n ?? 0).toLocaleString('en-US'); }
export function fmtTime(t) {
  const d = new Date(t);
  if (isNaN(d) || d.getFullYear() < 2000) return '';
  return d.toLocaleString('en-GB', { day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' });
}
export function fmtClock(t) {
  const d = new Date(t);
  return isNaN(d) ? '' : d.toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit' });
}
export function dayBucket(t) {
  const d = new Date(t); const now = new Date();
  const start = new Date(now.getFullYear(), now.getMonth(), now.getDate()).getTime();
  if (d.getTime() >= start) return 'Today';
  if (d.getTime() >= start - 864e5) return 'Yesterday';
  if (d.getTime() >= start - 7 * 864e5) return 'Previous 7 days';
  return 'Earlier';
}
export function fmtDuration(ms) {
  if (ms < 1000) return ms + ' ms';
  if (ms < 60000) return (ms / 1000).toFixed(1) + ' s';
  return Math.floor(ms / 60000) + ' min ' + Math.round((ms % 60000) / 1000) + ' s';
}
export function debounce(fn, ms) {
  let t; return (...a) => { clearTimeout(t); t = setTimeout(() => fn(...a), ms); };
}
