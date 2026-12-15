// Tasks in the conversation: the scope button and Chat/Task switch in the
// composer, the task card with its approval prompt, and the inspector
// sections for scope and task status.
import { el, icon, clear, set, fmtNum, fmtTime, fmtDuration, fmtClock } from './dom.js';
import { call } from './bridge.js';
import { S, publish } from './state.js';
import { button, iconButton, toast, toastProblem, inspSection, dialog, problemPanel, copyText } from './ui.js';
import { extras } from './extras.js';
import { pickScope, scopeDialog, scopeFacts } from './scopes.js';

let activeApi = null;
let scopeBtn = null, chatBtn = null, taskBtn = null;
let draftScope = null;
const scopeCache = new Map();

const scopeName = (id) => (scopeCache.get(id) || {}).name || id || '';

async function loadScopes() {
  try {
    const list = await call('scopes.list', {});
    for (const s of list) scopeCache.set(s.id, s);
  } catch (e) { /* cache is a convenience */ }
}

function currentScope(conv) {
  if (conv) {
    if (!conv.scope) return null;
    const cached = scopeCache.get(conv.scope);
    return cached ? { id: cached.id, name: cached.name, ...cached } : { id: conv.scope, name: conv.scope };
  }
  return draftScope;
}

function updateControls() {
  if (!activeApi) return;
  const conv = activeApi.conv();
  if (conv) draftScope = null;
  const scope = currentScope(conv);
  const mode = activeApi.taskMode();
  if (scopeBtn) {
    set(scopeBtn, icon('shield', 13), el('span', { class: 'ellipsis', text: scope ? scope.name : 'No scope' }), icon('down', 11));
    scopeBtn.title = scope ? 'Scope for tasks: ' + scope.name + '. Click to change or edit it.' : 'Choose a scope for tasks. Click to choose or create one.';
    scopeBtn.classList.toggle('set', !!scope);
  }
  if (chatBtn) chatBtn.setAttribute('aria-pressed', String(!mode));
  if (taskBtn) {
    taskBtn.setAttribute('aria-pressed', String(mode));
    taskBtn.classList.toggle('needs-scope', !scope);
    taskBtn.title = scope ? 'Run this message as a task inside the scope' : 'A task needs a scope first. Click to choose one.';
  }
}

// applyScope records the chosen scope on the conversation (or holds it
// for the next one).
async function applyScope(conv, picked) {
  if (picked) scopeCache.set(picked.id, picked);
  if (conv) {
    const view = await call('chat.setScope', { id: conv.id, scope: picked ? picked.id : '' });
    const api = activeApi;
    if (api && api.setConv) api.setConv(view);
    return view;
  }
  draftScope = picked;
  return null;
}

async function chooseScope({ wantTask = false } = {}) {
  if (!activeApi) return;
  const conv = activeApi.conv();
  const picked = await pickScope(currentScope(conv) ? currentScope(conv).id : '');
  if (picked === undefined) return;
  try {
    await applyScope(conv, picked);
    if (picked && wantTask) activeApi.setTaskMode(true);
    if (!picked && activeApi.taskMode()) activeApi.setTaskMode(false);
    updateControls();
    publish('inspector');
  } catch (e) { toastProblem(e); }
}

function composerTools(chatApi) {
  activeApi = chatApi;
  const conv = chatApi.conv();
  if (conv) draftScope = null;
  loadScopes().then(() => { updateControls(); publish('inspector'); });
  scopeBtn = el('button', { class: 'chip scope-chip', type: 'button', on: { click: () => chooseScope() } });
  chatBtn = el('button', { type: 'button', text: 'Chat', on: { click: () => { activeApi.setTaskMode(false); updateControls(); } } });
  taskBtn = el('button', { type: 'button', text: 'Task', on: { click: () => {
    const c = activeApi.conv();
    if (!currentScope(c)) { chooseScope({ wantTask: true }); return; }
    activeApi.setTaskMode(true); updateControls();
  } } });
  const seg = el('div', { class: 'segmented mode-seg', role: 'group', 'aria-label': 'Message mode' }, chatBtn, taskBtn);
  updateControls();
  return el('span', { class: 'row composer-scope', style: { gap: 'var(--s1)' } }, scopeBtn, seg);
}

