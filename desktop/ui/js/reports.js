// Reports: an editor for assessment reports and a comparison view for
// two imported assessments. Findings without an evidence reference are
// marked as unverified interpretations in every export.
import { el, icon, clear, set, fmtNum, fmtTime, debounce } from './dom.js';
import { call, on } from './bridge.js';
import { publish, subscribe, ui, setUI, S } from './state.js';
import { button, iconButton, contextMenu, openMenu, dialog, confirm, toast, toastProblem, copyText, searchInput, emptyState,
  inspSection, promptText, field, problemPanel } from './ui.js';
import { dataTable, sorted, nextSort, pageHead, pick, sevBadge } from './parts.js';

let host = null, panel = null;
let tab = 'reports';
let list = [];
let query = '';
let sort = null;
let selectedId = null;
let openId = null;
let report = null;
let state = null;          // editable copy of the open report
let dirty = false;
let table = null;
let findingsBox = null, notesBox = null;
let cmp = { left: null, right: null, result: null };
let compareBox = null;
const unsub = [];

const SEVERITIES = ['unrated', 'critical', 'high', 'medium', 'low', 'info'];

export const reportsView = {
  title: 'Reports',
  async mount(main, params = {}) {
    host = main;
    sort = ui('reports.sort', { id: 'updated', dir: -1 });
    openId = params.id || null;
    tab = params.compare ? 'compare' : 'reports';
    report = null; state = null; dirty = false;
    unsub.push(subscribe('reports.changed', debounce(() => { if (!openId) reload(); }, 100)));
    if (params.fromTask) { await startFromTask(params.fromTask); return; }
    await reload();
    if (params.new) newReport();
  },
  unmount() { for (const u of unsub.splice(0)) u && u(); host = null; table = null; findingsBox = null; notesBox = null; compareBox = null; },
  inspector(p) { panel = p; drawInspector(); },
  back() {
    if (openId) { openId = null; report = null; state = null; dirty = false; draw(); return true; }
    return false;
  },
};

async function reload() {
  if (!host) return;
  try { list = await call('reports.list', {}); } catch (e) { toastProblem(e); }
  publish('nav-counts', { reports: { n: list.length } });
  if (openId) {
    if (!dirty) {
      try { report = await call('reports.get', { id: openId }); state = clone(report); }
      catch (e) { toastProblem(e); openId = null; report = null; state = null; }
    }
  } else { report = null; state = null; }
  draw();
}

function clone(o) { return JSON.parse(JSON.stringify(o)); }

function draw() {
  if (!host) return;
  if (openId && state) drawEditor(); else drawList();
  publish('inspector');
}

// ---------- List ----------
function shownRows() {
  const q = query.trim().toLowerCase();
  const rows = !q ? list : list.filter(r => (r.title + ' ' + (r.task_id || '')).toLowerCase().includes(q));
  return sorted(rows, sort, { title: r => r.title.toLowerCase(), findings: r => r.findings * 1e6 + r.unverified, unverified: r => r.unverified, updated: r => new Date(r.updated).getTime() });
}

