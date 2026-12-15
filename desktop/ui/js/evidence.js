// Evidence: files brought in from outside, kept unchanged with their
// hash and where they came from, beside what Aylmeri read out of them.
import { el, icon, clear, set, fmtBytes, fmtNum, fmtTime, debounce } from './dom.js';
import { call, on } from './bridge.js';
import { publish, subscribe, ui, setUI, S } from './state.js';
import { button, iconButton, openMenu, contextMenu, dialog, confirm, toast, toastProblem, copyText, searchInput, emptyState,
  inspSection, promptText, field } from './ui.js';
import { dataTable, sorted, nextSort, sevBadge, portList, pageHead, noteList, pick } from './parts.js';

let host = null, panel = null;
let list = { items: [], bytes: 0 };
let query = '';
let sort = null;
let selectedId = null;
let selected = null;     // the full view of the selected or open item
let openId = null;       // set when an item's page is shown
let tab = 'read';
let table = null;
const unsub = [];

const SOURCE = { import: 'Imported file', paste: 'Pasted text', task: 'Recorded by a task' };

export const evidenceView = {
  title: 'Evidence',
  async mount(main, params = {}) {
    host = main;
    sort = ui('evidence.sort', { id: 'imported', dir: -1 });
    openId = params.id || null;
    tab = params.tab || 'read';
    unsub.push(on('evidence.changed', debounce(reload, 80)), subscribe('files.dropped', (paths) => importPaths(paths)));
    await reload();
    if (params.import) importDialog();
  },
  unmount() { for (const u of unsub.splice(0)) u && u(); host = null; table = null; },
  inspector(p) { panel = p; drawInspector(); },
  back() { if (openId) { openId = null; draw(); return true; } return false; },
};

async function reload() {
  if (!host) return;
  try { list = await call('evidence.list', {}); } catch (e) { toastProblem(e); }
  publish('nav-counts', { evidence: { n: list.items.length } });
  if (openId) {
    try { selected = await call('evidence.get', { id: openId }); selectedId = openId; }
    catch (e) { openId = null; selected = null; }
  } else if (selectedId) {
    try { selected = await call('evidence.get', { id: selectedId }); }
    catch (e) { selected = null; selectedId = null; }
  }
  draw();
}

function draw() {
  if (!host) return;
  if (openId && selected) drawItem(); else drawList();
  publish('inspector');
}

// ---------- List ----------
function shownRows() {
  const q = query.trim().toLowerCase();
  const rows = !q ? list.items : list.items.filter(s => (s.name + ' ' + (s.tool || '') + ' ' + s.format + ' ' + (s.summary || '') + ' ' + s.sha256).toLowerCase().includes(q));
  return sorted(rows, sort, { name: s => s.name, format: s => s.format, tool: s => s.tool || '', read: s => s.hosts * 1e6 + s.findings, size: s => s.size, imported: s => new Date(s.imported).getTime() });
}

function readCell(s) {
  const bits = [];
  if (s.hosts) bits.push(fmtNum(s.hosts) + (s.hosts === 1 ? ' host' : ' hosts'));
  if (s.findings) bits.push(fmtNum(s.findings) + (s.findings === 1 ? ' finding' : ' findings'));
  if (!bits.length) return s.text ? el('span', { class: 'faint', text: 'Kept as ' + (s.format === 'csv' ? 'a table' : 'text') }) : el('span', { class: 'faint', text: 'Kept, not readable as text' });
  return el('span', null, bits.join(' · '), s.problems ? el('span', { class: 'badge warn', style: { 'margin-left': 'var(--s2)' }, title: s.problems + ' parts of the file could not be read', text: s.problems + ' skipped' }) : null);
}

