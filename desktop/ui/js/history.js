// History: every task Aylmeri has run, with its steps, findings and
// integrity check. The record is read-only here; nothing is rewritten.
import { el, icon, clear, set, fmtNum, fmtTime, debounce, fmtDuration } from './dom.js';
import { call, on } from './bridge.js';
import { publish, ui, setUI, subscribe } from './state.js';
import { button, iconButton, contextMenu, openMenu, toast, toastProblem, copyText, searchInput, emptyState, inspSection, problemPanel, confirm } from './ui.js';
import { dataTable, sorted, nextSort, pageHead } from './parts.js';

let host = null, panel = null;
let rows = [];
let query = '';
let sort = null;
let selectedId = null;
let openId = null;
let detail = null;
let table = null;
const unsub = [];

const STATUS_CLS = { complete: 'ok', failed: 'danger', 'verification failed': 'danger', cancelled: 'warn', incomplete: 'warn', running: 'accent', unavailable: 'danger' };

export function statusBadge(status) {
  const label = status === 'verification failed' ? 'Verification failed' : status ? status[0].toUpperCase() + status.slice(1) : 'Unknown';
  return el('span', { class: 'badge ' + (STATUS_CLS[status] || ''), text: label });
}

export const historyView = {
  title: 'History',
  async mount(main, params = {}) {
    host = main;
    sort = ui('history.sort', { id: 'started', dir: -1 });
    openId = params.id || null;
    unsub.push(on('task.changed', debounce(reload, 120)), on('task.done', debounce(reload, 80)));
    await reload();
  },
  unmount() { for (const u of unsub.splice(0)) u && u(); host = null; table = null; },
  inspector(p) { panel = p; drawInspector(); },
  back() { if (openId) { openId = null; detail = null; draw(); return true; } return false; },
};

async function reload() {
  if (!host) return;
  try { rows = await call('task.list', { query }); } catch (e) { toastProblem(e); }
  publish('nav-counts', { history: { n: rows.length } });
  if (openId) {
    try { detail = await call('task.get', { id: openId }); }
    catch (e) { toastProblem(e); openId = null; detail = null; }
  } else {
    detail = null;
  }
  draw();
}

function draw() {
  if (!host) return;
  if (openId && detail) drawDetail(); else drawList();
  publish('inspector');
}

function shownRows() {
  const q = query.trim().toLowerCase();
  const list = !q ? rows : rows.filter(r => (r.id + ' ' + (r.task || '') + ' ' + (r.scope || '') + ' ' + (r.model || '') + ' ' + (r.status || '')).toLowerCase().includes(q));
  return sorted(list, sort, {
    started: r => new Date(r.started).getTime(),
    task: r => r.task || '',
    scope: r => r.scope || '',
    model: r => r.model || '',
    status: r => r.status || '',
    findings: r => (r.claims || 0) * 1e6 + (r.supported || 0),
    chain: r => r.chain_ok ? 1 : 0,
  });
}

function oneLine(s, n = 90) {
  s = String(s || '').split('<attached')[0].replace(/\s+/g, ' ').trim();
  return s.length > n ? s.slice(0, n) + '…' : s;
}