function drawList() {
  const head = el('div', { class: 'view-head' },
    el('h1', { text: 'Reports' }),
    el('span', { class: 'sub', text: list.length ? fmtNum(list.length) + (list.length === 1 ? ' report' : ' reports') : '' }),
    el('span', { class: 'grow' }),
    list.length ? searchInput('Search reports', debounce((v) => { query = v; table && table.update(shownRows(), sort); }, 120), { value: query, style: { width: '220px' } }) : null,
    button('New report…', newReport, { kind: 'primary', ic: 'plus' }));
  const tabs = el('div', { class: 'tabs', role: 'tablist' },
    el('button', { role: 'tab', 'aria-selected': String(tab === 'reports'), text: 'Reports', on: { click: () => { tab = 'reports'; draw(); } } }),
    el('button', { role: 'tab', 'aria-selected': String(tab === 'compare'), text: 'Compare assessments', on: { click: () => { tab = 'compare'; draw(); } } }));
  if (tab === 'compare') {
    set(host, el('div', { class: 'view' }, head, tabs, drawCompare()));
    return;
  }
  const body = el('div', { class: 'view-body', data: { role: 'reports-body' } });
  set(host, el('div', { class: 'view' }, head, tabs, body));
  if (!list.length) {
    table = null;
    body.style.display = 'flex';
    body.append(emptyState({
      glyph: 'reports', title: 'No reports yet',
      text: 'Write a report here, draft one from a recorded task with its evidence references already attached, or turn imported scanner findings into a starting point. You can edit everything before exporting to Markdown, HTML or PDF.',
      actions: [button('New report…', newReport, { kind: 'primary', ic: 'plus' }),
        button('Compare assessments', () => { tab = 'compare'; draw(); }, { ic: 'compare' })],
    }));
    return;
  }
  table = dataTable([
    { id: 'title', label: 'Title', sort: true, cls: 'wide', cell: r => el('span', { class: 'selectable', text: r.title }), title: r => r.title },
    { id: 'findings', label: 'Findings', sort: true, num: true, cell: r => r.findings ? fmtNum(r.findings) : el('span', { class: 'faint', text: '0' }) },
    { id: 'unverified', label: 'Unverified', sort: true, num: true, cell: r => r.unverified ? el('span', { class: 'badge warn', title: 'Findings with no evidence reference', text: fmtNum(r.unverified) }) : null },
    { id: 'updated', label: 'Updated', sort: true, cell: r => fmtTime(r.updated) },
  ], {
    rows: shownRows(), key: r => r.id, sort, selected: selectedId,
    onSort: (id) => { sort = nextSort(sort, id, id === 'updated' || id === 'findings' || id === 'unverified' ? -1 : 1); setUI('reports.sort', sort); table.update(shownRows(), sort); },
    onSelect: (r) => { selectedId = r.id; publish('inspector'); },
    onOpen: (r) => openReport(r.id),
    menu: (e, r) => { selectedId = r.id; contextMenu(e, [
      { label: 'Open', icon: 'reports', keys: 'Enter', run: () => openReport(r.id) },
      { sep: true },
      { label: 'Export Markdown…', icon: 'export', run: () => exportById(r.id, 'md') },
      { label: 'Export HTML…', icon: 'export', run: () => exportById(r.id, 'html') },
      { label: 'Export PDF…', icon: 'export', run: () => exportById(r.id, 'pdf') },
      { sep: true },
      { label: 'Delete', icon: 'trash', danger: true, run: () => deleteReport(r.id, r.title) },
    ]); },
    empty: () => 'No report matches “' + query + '”.',
  });
  body.append(table);
}

async function openReport(id) {
  if (dirty && !(await confirm('Discard unsaved changes?', 'The open report has changes that have not been saved.', 'Discard', 'danger'))) return;
  openId = id; report = null; state = null; dirty = false;
  await reload();
}

async function exportById(id, format) {
  try {
    const saved = await call('reports.export', { id, format });
    if (saved) toast('Saved to ' + saved, 'ok');
  } catch (e) { toastProblem(e); }
}

async function deleteReport(id, title) {
  if (!(await confirm('Delete this report?', '“' + title + '” will be removed. Evidence and task records are not affected.', 'Delete'))) return;
  try {
    await call('reports.delete', { id });
    if (openId === id) { openId = null; report = null; state = null; }
    if (selectedId === id) selectedId = null;
    toast('Report deleted', 'ok', 1500);
    await reload();
  } catch (e) { toastProblem(e); }
}