function statusBadge(status) {
  const map = {
    running: { label: 'Running', cls: 'accent', spin: true },
    complete: { label: 'Complete', cls: 'ok' },
    failed: { label: 'Failed', cls: 'danger' },
    cancelled: { label: 'Cancelled', cls: 'warn' },
    'verification failed': { label: 'Verification failed', cls: 'danger' },
    incomplete: { label: 'Incomplete', cls: 'warn' },
    unavailable: { label: 'Unavailable', cls: 'danger' },
  };
  const m = map[status] || { label: status || 'Unknown', cls: '' };
  return el('span', { class: 'badge ' + m.cls, text: m.label });
}

async function decide(taskId, hash, decision, buttons) {
  for (const b of buttons) b.disabled = true;
  try {
    await call('task.decide', { id: taskId, action_hash: hash, decision });
    toast(decision === 'allowed-once' ? 'Approved once' : 'Action rejected', decision === 'allowed-once' ? 'ok' : '', 1600);
  } catch (e) {
    for (const b of buttons) b.disabled = false;
    toastProblem(e);
  }
}

function taskCard(t, m) {
  const card = el('div', { class: 'task-card' + (t.active ? ' active' : ''), data: { task: t.id || '' } });
  const head = el('div', { class: 'task-head' },
    el('span', { class: 'task-kind' }, icon('task', 15), 'Task'),
    statusBadge(t.status),
    t.model ? el('span', { class: 'faint mono', text: t.model }) : null,
    t.scope ? el('span', { class: 'faint', text: 'scope ' + t.scope }) : null,
    el('span', { class: 'grow' }),
    m && m.created ? el('span', { class: 'faint', text: fmtTime(m.created) }) : null);
  card.append(head);
  if (t.detail && (t.status === 'failed' || t.status === 'verification failed' || t.status === 'unavailable')) {
    card.append(el('div', { class: 'notice danger' }, icon('alert', 14), el('div', { class: 'selectable', text: t.detail })));
  }
  if (t.last) card.append(el('div', { class: 'task-last selectable', text: t.last }));
  const s = t.stats || {};
  const bits = [];
  if (s.model_calls) bits.push('model calls ' + fmtNum(s.model_calls));
  if (s.tool_runs) bits.push('tools run ' + fmtNum(s.tool_runs));
  if (s.observations) bits.push('observations ' + fmtNum(s.observations));
  if (s.denied) bits.push('denied ' + fmtNum(s.denied));
  if (s.approved || s.not_approved) bits.push('approved ' + fmtNum(s.approved) + (s.not_approved ? ' · rejected ' + fmtNum(s.not_approved) : ''));
  if (s.claims) bits.push('findings ' + fmtNum(s.supported) + '/' + fmtNum(s.claims) + ' matched');
  if (s.wall_ms) bits.push(fmtDuration(s.wall_ms));
  if (bits.length) card.append(el('div', { class: 'task-stats', text: bits.join(' · ') }));

  if ((t.findings || []).length) {
    const list = el('div', { class: 'task-findings' });
    for (const f of t.findings) {
      list.append(el('div', { class: 'task-finding' },
        el('span', { class: 'badge ' + (f.supported ? 'ok' : 'warn'), text: f.supported ? 'Matched to evidence' : 'Not matched to evidence' }),
        el('span', { class: 'selectable', text: f.subject + ' ' + f.predicate + ' = ' + f.value }),
        f.evidence && f.evidence.length ? el('span', { class: 'mono faint', title: 'Evidence ID in the task record', text: f.evidence[0].slice(0, 12) + '…' }) : null,
        f.error ? el('div', { class: 'faint', text: f.error }) : null));
    }
    card.append(list);
  }

  if (t.pending) {
    const p = t.pending;
    const taskId = p.task_id || t.id;
    const approveBtn = button('Allow once', () => {}, { kind: 'primary' });
    const rejectBtn = button('Reject', () => {}, { kind: 'danger' });
    approveBtn.addEventListener('click', () => decide(taskId, p.action_hash, 'allowed-once', [approveBtn, rejectBtn]));
    rejectBtn.addEventListener('click', () => decide(taskId, p.action_hash, 'rejected', [approveBtn, rejectBtn]));
    card.append(el('div', { class: 'approval', role: 'group', 'aria-label': 'Approval needed' },
      el('div', { class: 'approval-head' }, icon('shield', 15), el('strong', { text: 'Approval needed' }),
        el('span', { class: 'faint mono', text: 'tool call ' + p.tool_calls + ' of ' + p.max_tools })),
      el('div', { class: 'approval-action selectable', text: p.description }),
      el('div', { class: 'faint', text: 'Aylmeri checked this against the scope. Nothing has been sent yet. Approval applies to this exact action only.' }),
      el('div', { class: 'row' }, rejectBtn, approveBtn, el('span', { class: 'grow' }),
        el('span', { class: 'faint mono', title: 'Approval binding hash', text: p.action_hash.slice(0, 16) + '…' }))));
  }

  const foot = el('div', { class: 'task-foot' });
  if (t.active) {
    foot.append(button('Stop task', async () => {
      try { await call('task.cancel', { id: t.id }); toast('Stopping…', '', 1200); } catch (e) { toastProblem(e); }
    }, { small: true, ic: 'stop' }));
  } else if (t.id) {
    foot.append(
      button('Open in History', () => publish('go', { route: 'history', params: { id: t.id } }), { small: true, ic: 'history' }),
      button('Draft report', () => publish('go', { route: 'reports', params: { fromTask: t.id } }), { small: true, ic: 'reports' }));
  }
  if (foot.childNodes.length) card.append(foot);
  return card;
}