function drawList() {
  const head = el('div', { class: 'view-head' },
    el('h1', { text: 'Evidence' }),
    el('span', { class: 'sub', text: list.items.length ? fmtNum(list.items.length) + (list.items.length === 1 ? ' item · ' : ' items · ') + fmtBytes(list.bytes) : '' }),
    el('span', { class: 'grow' }),
    list.items.length ? searchInput('Search evidence', debounce((v) => { query = v; table && table.update(shownRows(), sort); }, 120), { value: query, style: { width: '220px' } }) : null,
    button('Paste text…', pasteDialog),
    button('Import files…', importDialog, { kind: 'primary', ic: 'import', title: 'Import files (Ctrl+I)' }));
  if (!list.items.length) {
    table = null;
    set(host, el('div', { class: 'view' }, head, el('div', { class: 'view-body', style: { display: 'flex' } }, emptyState({
      glyph: 'evidence', title: 'No evidence yet',
      text: 'Import scan output, logs, configuration files or reports, or drop them on this window. Each file is kept unchanged with its SHA-256 hash and where it came from. Aylmeri reads hosts and findings out of Nmap, masscan, Nessus and Nuclei output.',
      actions: [button('Import files…', importDialog, { kind: 'primary', ic: 'import' }), button('Paste text…', pasteDialog)],
    }))));
    return;
  }
  table = dataTable([
    { id: 'name', label: 'Name', sort: true, cell: s => el('span', { class: 'row', style: { gap: 'var(--s2)' } }, icon(s.source === 'task' ? 'task' : 'file', 14), el('span', { class: 'ellipsis', text: s.name })), title: s => s.name, cls: 'wide' },
    { id: 'format', label: 'Type', sort: true, cell: s => FORMAT(s.format) },
    { id: 'tool', label: 'Tool', sort: true, cell: s => s.tool || null },
    { id: 'read', label: 'Read from it', sort: true, cell: readCell },
    { id: 'size', label: 'Size', sort: true, num: true, cell: s => fmtBytes(s.size) },
    { id: 'imported', label: 'Added', sort: true, cell: s => fmtTime(s.imported) },
  ], {
    rows: shownRows(), key: s => s.id, sort, selected: selectedId,
    onSort: (id) => { sort = nextSort(sort, id, id === 'imported' || id === 'size' || id === 'read' ? -1 : 1); setUI('evidence.sort', sort); table.update(shownRows(), sort); },
    onSelect: async (s) => { selectedId = s.id; try { selected = await call('evidence.get', { id: s.id }); } catch (e) { selected = null; } publish('inspector'); },
    onOpen: (s) => open(s.id),
    menu: (e, s) => contextMenu(e, itemMenu(s)),
    empty: () => 'Nothing in Evidence matches “' + query + '”.',
  });
  set(host, el('div', { class: 'view' }, head, table));
}

const FORMATS = { 'nmap-xml': 'Nmap XML', 'nmap-grepable': 'Nmap grepable', nessus: 'Nessus export', 'masscan-json': 'masscan JSON', 'nuclei-jsonl': 'Nuclei results',
  json: 'JSON', jsonl: 'JSON lines', csv: 'CSV table', xml: 'XML', log: 'Log', config: 'Configuration', text: 'Text', binary: 'Not text' };
function FORMAT(f) { return FORMATS[f] || f; }

function itemMenu(s) {
  return [
    { label: 'Open', icon: 'evidence', keys: 'Enter', run: () => open(s.id) },
    { label: 'Discuss in a new conversation', icon: 'chat', run: () => discuss(s.id, false), disabled: !s.text },
    { sep: true },
    { label: 'Rename…', icon: 'edit', run: () => rename(s) },
    { label: 'Set the tool that produced it…', icon: 'tag', run: () => setTool(s) },
    { label: 'Save a copy of the original…', icon: 'export', run: () => saveCopy(s.id) },
    { label: 'Copy SHA-256', icon: 'copy', run: () => copyText(s.sha256, 'Hash copied') },
    { sep: true },
    { label: 'Delete', icon: 'trash', danger: true, run: () => remove(s) },
  ];
}

function open(id, which = 'read') { openId = id; selectedId = id; tab = which; reload(); }

// ---------- One item ----------
function drawItem() {
  const v = selected;
  const discussBtn = el('button', { class: 'btn primary', disabled: !v.text, title: v.text ? null : 'This file is not text, so a model cannot read it',
    on: { click: (e) => {
      if (!v.has_digest) return discuss(v.id, true);
      const r = e.currentTarget.getBoundingClientRect();
      openMenu({ x: r.right, y: r.bottom + 4, alignRight: true }, [
        { head: 'What should the model be given?' },
        { label: 'What Aylmeri read from it (compact)', icon: 'list', run: () => discuss(v.id, false) },
        { label: 'The original text', icon: 'file', run: () => discuss(v.id, true) },
      ]);
    } } }, icon('chat', 15), 'Discuss in a conversation');
  const head = pageHead('Evidence', () => { openId = null; draw(); }, v.name,
    el('span', { class: 'badge', text: v.format_name }), el('span', { class: 'grow' }), discussBtn,
    iconButton('more', 'More actions', (e) => { const r = e.currentTarget.getBoundingClientRect(); openMenu({ x: r.right, y: r.bottom + 4, alignRight: true }, itemMenu(v).slice(3)); }));
  const tabs = el('div', { class: 'tabs', role: 'tablist' });
  const body = el('div', { class: 'view-body' });
  const TABS = [['read', 'Read from it'], ['original', 'Original'], ['notes', 'Notes' + (v.notes.length ? ' (' + v.notes.length + ')' : '')]];
  for (const [id, label] of TABS) {
    tabs.append(el('button', { role: 'tab', 'aria-selected': String(tab === id), text: label, on: { click: () => { tab = id; drawItem(); } } }));
  }
  set(host, el('div', { class: 'view' }, head, tabs, body));
  if (tab === 'read') drawRead(body, v);
  else if (tab === 'original') drawOriginal(body, v);
  else body.append(el('div', { class: 'detail' }, el('section', null, el('h2', { text: 'Your notes' }),
    el('p', { class: 'muted', text: 'Notes are kept beside the item. The original file is never changed.' }),
    noteList(v.notes, async (text) => act('evidence.annotate', { id: v.id, text }), async (note) => act('evidence.removeNote', { id: v.id, note })))));
}