async function newReport() {
  const choice = await dialog({
    title: 'New report', icon: 'reports',
    body: el('p', { class: 'muted', text: 'Start from a blank report, or let Aylmeri assemble a draft from a recorded task or from imported evidence. Everything can be edited before you export.' }),
    actions: [
      { label: 'Cancel', value: null, focus: true },
      { label: 'From evidence…', value: 'evidence' },
      { label: 'From a task…', value: 'task' },
      { label: 'Blank report', kind: 'primary', value: 'blank' },
    ],
  });
  if (!choice) return;
  if (choice === 'blank') {
    const title = await promptText('New report', 'Title', 'Assessment report', 'Create report');
    if (!title) return;
    try { const saved = await call('reports.save', { title, findings: [] }); openId = saved.id; await reload(); }
    catch (e) { toastProblem(e); }
    return;
  }
  if (choice === 'task') {
    let tasks;
    try { tasks = await call('task.list', {}); } catch (e) { return toastProblem(e); }
    const ids = await pick({
      title: 'Choose a task to draft from', action: 'Use this task',
      items: tasks.filter(t => !t.err).map(t => ({ id: t.id, label: (t.task || t.id).split('<attached')[0].slice(0, 100), meta: (t.status || '') + ' · ' + (t.scope || '') + ' · ' + fmtTime(t.started) })),
      empty: 'No tasks recorded yet. Run a task in Chat first.',
    });
    if (!ids || !ids.length) return;
    await startFromTask(ids[0]);
    return;
  }
  if (choice === 'evidence') {
    const ids = await pickEvidence();
    if (!ids || !ids.length) return;
    try {
      const draft = await call('reports.fromEvidence', { ids });
      const title = await promptText('New report', 'Title', draft.title, 'Create report');
      if (!title) return;
      draft.title = title;
      const saved = await call('reports.save', draft);
      openId = saved.id; await reload();
      toast('Draft report created from ' + ids.length + ' evidence item(s)', 'ok');
    } catch (e) { toastProblem(e); }
  }
}

async function startFromTask(taskId) {
  try {
    const draft = await call('reports.fromTask', { id: taskId });
    const title = await promptText('New report from task', 'Title', draft.title, 'Create report');
    if (!title) { await reload(); return; }
    draft.title = title;
    const saved = await call('reports.save', draft);
    openId = saved.id; tab = 'reports'; dirty = false;
    toast('Report drafted from the task', 'ok');
    await reload();
  } catch (e) { toastProblem(e); await reload(); }
}

async function pickEvidence(multi = true, action = 'Use selected') {
  let items;
  try { items = (await call('evidence.list', {})).items; } catch (e) { toastProblem(e); return null; }
  return pick({
    title: multi ? 'Choose evidence' : 'Choose an evidence item', action, multi,
    items: items.map(s => ({ id: s.id, label: s.name, meta: (s.tool ? s.tool + ' · ' : '') + (s.summary || s.format || '') })),
    empty: 'There is no evidence yet. Import files in Evidence first.',
  });
}