function drawList() {
  const head = el('div', { class: 'view-head' },
    el('h1', { text: 'History' }),
    el('span', { class: 'sub', text: rows.length ? fmtNum(rows.length) + (rows.length === 1 ? ' task' : ' tasks') : '' }),
    el('span', { class: 'grow' }),
    rows.length ? searchInput('Search tasks, scopes, models', debounce((v) => { query = v; reload(); }, 180), { value: query, style: { width: '240px' } }) : null);
  if (!rows.length) {
    table = null;
    set(host, el('div', { class: 'view' }, head, el('div', { class: 'view-body', style: { display: 'flex' } }, emptyState({
      glyph: 'history', title: 'No tasks yet',
      text: 'Tasks you run in a conversation are recorded here: every proposal, denial, approval, tool result and finding, with a hash chain you can check. Ordinary conversations are not tasks and stay in Chat.',
      actions: [button('Open Chat', () => publish('go', { route: 'chat', params: {} }), { kind: 'primary', ic: 'chat' })],
    }))));
    return;
  }
  table = dataTable([
    { id: 'started', label: 'Started', sort: true, cell: r => el('span', { class: 'nowrap', text: fmtTime(r.started) }) },
    { id: 'task', label: 'Task', sort: true, cls: 'wide', cell: r => r.err ? el('span', { class: 'faint', text: 'Unreadable record' }) : el('span', { class: 'selectable', title: r.task || '', text: oneLine(r.task, 110) }), title: r => r.task || '' },
    { id: 'scope', label: 'Scope', sort: true, cell: r => r.scope || null },
    { id: 'model', label: 'Model', sort: true, cell: r => r.model ? el('span', { class: 'mono', text: r.model }) : null },
    { id: 'status', label: 'Status', sort: true, cell: r => r.err ? el('span', { class: 'badge danger', title: r.err, text: 'Unreadable' }) : statusBadge(r.status) },
    { id: 'findings', label: 'Findings', sort: true, num: true, cell: r => r.claims ? el('span', { title: r.supported + ' matched to recorded evidence of ' + r.claims, text: r.supported + ' / ' + r.claims }) : null },
    { id: 'chain', label: 'Integrity', sort: true, cell: r => r.err ? null : (r.chain_ok ? el('span', { class: 'row', style: { gap: 'var(--s1)' } }, el('span', { class: 'dot ok' }), 'chain intact') : el('span', { class: 'badge danger', text: 'check failed' })) },
  ], {
    rows: shownRows(), key: r => r.id, sort, selected: selectedId,
    onSort: (id) => { sort = nextSort(sort, id, id === 'started' || id === 'findings' ? -1 : 1); setUI('history.sort', sort); table.update(shownRows(), sort); },
    onSelect: (r) => { selectedId = r.id; publish('inspector'); },
    onOpen: (r) => { if (!r.err) openTask(r.id); },
    menu: (e, r) => { selectedId = r.id; contextMenu(e, taskMenu(r)); },
    empty: () => 'No task matches “' + query + '”.',
  });
  set(host, el('div', { class: 'view' }, head, table));
}

function taskMenu(r) {
  return [
    { label: 'Open', icon: 'history', keys: 'Enter', run: () => openTask(r.id), disabled: !!r.err },
    { label: 'Verify integrity', icon: 'shield', run: () => verifyTask(r.id), disabled: !!r.err },
    { label: 'Replay recorded outputs', icon: 'refresh', run: () => replayTask(r.id), disabled: !!r.err },
    { sep: true },
    { label: 'Copy folder path', icon: 'copy', run: () => copyText(folderPath(r), 'Path copied') },
    { label: 'Open folder', icon: 'folder', run: () => openFolder(r.id), disabled: !!r.err },
  ];
}

function folderPath(r) { return r.dir || r.id; }

async function openTask(id) { openId = id; detail = null; await reload(); }

async function verifyTask(id) {
  try {
    const r = await call('task.verify', { id });
    if (r.ok) toast(r.detail || 'The record is intact', 'ok', 4500);
    else { toastProblem({ title: 'The record failed its integrity check', detail: r.detail }); }
    return r;
  } catch (e) { toastProblem(e); return null; }
}

async function replayTask(id) {
  try {
    toast('Replaying the recorded outputs…', '', 1800);
    const r = await call('task.replay', { id });
    if (r.problem) toast(r.problem, 'danger', 5000);
    if (r.id) { toast('Replay recorded as a new task', 'ok'); openTask(r.id); }
  } catch (e) { toastProblem(e); }
}

async function openFolder(id) {
  try { await call('task.reveal', { id }); } catch (e) { toastProblem(e); }
}