function taskMessage(m) {
  return el('div', { class: 'msg task', data: { id: m.id } }, m.task ? taskCard(m.task, m) : el('div', { class: 'task-card' }, el('div', { class: 'faint', text: 'This task record is no longer available.' })));
}

function scopeInspectorBody(conv) {
  const body = el('div', { class: 'col' });
  const paint = (v, loading) => {
    clear(body);
    if (!v) {
      body.append(el('div', { class: 'faint', text: loading ? 'Checking the scope…' : 'No scope is chosen for this conversation. Ordinary chat and evidence questions work without one.' }));
      if (!loading) body.append(el('div', { class: 'row' }, button('Choose a scope…', () => chooseScope(), { small: true, ic: 'shield' }), button('New scope…', async () => { const saved = await scopeDialog(null); if (saved) { scopeCache.set(saved.id, saved); try { await applyScope(conv, saved); updateControls(); paint(saved); publish('inspector'); } catch (e) { toastProblem(e); } } }, { small: true, ic: 'plus' })));
      return;
    }
    if (v.error) {
      body.append(el('div', { class: 'notice danger' }, icon('alert', 14), el('div', { class: 'selectable', text: 'This scope file cannot be read: ' + v.error })));
      body.append(el('div', { class: 'row' }, button('Change scope…', () => chooseScope(), { small: true })));
      return;
    }
    body.append(el('div', { class: 'row wrap' }, el('strong', { class: 'selectable', text: v.name }), el('span', { class: 'badge ' + (v.active ? 'ok' : 'warn'), text: v.active ? 'active now' : 'outside its window' })));
    for (const line of scopeFacts(v, 5)) body.append(el('div', { class: 'selectable', text: line }));
    body.append(el('div', { class: 'faint mono', title: 'Scope hash', text: (v.hash || '').slice(0, 16) + '…' }));
    body.append(el('div', { class: 'row wrap' },
      button(conv ? 'Change scope…' : 'Use for next message…', () => chooseScope(), { small: true }),
      button('Edit…', async () => { if (await scopeDialog(v)) { scopeCache.delete(v.id); loadScopes().then(() => { publish('inspector'); updateControls(); }); } }, { small: true, ic: 'edit' })));
  };
  if (conv && conv.scope) {
    paint(scopeCache.get(conv.scope) || null, true);
    call('scopes.get', { id: conv.scope }).then((v) => {
      scopeCache.set(v.id, v);
      if (body.isConnected) paint(v, false);
    }).catch((e) => { if (body.isConnected) paint({ id: conv.scope, error: e.detail || e.title }, false); });
  } else {
    paint(null, false);
  }
  return body;
}