// ---------- Editor ----------
function drawEditor() {
  const status = el('span', { class: 'badge', text: dirty ? 'unsaved changes' : 'saved' });
  const head = pageHead('Reports', async () => { if (dirty && !(await confirm('Discard unsaved changes?', 'The report has changes that have not been saved.', 'Discard', 'danger'))) return; openId = null; report = null; state = null; dirty = false; draw(); }, state.title || 'Untitled report',
    status, el('span', { class: 'grow' }),
    button('Preview', previewReport, { ic: 'eye' }),
    button('Export', (e) => {
      const r = e.currentTarget.getBoundingClientRect();
      openMenu({ x: r.right, y: r.bottom + 4, alignRight: true }, [
        { head: 'Save the report as' },
        { label: 'Markdown (.md)', icon: 'export', run: () => exportOpen('md') },
        { label: 'HTML page (.html)', icon: 'export', run: () => exportOpen('html') },
        { label: 'PDF document (.pdf)', icon: 'export', run: () => exportOpen('pdf') },
      ]);
    }, { ic: 'export' }),
    button('Save', () => saveOpen(), { kind: 'primary', ic: 'check' }),
    iconButton('more', 'More actions', (e) => {
      const r = e.currentTarget.getBoundingClientRect();
      openMenu({ x: r.right, y: r.bottom + 4, alignRight: true }, [
        { label: 'Duplicate report', icon: 'copy', run: duplicateOpen },
        { label: 'Copy as Markdown', icon: 'copy', run: async () => { const md = await previewText('md'); if (md !== null) copyText(md, 'Markdown copied'); } },
        { sep: true },
        { label: 'Delete report', icon: 'trash', danger: true, run: () => report.id && deleteReport(report.id, state.title) },
      ]);
    }));
  const form = el('div', { class: 'report-editor' });
  const titleInput = el('input', { class: 'input report-title', value: state.title || '', placeholder: 'Report title', 'aria-label': 'Report title' });
  bindInput(titleInput, () => { state.title = titleInput.value; return true; });
  const ta = (label, key, rows = 4, hint) => {
    const t = el('textarea', { class: 'textarea', rows, placeholder: label });
    t.value = state[key] || '';
    bindInput(t, () => { state[key] = t.value; return true; });
    return field(label, t, hint);
  };
  form.append(
    field('Title', titleInput),
    ta('Executive summary', 'summary', 5, 'The short version for someone who will not read further: what was assessed, what matters most, and what to do about it.'),
    ta('Assessment scope', 'scope', 4, 'What was authorized and what was actually covered.'),
    ta('Methodology', 'methodology', 4, 'How the information was gathered, and what checked it.'),
    ta('Observations', 'observations', 4, 'What was seen, with evidence references. Keep observation separate from interpretation.'));

  findingsBox = el('div', { class: 'col' });
  form.append(el('div', { class: 'field' },
    el('label', { text: 'Security findings' }),
    el('div', { class: 'hint', text: 'A finding with at least one evidence reference is exported as supported by cited evidence. A finding with none is exported as an unverified interpretation.' }),
    findingsBox,
    el('div', { class: 'row' }, button('Add finding', () => { state.findings.push({ id: '', title: '', severity: 'unrated', description: '', recommendation: '', evidence: [] }); markDirty(); paintFindings(); }, { ic: 'plus', small: true }))));

  form.append(
    ta('Risk explanation', 'risk', 4, 'Why the findings matter in this environment.'),
    ta('Remediation recommendations', 'remediation', 4, 'What to change, in order of what to do first.'),
    ta('Limitations', 'limitations', 3, 'What was not tested, what could not be confirmed, and what the reader should not assume.'));

  notesBox = el('div', { class: 'col' });
  form.append(el('div', { class: 'field' }, el('label', { text: 'Annotations' }),
    el('div', { class: 'hint', text: 'Notes for reviewers and for yourself. They are kept with the report and exported at the end.' }),
    notesBox));
  paintFindings(); paintNotes();
  const body = el('div', { class: 'view-body' });
  body.append(form);
  set(host, el('div', { class: 'view' }, head, body));
  if (openId) status.classList.toggle('accent', false);
}

function bindInput(input, apply) {
  input.addEventListener('input', () => { apply(); markDirty(); });
}
function markDirty() {
  dirty = true;
  const b = host && host.querySelector('.view-head .badge');
  if (b) { b.textContent = 'unsaved changes'; b.className = 'badge warn'; }
  publish('inspector');
}

function evidenceRefs(f) {
  return (f.evidence || []).map(x => String(x).trim()).filter(Boolean);
}

