// Pieces the workspace screens share: a sortable table that draws long
// lists in portions, severity badges, a picker dialog and page headers.
import { el, icon, clear, set } from './dom.js';
import { dialog, searchInput, iconButton } from './ui.js';

// dataTable draws rows in portions so that a list of thousands stays
// quick. columns: [{id, label, num, sort, cell(row), title(row), cls}].
// opts: {rows, key(row), sort:{id, dir}, onSort(id), onSelect(row), onOpen(row), menu(row), selected, empty}
export function dataTable(columns, opts) {
  const PORTION = 150;
  const body = el('tbody');
  const head = el('tr');
  const table = el('table', { class: 'table data' }, el('thead', null, head), body);
  const more = el('div', { class: 'table-more' });
  const wrap = el('div', { class: 'table-wrap', tabIndex: -1 }, table, more);
  let rows = [], shown = 0, selected = opts.selected || null, sort = opts.sort || null;

  function paintHead() {
    clear(head);
    for (const c of columns) {
      const active = sort && sort.id === c.id;
      head.append(el('th', { class: (c.num ? 'num ' : '') + (c.sort ? 'sortable ' : '') + (c.cls || ''),
        'aria-sort': active ? (sort.dir > 0 ? 'ascending' : 'descending') : null,
        title: c.sort ? 'Sort by ' + c.label.toLowerCase() : null,
        on: c.sort ? { click: () => opts.onSort && opts.onSort(c.id) } : null },
        c.label, active ? icon(sort.dir > 0 ? 'up' : 'down', 11) : null));
    }
  }

  function rowEl(r) {
    const k = opts.key(r);
    const tr = el('tr', { class: 'clickable' + (k === selected ? ' selected' : ''), tabIndex: 0, data: { key: k },
      on: {
        click: () => select(k, r),
        dblclick: () => opts.onOpen && opts.onOpen(r),
        contextmenu: (e) => { if (opts.menu) { e.stopPropagation(); select(k, r); opts.menu(e, r); } },
        keydown: (e) => {
          if (e.key === 'Enter') { e.preventDefault(); opts.onOpen && opts.onOpen(r); }
          else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
            e.preventDefault();
            const next = e.key === 'ArrowDown' ? tr.nextElementSibling : tr.previousElementSibling;
            if (next) { next.focus(); next.click(); }
            else if (e.key === 'ArrowDown' && shown < rows.length) { portion(); tr.nextElementSibling && tr.nextElementSibling.focus(); }
          }
        },
      } });
    for (const c of columns) {
      const v = c.cell(r);
      tr.append(el('td', { class: (c.num ? 'num ' : '') + (c.cls || ''), title: c.title ? c.title(r) : null }, v == null || v === '' ? el('span', { class: 'faint', text: '–' }) : v));
    }
    return tr;
  }

  function select(k, r) {
    selected = k;
    for (const tr of body.children) tr.classList.toggle('selected', tr.dataset.key === k);
    opts.onSelect && opts.onSelect(r);
  }

  function portion() {
    const end = Math.min(rows.length, shown + PORTION);
    const frag = document.createDocumentFragment();
    for (let i = shown; i < end; i++) frag.append(rowEl(rows[i]));
    body.append(frag);
    shown = end;
    set(more, shown < rows.length ? el('button', { class: 'btn small ghost', on: { click: portion } }, 'Show more (' + (rows.length - shown).toLocaleString('en-US') + ' not shown)') : null);
  }

  wrap.addEventListener('scroll', () => {
    if (shown < rows.length && wrap.scrollTop + wrap.clientHeight > wrap.scrollHeight - 400) portion();
  });

  wrap.update = (next, nextSort, nextSelected) => {
    rows = next; sort = nextSort || sort;
    if (nextSelected !== undefined) selected = nextSelected;
    shown = 0; clear(body); paintHead();
    if (!rows.length) { set(more, opts.empty ? el('div', { class: 'faint table-empty', text: typeof opts.empty === 'function' ? opts.empty() : opts.empty }) : null); return; }
    portion();
  };
  wrap.select = (k) => { selected = k; for (const tr of body.children) tr.classList.toggle('selected', tr.dataset.key === k); };
  wrap.update(opts.rows || [], sort);
  return wrap;
}

// sorter returns rows ordered by a column. get maps a column id to a
// function giving the value to compare.
export function sorted(rows, sort, get) {
  if (!sort || !get[sort.id]) return rows;
  const f = get[sort.id];
  return [...rows].sort((a, b) => {
    const x = f(a), y = f(b);
    const c = typeof x === 'number' && typeof y === 'number' ? x - y : String(x).localeCompare(String(y), 'en', { numeric: true, sensitivity: 'base' });
    return c * sort.dir;
  });
}
export function nextSort(sort, id, firstDir = 1) {
  return sort && sort.id === id ? { id, dir: -sort.dir } : { id, dir: firstDir };
}