function taskInspectorBody(conv) {
  const body = el('div', { class: 'col' });
  const msgs = (conv && conv.messages) || [];
  let last = null;
  for (let i = msgs.length - 1; i >= 0; i--) if (msgs[i].role === 'task') { last = msgs[i]; break; }
  if (!last || !last.task) {
    body.append(el('div', { class: 'faint', text: 'No task has run in this conversation. Switch the message box to Task to let the model propose actions inside the scope.' }));
    return body;
  }
  const t = last.task;
  body.append(el('div', { class: 'row wrap' }, statusBadge(t.status), t.scope ? el('span', { class: 'faint', text: t.scope }) : null));
  if (t.last) body.append(el('div', { class: 'selectable', text: t.last }));
  const s = t.stats || {};
  const rows = [['Model calls', s.model_calls || 0], ['Tools run', s.tool_runs || 0], ['Observations', s.observations || 0], ['Denied by scope', s.denied || 0], ['Approved', s.approved || 0], ['Rejected', s.not_approved || 0], ['Findings matched', (s.supported || 0) + ' / ' + (s.claims || 0)]];
  body.append(el('dl', { class: 'kv' }, rows.flatMap(([k, v]) => [el('dt', { text: k }), el('dd', { text: String(v) })])));
  if (t.pending) body.append(el('div', { class: 'notice warn' }, icon('shield', 14), el('div', null, el('strong', { text: 'Waiting for your approval. ' }), 'Answer in the conversation.')));
  if (t.active) body.append(button('Stop task', async () => { try { await call('task.cancel', { id: t.id }); } catch (e) { toastProblem(e); } }, { small: true, ic: 'stop' }));
  else if (t.id) body.append(el('div', { class: 'row wrap' },
    button('Open in History', () => publish('go', { route: 'history', params: { id: t.id } }), { small: true, ic: 'history' }),
    button('Draft report', () => publish('go', { route: 'reports', params: { fromTask: t.id } }), { small: true, ic: 'reports' })));
  return body;
}

function chatInspector(panel, conv) {
  if (!conv) {
    panel.append(el('div', { class: 'insp-title' }, 'Tasks'));
    panel.append(inspSection('Scope', [scopeInspectorBody(null)], 'task.scope'));
    return;
  }
  panel.append(inspSection('Scope', [scopeInspectorBody(conv)], 'task.scope'));
  panel.append(inspSection('Task', [taskInspectorBody(conv)], 'task.status'));
}

export function installTaskUI() {
  extras.composerTools = composerTools;
  extras.taskMessage = taskMessage;
  extras.chatInspector = chatInspector;
  extras.scopeForSend = (conv) => { const s = currentScope(conv); return s ? s.id : ''; };
  extras.taskNote = (conv) => {
    const s = currentScope(conv);
    if (!s) return 'Task mode needs a scope. Choose one with the scope button.';
    return 'Task mode · scope “' + s.name + '” · every proposed action is checked in code against the scope' + (S.prefs.require_approval ? ' and waits for your approval.' : '.');
  };
}