function paintFindings() {
  if (!findingsBox) return;
  clear(findingsBox);
  if (!state.findings.length) {
    findingsBox.append(el('div', { class: 'faint', text: 'No findings yet. Add one, or draft a report from a task or from evidence.' }));
    return;
  }
  state.findings.forEach((f, idx) => {
    if (!SEVERITIES.includes(f.severity)) f.severity = 'unrated';
    const status = el('span', { class: 'badge ' + (evidenceRefs(f).length ? 'ok' : 'warn') });
    const paintStatus = () => {
      const backed = evidenceRefs(f).length > 0;
      status.className = 'badge ' + (backed ? 'ok' : 'warn');
      status.textContent = backed ? 'Supported by cited evidence' : 'Unverified interpretation';
      status.title = backed ? 'This finding lists at least one evidence reference.' : 'No evidence reference is linked. Exports mark it as an unverified interpretation.';
    };
    paintStatus();
    const title = el('input', { class: 'input', value: f.title || '', placeholder: 'Finding title' });
    title.addEventListener('input', () => { f.title = title.value; markDirty(); });
    const sev = el('select', { class: 'select' }, SEVERITIES.map(s => el('option', { value: s, text: s === 'unrated' ? 'Severity: unrated' : s, selected: s === f.severity })));
    sev.addEventListener('change', () => { f.severity = sev.value; markDirty(); });
    const refs = el('input', { class: 'input mono', value: (f.evidence || []).join(', '), placeholder: 'Evidence IDs or names, comma separated', spellcheck: 'false' });
    const setRefs = (list) => { f.evidence = list; refs.value = list.join(', '); paintStatus(); markDirty(); };
    refs.addEventListener('input', () => { f.evidence = refs.value.split(',').map(x => x.trim()).filter(Boolean); paintStatus(); markDirty(); });
    const linkBtn = button('Link evidence…', async () => {
      const ids = await pickEvidence(true, 'Link selected');
      if (!ids || !ids.length) return;
      let items;
      try { items = (await call('evidence.list', {})).items; } catch (e) { return toastProblem(e); }
      const next = [...(f.evidence || [])];
      for (const id of ids) {
        const it = items.find(x => x.id === id);
        const ref = id + (it ? ' (' + it.name + ')' : '');
        if (!next.some(x => x === id || x.startsWith(id + ' '))) next.push(ref);
      }
      setRefs(next);
    }, { small: true, ic: 'evidence' });
    const desc = el('textarea', { class: 'textarea', rows: 3, placeholder: 'What was found, and how it shows' });
    desc.value = f.description || '';
    desc.addEventListener('input', () => { f.description = desc.value; markDirty(); });
    const rec = el('textarea', { class: 'textarea', rows: 2, placeholder: 'Recommendation for this finding (optional)' });
    rec.value = f.recommendation || '';
    rec.addEventListener('input', () => { f.recommendation = rec.value; markDirty(); });
    const box = el('div', { class: 'finding-edit' },
      el('div', { class: 'finding-edit-head' },
        el('strong', { text: 'Finding ' + (idx + 1) }), status, el('span', { class: 'grow' }),
        button('Remove', () => { state.findings.splice(idx, 1); markDirty(); paintFindings(); }, { small: true, kind: 'ghost', ic: 'trash' })),
      field('Title', title),
      el('div', { class: 'grid2' }, field('Severity', sev), field('Evidence references', el('div', { class: 'row' }, refs, linkBtn))),
      field('Description', desc),
      field('Recommendation', rec));
    findingsBox.append(box);
  });
}

function paintNotes() {
  if (!notesBox) return;
  clear(notesBox);
  const notes = state.notes || [];
  for (const n of notes) {
    notesBox.append(el('div', { class: 'note' },
      el('div', { class: 'selectable text', text: n.text }),
      el('div', { class: 'row meta' }, el('span', { class: 'faint', text: fmtTime(n.at) }), el('span', { class: 'grow' }),
        iconButton('trash', 'Remove this annotation', () => { state.notes = state.notes.filter(x => x !== n); markDirty(); paintNotes(); }, { small: true }))));
  }
  const input = el('textarea', { class: 'textarea', rows: 2, placeholder: 'Add an annotation' });
  notesBox.append(input, el('div', { class: 'row' }, el('span', { class: 'grow' }),
    button('Add annotation', () => {
      const text = input.value.trim();
      if (!text) return input.focus();
      state.notes = [...(state.notes || []), { id: '', at: new Date().toISOString(), text }];
      markDirty(); paintNotes();
    }, { small: true })));
}

function payload() {
  return {
    ...report, id: report ? report.id : '', title: state.title || '', summary: state.summary || '', scope: state.scope || '',
    methodology: state.methodology || '', observations: state.observations || '', risk: state.risk || '', remediation: state.remediation || '',
    limitations: state.limitations || '', findings: state.findings || [], notes: state.notes || [],
  };
}