function drawDetail() {
  const d = detail;
  const head = pageHead('History', () => { openId = null; detail = null; draw(); }, oneLine(d.task, 80) || d.id,
    statusBadge(d.status),
    el('span', { class: 'grow' }),
    button('Verify integrity', async () => { const r = await verifyTask(d.id); if (r) { detail = await call('task.get', { id: d.id }).catch(() => detail); draw(); } }, { ic: 'shield' }),
    button('Replay', () => replayTask(d.id), { ic: 'refresh' }),
    iconButton('more', 'More actions', (e) => {
      const r = e.currentTarget.getBoundingClientRect();
      openMenu({ x: r.right, y: r.bottom + 4, alignRight: true }, [
        { label: 'Open folder', icon: 'folder', run: () => openFolder(d.id) },
        { label: 'Copy folder path', icon: 'copy', run: () => copyText(d.dir || d.id, 'Path copied') },
        { label: 'Copy timeline', icon: 'copy', run: () => copyText(d.timeline || '', 'Timeline copied') },
        { sep: true },
        { label: 'Draft a report from this task', icon: 'reports', run: () => publish('go', { route: 'reports', params: { fromTask: d.id } }) },
      ]);
    }));
  const body = el('div', { class: 'view-body' });
  const content = el('div', { class: 'detail' });

  const facts = el('dl', { class: 'kv wide' });
  const kv = (k, v, cls) => { if (v !== '' && v != null) facts.append(el('dt', { text: k }), el('dd', { class: 'selectable ' + (cls || ''), text: String(v) })); };
  kv('Record', d.id, 'mono');
  kv('Task given to the model', oneLine(d.task, 400));
  kv('Model', d.model, 'mono');
  kv('Scope', d.scope);
  kv('Started', fmtTime(d.started));
  if (d.detail) kv('Detail', d.detail);
  content.append(el('section', null, el('h2', { text: 'Summary' }), facts));

  if (d.status === 'verification failed' || d.status === 'failed') {
    content.append(el('div', { class: 'notice danger' }, icon('alert', 14), el('div', { class: 'selectable', text: d.detail || 'The task did not finish cleanly.' })));
  }
  if (d.verified) content.append(el('div', { class: 'notice ok' }, icon('shield', 14), 'The record passed its integrity check: the event chain is intact, every stored artifact matches its hash, and every finding matches a recorded observation.'));
  else if (d.verify_problem) content.append(el('div', { class: 'notice danger' }, icon('alert', 14), el('div', null, el('strong', { text: 'Integrity check failed. ' }), el('span', { class: 'selectable', text: d.verify_problem }))));

  const st = d.stats || {};
  const stats = el('dl', { class: 'kv wide' });
  const sk = (k, v) => stats.append(el('dt', { text: k }), el('dd', { class: 'selectable', text: String(v) }));
  sk('Model calls', st.model_calls || 0);
  sk('Tokens (prompt / output)', fmtNum(st.prompt_tokens || 0) + ' / ' + fmtNum(st.output_tokens || 0));
  sk('Tools run', st.tool_runs || 0);
  sk('Observations', st.observations || 0);
  sk('Proposals denied by scope', st.denied || 0);
  sk('Approved / rejected by you', (st.approved || 0) + ' / ' + (st.not_approved || 0));
  sk('Findings', (st.supported || 0) + ' matched of ' + (st.claims || 0));
  if (st.wall_ms) sk('Duration', fmtDuration(st.wall_ms));
  content.append(el('section', null, el('h2', { text: 'Details' }), stats));

  content.append(el('section', null, el('h2', { text: 'Findings (' + (d.findings || []).length + ')' }),
    el('p', { class: 'muted', text: 'Each finding is a typed claim the model made at the end. “Matched” means Aylmeri found the exact value, subject and evidence ID in a recorded observation. It does not make a claim complete or true outside that observation.' }),
    (d.findings || []).length ? el('div', { class: 'col' }, d.findings.map(f => el('div', { class: 'finding-card' },
      el('div', { class: 'row wrap' }, el('span', { class: 'badge ' + (f.supported ? 'ok' : 'warn'), text: f.supported ? 'Matched to evidence' : 'Not matched to evidence' }),
        el('span', { class: 'selectable', text: f.subject + ' ' + f.predicate + ' = ' + f.value })),
      f.evidence && f.evidence.length ? el('div', { class: 'faint mono selectable', text: f.evidence.join(', ') }) : null,
      f.error ? el('div', { class: 'faint', text: f.error }) : null)))
      : el('div', { class: 'faint', text: 'No findings were recorded for this task.' })));

  if (d.recorded_scope) {
    const sc = d.recorded_scope;
    const sf = el('dl', { class: 'kv wide' });
    const sv = (k, v) => sf.append(el('dt', { text: k }), el('dd', { class: 'selectable', text: String(v) }));
    sv('Name', sc.name);
    sv('Authorization', sc.authorization);
    sv('Targets', (sc.targets || []).join(', '));
    sv('Ports', (sc.ports || []).join(', '));
    sv('Tools', (sc.tools || []).join(', '));
    sv('Window', fmtTime(sc.not_before) + ' to ' + fmtTime(sc.not_after));
    content.append(el('section', null, el('h2', { text: 'Scope that was in force' }), sf));
  } else if (d.scope_problem) {
    content.append(el('div', { class: 'notice warn' }, icon('alert', 14), 'The stored scope copy could not be checked: ' + d.scope_problem));
  }

  const steps = el('div', { class: 'timeline' });
  for (const s of d.steps || []) {
    steps.append(el('div', { class: 'step' + (s.tag === 'DENY' || s.tag === 'TOOL ERROR' ? ' denied' : '') },
      el('span', { class: 'seq', text: '#' + s.seq }),
      el('span', { class: 'at mono', text: new Date(s.at).toLocaleTimeString('en-GB', { hour: '2-digit', minute: '2-digit', second: '2-digit' }) }),
      el('span', { class: 'tag tag-' + s.tag.toLowerCase().replace(/[^a-z]+/g, '-'), text: s.tag }),
      el('span', { class: 'line selectable', text: s.line })));
  }
  content.append(el('section', null, el('h2', { text: 'Timeline (' + (d.steps || []).length + ' events)' }),
    el('p', { class: 'muted', text: 'Every line is one recorded event. It is shown here as recorded and cannot be edited.' }),
    steps));
  body.append(content);
  set(host, el('div', { class: 'view' }, head, body));
}