async function act(name, args) {
  try { selected = await call(name, args); draw(); }
  catch (e) { toastProblem(e); }
}

function drawRead(body, v) {
  const d = el('div', { class: 'detail' });
  const facts = el('dl', { class: 'kv' });
  const kv = (k, val, mono) => { if (val) facts.append(el('dt', { text: k }), el('dd', { class: 'selectable' + (mono ? ' mono' : ''), text: val })); };
  kv('Summary', v.summary);
  kv('Produced by', v.scanner);
  kv('Command recorded in the file', v.command, true);
  kv('Started', v.started);
  if (v.columns && v.columns.length) kv(v.format === 'json' ? 'Keys' : 'Columns', v.columns.join(', '), true);
  if (v.rows) kv(v.format === 'csv' ? 'Rows' : 'Records', fmtNum(v.rows));
  if (v.lines) kv('Lines', fmtNum(v.lines));
  d.append(el('section', null, facts,
    el('p', { class: 'faint', text: 'Everything on this page was read from the file. Nothing was looked up, resolved or inferred.' })));
  if (v.parse_errors.length) {
    d.append(el('section', null, el('h2', { text: 'Not read (' + v.parse_errors.length + ')' }),
      el('div', { class: 'notice warn' }, icon('alert', 14), el('ul', { class: 'plain selectable' }, v.parse_errors.map(p => el('li', { text: p }))))));
  }
  if (v.clipped) d.append(el('div', { class: 'notice warn' }, icon('alert', 14), 'This file holds more hosts or findings than Aylmeri reads from one file. The original is complete.'));
  if (v.host_rows.length) {
    const t = dataTable([
      { id: 'address', label: 'Address', cell: h => el('span', { class: 'mono', text: h.address }) },
      { id: 'name', label: 'Name', cell: h => h.name || null },
      { id: 'state', label: 'State', cell: h => h.state || null },
      { id: 'ports', label: 'Open ports', cell: h => portList(h.ports, h.open) },
      { id: 'os', label: 'OS guess by the tool', cell: h => h.os ? el('span', { class: 'guess', text: h.os }) : null },
    ], { rows: v.host_rows, key: h => h.address, onOpen: h => publish('go', { route: 'hosts', params: { address: h.address } }),
      onSelect: () => {} });
    t.classList.add('inline');
    d.append(el('section', null, el('h2', { text: 'Hosts in this file (' + fmtNum(v.hosts) + ')' }),
      v.hosts > v.host_rows.length ? el('p', { class: 'faint', text: 'The first ' + v.host_rows.length + ' are listed here. All of them are in Hosts.' }) : null,
      t, el('p', { class: 'faint', text: 'Double-click a host to open it in Hosts.' + (v.hops ? ' The file also records ' + v.hops + ' traceroute hops.' : '') })));
  }
  if (v.finding_rows.length) {
    d.append(el('section', null, el('h2', { text: 'Issues the scanner reported (' + fmtNum(v.findings) + ')' }),
      el('p', { class: 'muted', text: 'These are the scanner’s own results and ratings. A reported issue is a lead to confirm, not proof.' }),
      el('div', { class: 'findings' }, v.finding_rows.map(findingEl))));
  }
  body.append(d);
}

export function findingEl(f) {
  return el('details', { class: 'finding' },
    el('summary', null, sevBadge(f.severity), el('span', { class: 'title', text: f.title }),
      el('span', { class: 'mono faint', text: (f.host || '') + (f.port ? ':' + f.port : '') }),
      (f.cves || []).length ? el('span', { class: 'mono faint', text: f.cves.slice(0, 3).join(', ') + (f.cves.length > 3 ? ' +' + (f.cves.length - 3) : '') }) : null),
    el('div', { class: 'col selectable body' },
      f.description ? el('div', null, el('strong', { text: 'Description. ' }), f.description) : null,
      f.solution ? el('div', null, el('strong', { text: 'Suggested fix. ' }), f.solution) : null,
      f.ref ? el('div', { class: 'faint', text: f.ref }) : null,
      f.source ? el('div', { class: 'faint', text: 'Reported in ' + f.source.name }) : null));
}