async function saveOpen(showToast = true) {
  if (!String(state.title || '').trim()) { toastProblem({ title: 'Give the report a title', detail: 'The title is used for the file name when you export.' }); return null; }
  try {
    const saved = await call('reports.save', payload());
    report = saved; state = clone(saved); openId = saved.id; dirty = false;
    if (showToast) toast('Report saved', 'ok', 1500);
    const b = host && host.querySelector('.view-head .badge');
    if (b) { b.textContent = 'saved'; b.className = 'badge'; }
    if (host) { const h = host.querySelector('.view-head h1'); if (h) h.textContent = saved.title; }
    publish('inspector');
    return saved;
  } catch (e) { toastProblem(e); return null; }
}

async function previewText(format) {
  try {
    const r = await call('reports.preview', { report: payload(), format });
    return r.text;
  } catch (e) { toastProblem(e); return null; }
}

async function previewReport() {
  const md = await previewText('md');
  if (md === null) return;
  dialog({ title: 'Preview of the Markdown export', wide: true,
    body: el('pre', { class: 'original wrap selectable', style: { 'max-height': '62vh' }, text: md }),
    actions: [{ label: 'Close', kind: 'primary' }] });
}

async function exportOpen(format) {
  const saved = await saveOpen(false);
  if (!saved) return;
  await exportById(saved.id, format);
}

async function duplicateOpen() {
  const saved = await saveOpen(false);
  if (!saved) return;
  const copy = clone(saved);
  copy.id = ''; copy.title = saved.title + ' (copy)'; copy.created = ''; copy.updated = '';
  try { const n = await call('reports.save', copy); openId = n.id; await reload(); toast('Report duplicated', 'ok', 1500); }
  catch (e) { toastProblem(e); }
}

// ---------- Compare assessments ----------
function drawCompare() {
  const wrap = el('div', { class: 'view-body' });
  const page = el('div', { class: 'detail compare' });
  const sideBox = (which) => {
    const box = el('div', { class: 'compare-side' });
    const paint = (chosen) => {
      clear(box);
      box.append(el('div', { class: 'faint', text: which === 'left' ? 'Earlier assessment' : 'Later assessment' }));
      if (chosen) {
        box.append(el('div', { class: 'name selectable', text: chosen.name }),
          el('div', { class: 'faint', text: (chosen.tool ? chosen.tool + ' · ' : '') + (chosen.format || '') + (chosen.imported ? ' · ' + fmtTime(chosen.imported) : '') }),
          el('div', { class: 'faint', text: chosen.summary || '' }));
      } else {
        box.append(el('div', { class: 'faint', text: 'No assessment chosen yet.' }));
      }
      box.append(button(chosen ? 'Change…' : 'Choose an assessment…', async () => {
        const ids = await pickEvidence(false, 'Use this assessment');
        if (!ids || !ids.length) return;
        let items;
        try { items = (await call('evidence.list', {})).items; } catch (e) { return toastProblem(e); }
        cmp[which] = ids[0];
        sideCache[which] = items.find(x => x.id === ids[0]);
        cmp.result = null;
        paint(sideCache[which]);
        paintCompare();
      }, { small: true, ic: 'evidence' }));
    };
    paint(sideCache[which]);
    return box;
  };
  const sideCache = { left: null, right: null };
  compareBox = el('div', { class: 'compare-result col' });
  const paintCompare = () => {
    clear(compareBox);
    if (cmp.result) compareBox.append(renderCompare(cmp.result));
    else if (cmp.left && cmp.right && cmp.left === cmp.right) compareBox.append(el('div', { class: 'notice warn' }, icon('alert', 14), 'Choose two different items to compare.'));
  };
  page.append(
    el('p', { class: 'caption', text: 'Compare two imported assessments, for example two Nmap or Nessus exports taken at different times. Aylmeri compares what the files themselves report: hosts, open ports, observed services and scanner findings. For plain text and configuration files it lists the lines that differ. It infers no relationship and fills in no gaps.' }),
    el('div', { class: 'compare-grid' }, sideBox('left'), sideBox('right')),
    el('div', { class: 'row' },
      button('Compare', async () => {
        if (!cmp.left || !cmp.right) return;
        try {
          cmp.result = await call('assessments.compare', { left: cmp.left, right: cmp.right });
          paintCompare();
        } catch (e) { toastProblem(e); }
      }, { kind: 'primary', ic: 'compare' }),
      button('Clear', () => { cmp = { left: null, right: null, result: null }; sideCache.left = sideCache.right = null; draw(); }, { kind: 'ghost' })),
    compareBox);
  wrap.append(page);
  paintCompare();
  return wrap;
}