function drawInspector() {
  if (!panel) return;
  clear(panel);
  if (openId && detail) {
    panel.append(el('div', { class: 'insp-title' }, icon('history', 15), el('span', { class: 'ellipsis selectable', text: detail.id, title: detail.id })));
    const s = [];
    s.push(el('div', { class: 'row wrap' }, statusBadge(detail.status), detail.verified ? el('span', { class: 'badge ok', text: 'integrity ok' }) : el('span', { class: 'badge danger', text: 'check failed' })));
    s.push(el('div', { class: 'faint', text: 'Started ' + fmtTime(detail.started) }));
    s.push(el('div', { class: 'row wrap' },
      button('Verify', async () => { await verifyTask(detail.id); }, { small: true, ic: 'shield' }),
      button('Replay', () => replayTask(detail.id), { small: true, ic: 'refresh' }),
      button('Open folder', () => openFolder(detail.id), { small: true, ic: 'folder' })));
    panel.append(inspSection('Record', s, 'hist.rec'));
    if (detail.recorded_scope) {
      const sc = detail.recorded_scope;
      panel.append(inspSection('Scope', [
        el('div', { class: 'selectable', text: sc.name }),
        el('div', { class: 'faint', text: 'Targets: ' + (sc.targets || []).join(', ') }),
        el('div', { class: 'faint', text: 'Ports: ' + (sc.ports || []).join(', ') }),
        el('div', { class: 'faint', text: 'Tools: ' + (sc.tools || []).join(', ') }),
        el('div', { class: 'faint', text: 'Window: ' + fmtTime(sc.not_before) + ' to ' + fmtTime(sc.not_after) }),
      ], 'hist.scope'));
    }
    if (detail.recorded_scope && detail.dir) {
      panel.append(inspSection('Location', [el('div', { class: 'mono faint selectable', style: { 'overflow-wrap': 'anywhere' }, text: detail.dir })], 'hist.dir'));
    }
    return;
  }
  const r = rows.find(x => x.id === selectedId);
  if (!r) {
    panel.append(el('div', { class: 'insp-title' }, 'History'),
      el('div', { class: 'insp-hint', text: rows.length ? 'Select a task to see its summary, or open it to read the full timeline.' : 'Tasks you run appear here with their steps and findings.' }));
    return;
  }
  panel.append(el('div', { class: 'insp-title' }, icon('history', 15), el('span', { class: 'ellipsis selectable', text: r.id, title: r.id })));
  const s = [];
  s.push(el('div', { class: 'row wrap' }, r.err ? el('span', { class: 'badge danger', text: 'Unreadable' }) : statusBadge(r.status),
    r.chain_ok ? el('span', { class: 'badge ok', text: 'chain intact' }) : null));
  if (r.err) s.push(el('div', { class: 'notice danger' }, icon('alert', 14), el('div', { class: 'selectable', text: r.err })));
  s.push(el('div', { class: 'faint', text: fmtTime(r.started) }));
  if (r.scope) s.push(el('div', { text: 'Scope: ' + r.scope }));
  if (r.model) s.push(el('div', { class: 'mono faint', text: r.model }));
  s.push(el('div', { class: 'row wrap' },
    button('Open', () => openTask(r.id), { small: true, ic: 'history' }),
    button('Verify', async () => { await verifyTask(r.id); }, { small: true, ic: 'shield' }),
    button('Replay', () => replayTask(r.id), { small: true, ic: 'refresh' })));
  panel.append(inspSection('Task', s, 'hist.row'));
}

// A "Draft report" jump from another screen passes {fromTask: id} to Reports.
export function taskOpenId() { return openId; }