async function drawOriginal(body, v) {
  const d = el('div', { class: 'detail' });
  body.append(d);
  if (!v.text) {
    d.append(el('div', { class: 'notice' }, icon('info', 14), 'This file is not text, so it is not shown here. It is kept unchanged with its hash and can be saved elsewhere.'),
      el('div', { class: 'row' }, button('Save a copy…', () => saveCopy(v.id), { ic: 'export' })));
    return;
  }
  try {
    const r = await call('evidence.read', { id: v.id });
    if (!host || !selected || selected.id !== v.id) return;
    d.append(el('div', { class: 'row' },
      el('span', { class: 'faint', text: r.truncated ? 'Showing the first ' + fmtBytes(r.text.length) + ' of ' + fmtBytes(v.size) + '.' : 'The whole file, ' + fmtBytes(v.size) + '.' }),
      el('span', { class: 'grow' }), button('Copy', () => copyText(r.text, 'Text copied'), { small: true, ic: 'copy' }),
      button('Save a copy…', () => saveCopy(v.id), { small: true, ic: 'export' })),
      el('pre', { class: 'original selectable' + (S.prefs.code_wrap ? ' wrap' : ''), text: r.text }));
  } catch (e) { toastProblem(e); }
}

// ---------- Inspector ----------
function drawInspector() {
  if (!panel) return;
  clear(panel);
  const v = selected;
  if (!v) {
    panel.append(el('div', { class: 'insp-title' }, 'Evidence'),
      el('div', { class: 'insp-hint', text: list.items.length ? 'Select an item to see where it came from and its hash.' : 'Where each file came from, its hash and your notes appear here.' }));
    return;
  }
  panel.append(el('div', { class: 'insp-title' }, icon('evidence', 15), el('span', { class: 'ellipsis selectable', text: v.name, title: v.name })));
  const prov = el('dl', { class: 'kv' });
  const kv = (k, val, cls) => { if (val) prov.append(el('dt', { text: k }), el('dd', { class: 'selectable ' + (cls || ''), text: val })); };
  kv('Source', SOURCE[v.source] || v.source);
  kv('Came from', v.source_path, 'mono');
  kv('Added', fmtTime(v.imported));
  kv('File dated', v.modified ? fmtTime(v.modified) : '');
  kv('Size', fmtBytes(v.size) + ' (' + fmtNum(v.size) + ' bytes)');
  kv('Type', v.format_name);
  kv('Tool', v.tool ? v.tool + (v.tool_set ? ' (set by you)' : ' (named in the file)') : 'Not known');
  const verify = el('div');
  panel.append(inspSection('Provenance', [prov,
    el('div', { class: 'hash' }, el('div', { class: 'faint', text: 'SHA-256 of the original' }), el('div', { class: 'mono selectable', text: v.sha256 }),
      el('div', { class: 'row' }, button('Copy hash', () => copyText(v.sha256, 'Hash copied'), { small: true, ic: 'copy' }),
        button('Check the stored copy', async () => {
          try {
            const r = await call('evidence.verify', { id: v.id });
            set(verify, el('div', { class: 'notice ' + (r.ok ? 'ok' : 'danger') }, icon(r.ok ? 'check' : 'alert', 14),
              r.ok ? 'The stored copy still matches this hash.' : 'The stored copy has changed since it was imported. Its hash is now ' + r.sha256 + '.'));
          } catch (e) { toastProblem(e); }
        }, { small: true, ic: 'shield' }))), verify,
    el('div', { class: 'faint', text: 'The original is kept unchanged and read-only at:' }), el('div', { class: 'mono faint selectable', style: { 'overflow-wrap': 'anywhere' }, text: v.stored })], 'ev.prov'));

  const read = [];
  if (v.summary) read.push(el('div', { class: 'selectable', text: v.summary }));
  if (v.hosts) read.push(el('button', { class: 'textlink', text: 'Show its ' + fmtNum(v.hosts) + (v.hosts === 1 ? ' host' : ' hosts') + ' in Hosts', on: { click: () => publish('go', { route: 'hosts', params: { source: v.id } }) } }));
  if (v.parse_errors.length) read.push(el('div', { class: 'notice warn' }, icon('alert', 14), v.parse_errors.length + (v.parse_errors.length === 1 ? ' part' : ' parts') + ' of the file could not be read. Open the item to see which.'));
  if (!openId) read.push(el('div', { class: 'row' }, button('Open', () => open(v.id), { small: true }), v.text ? button('Discuss', () => discuss(v.id, !v.has_digest), { small: true, ic: 'chat' }) : null));
  panel.append(inspSection('Read from it', read, 'ev.read'));
  panel.append(inspSection('Notes' + (v.notes.length ? ' (' + v.notes.length + ')' : ''),
    noteList(v.notes, (text) => act('evidence.annotate', { id: v.id, text }), (note) => act('evidence.removeNote', { id: v.id, note })), 'ev.notes'));
}