function renderCompare(c) {
  const wrap = el('div', { class: 'col compare-out' });
  const section = (title, count, body) => el('section', { class: 'compare-section' },
    el('h2', null, title, el('span', { class: 'faint', text: ' (' + count + ')' })), body);
  wrap.append(el('div', { class: 'row wrap' }, chip('Left', c.left.name), icon('right', 14), chip('Right', c.right.name)));
  for (const n of c.notes || []) wrap.append(el('div', { class: 'notice' }, icon('info', 14), el('div', { class: 'selectable', text: n })));
  wrap.append(el('div', { class: 'compare-counts' },
    stat('New hosts', c.new_hosts.length), stat('No longer reported', c.removed_hosts.length),
    stat('New open ports', c.new_ports.length), stat('Ports no longer open', c.closed_ports.length),
    stat('Changed services', c.changed_services.length), stat('New findings', c.new_findings.length),
    stat('Findings resolved', c.resolved_findings.length)));
  const addSection = (node) => { if (node) wrap.append(node); };
  addSection(listSection('New hosts', c.new_hosts, h => el('span', { class: 'mono', text: h })));
  addSection(listSection('Hosts no longer reported', c.removed_hosts, h => el('span', { class: 'mono', text: h })));
  addSection(listSection('Newly open ports', c.new_ports, p => portDelta(p)));
  addSection(listSection('Ports no longer open', c.closed_ports, p => portDelta(p)));
  addSection(listSection('Changed services', c.changed_services, p => portDelta(p)));
  addSection(listSection('New findings', c.new_findings, f => findingDelta(f)));
  addSection(listSection('Findings no longer reported', c.resolved_findings, f => findingDelta(f)));
  if (c.text) {
    if (!c.text.comparable) wrap.append(el('div', { class: 'notice' }, icon('info', 14), 'One of the items is not readable as text, so a line comparison is not available.'));
    else if (c.text.identical) wrap.append(el('div', { class: 'notice ok' }, icon('check', 14), 'The two text files are identical.'));
    else {
      const t = el('section', { class: 'compare-section' });
      t.append(el('h2', { text: 'Lines that differ' }),
        el('p', { class: 'muted', text: 'Shown as sets of lines: ' + c.text.added_count + ' line(s) appear only on the right, ' + c.text.removed_count + ' only on the left.' + (c.text.truncated ? ' Only the first 200 of each are listed.' : '') }));
      if ((c.text.added || []).length) {
        t.append(el('div', { class: 'faint', text: 'Only on the right' }), el('pre', { class: 'original wrap diff added selectable', text: c.text.added.map(l => '+ ' + l).join('\n') }));
      }
      if ((c.text.removed || []).length) {
        t.append(el('div', { class: 'faint', text: 'Only on the left' }), el('pre', { class: 'original wrap diff removed selectable', text: c.text.removed.map(l => '- ' + l).join('\n') }));
      }
      wrap.append(t);
    }
  }
  return wrap;
}