const SEV = { critical: 'danger', high: 'danger', medium: 'warn', low: 'accent', info: '' };
export const SEV_RANK = { critical: 4, high: 3, medium: 2, low: 1, info: 0 };
export function sevBadge(sev) {
  return el('span', { class: 'badge sev ' + (SEV[sev] || ''), title: 'The rating the scanner gave. Aylmeri does not rate issues itself.', text: sev || 'info' });
}

export function portList(ports, open) {
  if (!ports || !ports.length) return null;
  const extra = (open || ports.length) - ports.length;
  return el('span', { class: 'mono ports', text: ports.join(', ') + (extra > 0 ? ' +' + extra : '') });
}

// pageHead is the bar at the top of a detail page, with a way back.
export function pageHead(backLabel, onBack, title, ...rest) {
  return el('div', { class: 'view-head' },
    el('button', { class: 'btn ghost small back', title: 'Back to ' + backLabel + ' (Esc)', on: { click: onBack } }, icon('left', 14), backLabel),
    el('h1', { class: 'selectable ellipsis', text: title, title }), rest);
}

// pick shows a searchable list and resolves with the chosen ids, or
// null. items: [{id, label, meta, icon}].
export function pick({ title, items, multi = false, action = 'Attach', empty }) {
  const chosen = new Set();
  const list = el('div', { class: 'pick picklist', role: 'listbox', 'aria-multiselectable': String(multi) });
  let box;
  const paint = (q = '') => {
    clear(list);
    const needle = q.trim().toLowerCase();
    const shown = items.filter(it => !needle || (it.label + ' ' + (it.meta || '')).toLowerCase().includes(needle)).slice(0, 300);
    if (!shown.length) { list.append(el('div', { class: 'faint', style: { padding: 'var(--s3)' }, text: items.length ? 'Nothing matches.' : (empty || 'There is nothing to choose from yet.') })); return; }
    for (const it of shown) {
      const b = el('button', { role: 'option', 'aria-pressed': String(chosen.has(it.id)),
        on: {
          click: () => {
            if (!multi) { chosen.clear(); chosen.add(it.id); box.close(true); return; }
            if (chosen.has(it.id)) chosen.delete(it.id); else chosen.add(it.id);
            b.setAttribute('aria-pressed', String(chosen.has(it.id)));
            count.textContent = chosen.size ? chosen.size + ' chosen' : '';
          },
        } },
        multi ? el('span', { class: 'radio square' }) : icon(it.icon || 'file', 15),
        el('div', { class: 'grow', style: { 'min-width': '0' } }, el('div', { class: 'ellipsis', text: it.label }),
          it.meta ? el('div', { class: 'faint ellipsis', style: { 'font-size': 'var(--fs-xs)' }, text: it.meta }) : null));
      list.append(b);
    }
  };
  const count = el('span', { class: 'faint', style: { 'font-size': 'var(--fs-sm)' } });
  const search = searchInput('Search', (v) => paint(v), { 'data-autofocus': true });
  const p = dialog({
    title, wide: true,
    body: el('div', { class: 'col' }, search, list, multi ? count : null),
    actions: multi ? [{ label: 'Cancel', value: null }, { label: action, kind: 'primary', value: true, run: () => chosen.size > 0 }] : [{ label: 'Cancel', value: null }],
  });
  box = list.closest('.dialog');
  paint();
  return p.then(ok => (ok === true && chosen.size ? [...chosen] : null));
}

// noteList draws notes with a box to add one.
export function noteList(notes, onAdd, onRemove, placeholder) {
  const input = el('textarea', { class: 'textarea', rows: 2, placeholder: placeholder || 'Add a note', 'aria-label': 'Note' });
  const add = async () => { const t = input.value.trim(); if (t) { await onAdd(t); } };
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter' && (e.ctrlKey || e.metaKey)) { e.preventDefault(); add(); } });
  return el('div', { class: 'col notes' },
    (notes || []).map(n => el('div', { class: 'note' },
      el('div', { class: 'selectable text', text: n.text }),
      el('div', { class: 'row meta' }, el('span', { class: 'faint', text: new Date(n.at).toLocaleString('en-GB', { day: 'numeric', month: 'short', year: 'numeric', hour: '2-digit', minute: '2-digit' }) }),
        el('span', { class: 'grow' }), iconButton('trash', 'Delete this note', () => onRemove(n.id), { small: true })))),
    input,
    el('div', { class: 'row' }, el('span', { class: 'grow' }), el('button', { class: 'btn small', on: { click: add } }, 'Add note')));
}