// ---------- Actions ----------
function reportImport(res) {
  if (!res) return;
  const n = res.imported.length;
  if (n) toast(n === 1 ? 'Imported ' + res.imported[0].name : 'Imported ' + n + ' files', 'ok');
  for (const d of res.duplicates) toast(d.name + ' is already in Evidence (same SHA-256).', '', 5000);
  for (const p of res.problems) toast(p, 'danger', 7000);
  if (n === 1) { selectedId = res.imported[0].id; openId = null; }
  reload();
}

async function importDialog() {
  try { reportImport(await call('dialog.importEvidence', {})); } catch (e) { toastProblem(e); }
}
async function importPaths(paths) {
  if (!host || !paths || !paths.length) return;
  try { reportImport(await call('evidence.import', { paths })); } catch (e) { toastProblem(e); }
}

async function pasteDialog() {
  const name = el('input', { class: 'input', placeholder: 'For example: nmap output from the web server', spellcheck: 'false' });
  const text = el('textarea', { class: 'textarea mono', rows: 12, placeholder: 'Paste output here', spellcheck: 'false', 'data-autofocus': true });
  await dialog({
    title: 'Keep pasted text as evidence', wide: true,
    body: el('div', { class: 'col' }, field('Name', name), field('Text', text, 'The text is stored exactly as pasted, with its hash and the time.')),
    actions: [{ label: 'Cancel', value: null }, { label: 'Keep as evidence', kind: 'primary', run: async () => {
      if (!text.value.trim()) { text.focus(); return false; }
      try { const v = await call('evidence.paste', { name: name.value, text: text.value }); selectedId = v.id; toast('Kept as ' + v.name, 'ok'); reload(); }
      catch (e) { toastProblem(e); return false; }
    } }],
  });
}

async function discuss(id, original) {
  try {
    const a = await call('evidence.attach', { id, original });
    publish('go', { route: 'chat', params: { attach: [a] } });
  } catch (e) { toastProblem(e); }
}

async function rename(s) {
  const name = await promptText('Rename evidence', 'Name', s.name, 'Rename');
  if (!name) return;
  try { await call('evidence.rename', { id: s.id, name }); reload(); } catch (e) { toastProblem(e); }
}

async function setTool(s) {
  const tool = await promptText('Which tool produced this file?', 'Tool (leave empty to use what the file itself says)', s.tool || '', 'Save');
  if (tool === null) return;
  try { await call('evidence.setTool', { id: s.id, tool }); reload(); } catch (e) { toastProblem(e); }
}

async function saveCopy(id) {
  try { const path = await call('evidence.saveCopy', { id }); if (path) toast('Saved to ' + path, 'ok'); } catch (e) { toastProblem(e); }
}

async function remove(s) {
  const ok = await confirm('Delete this evidence?', '“' + s.name + '” and your notes on it will be removed from Aylmeri. Hosts and findings that came only from it will disappear from Hosts. The file you imported it from is not touched. This cannot be undone.');
  if (!ok) return;
  try {
    await call('evidence.delete', { id: s.id });
    if (selectedId === s.id) { selectedId = null; selected = null; openId = null; }
    reload();
  } catch (e) { toastProblem(e); }
}

// For the conversation screen: choose evidence to attach.
export async function pickEvidence(add) {
  let items;
  try { items = (await call('evidence.list', {})).items; } catch (e) { return toastProblem(e); }
  const chosen = await pick({
    title: 'Attach evidence', multi: true,
    items: items.filter(s => s.text).map(s => ({ id: s.id, label: s.name, meta: FORMAT(s.format) + ' · ' + fmtBytes(s.size) + (s.summary && (s.hosts || s.findings) ? ' · ' + s.summary : '') })),
    empty: 'There is no evidence yet. Import files in Evidence first.',
  });
  if (!chosen) return;
  const views = [];
  for (const id of chosen) {
    try { views.push(await call('evidence.attach', { id })); } catch (e) { toastProblem(e); }
  }
  add(views);
}