function chip(label, text) {
  return el('span', { class: 'chip' }, el('span', { class: 'faint', text: label + ':' }), el('span', { class: 'ellipsis', text }));
}
function stat(label, n) {
  return el('div', { class: 'stat' + (n ? ' on' : '') }, el('strong', { text: String(n) }), el('span', { text: label }));
}
function listSection(title, items, render) {
  if (!items || !items.length) return null;
  return el('section', { class: 'compare-section' },
    el('h2', null, title, el('span', { class: 'faint', text: ' (' + items.length + ')' })),
    el('div', { class: 'compare-list' }, items.map(x => el('div', { class: 'compare-row selectable' }, render(x)))));
}
function portDelta(p) {
  return el('div', { class: 'row wrap' }, el('span', { class: 'mono', text: p.host + ' ' + p.port + '/' + p.proto }),
    p.before ? el('span', { class: 'faint', text: 'was: ' + p.before }) : null,
    p.after ? el('span', { text: 'now: ' + p.after }) : null);
}
function findingDelta(f) {
  return el('div', { class: 'row wrap' }, sevBadge(f.severity || 'info'), el('span', { class: 'selectable', text: f.title }),
    f.host ? el('span', { class: 'mono faint', text: f.host + (f.port ? ':' + f.port : '') }) : null,
    (f.cves || []).length ? el('span', { class: 'mono faint', text: f.cves.join(', ') }) : null);
}

// ---------- Inspector ----------
function drawInspector() {
  if (!panel) return;
  clear(panel);
  if (openId && state) {
    const backed = (state.findings || []).filter(f => evidenceRefs(f).length).length;
    const unverified = (state.findings || []).length - backed;
    panel.append(el('div', { class: 'insp-title' }, icon('reports', 15), el('span', { class: 'ellipsis selectable', text: state.title || 'Untitled report' })));
    const s = [];
    s.push(el('div', { class: 'row wrap' }, el('span', { class: 'badge ' + (dirty ? 'warn' : ''), text: dirty ? 'unsaved changes' : 'saved' })));
    s.push(el('div', { text: fmtNum(backed) + ' evidence-backed finding(s)' }));
    if (unverified) s.push(el('div', { class: 'notice warn' }, icon('alert', 14), el('div', null, unverified + ' finding(s) have no evidence reference. They are exported as unverified interpretations.')));
    s.push(el('div', { class: 'faint', text: 'Findings without an evidence reference are never presented as fact in an export.' }));
    s.push(el('div', { class: 'row wrap' },
      button('Save', () => saveOpen(), { small: true, ic: 'check' }),
      button('Preview', previewReport, { small: true }),
      button('Markdown', () => exportOpen('md'), { small: true, ic: 'export' }),
      button('HTML', () => exportOpen('html'), { small: true, ic: 'export' }),
      button('PDF', () => exportOpen('pdf'), { small: true, ic: 'export' })));
    panel.append(inspSection('Report', s, 'report.info'));
    return;
  }
  if (tab === 'compare') {
    panel.append(el('div', { class: 'insp-title' }, 'Compare assessments'),
      el('div', { class: 'insp-hint', text: 'Pick two evidence items. The comparison lists only differences the files report; it does not guess why they changed.' }));
    return;
  }
  const r = list.find(x => x.id === selectedId);
  if (!r) {
    panel.append(el('div', { class: 'insp-title' }, 'Reports'), el('div', { class: 'insp-hint', text: list.length ? 'Select a report to see its summary, or open it to edit.' : 'Reports you write are kept here as ordinary files you can export.' }));
    return;
  }
  panel.append(el('div', { class: 'insp-title' }, icon('reports', 15), el('span', { class: 'ellipsis selectable', text: r.title })));
  const s = [];
  s.push(el('div', { class: 'faint', text: 'Updated ' + fmtTime(r.updated) }));
  s.push(el('div', { text: fmtNum(r.findings) + ' finding(s)' + (r.unverified ? ', ' + r.unverified + ' unverified' : '') }));
  s.push(el('div', { class: 'row wrap' },
    button('Open', () => openReport(r.id), { small: true, ic: 'reports' }),
    button('Markdown', () => exportById(r.id, 'md'), { small: true, ic: 'export' }),
    button('HTML', () => exportById(r.id, 'html'), { small: true, ic: 'export' }),
    button('PDF', () => exportById(r.id, 'pdf'), { small: true, ic: 'export' })));
  panel.append(inspSection('Report', s, 'report.row'));
}
