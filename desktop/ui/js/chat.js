// The conversation screen.
import { el, icon, clear, set, fmtBytes, fmtNum, fmtClock, fmtTime, fmtDuration } from './dom.js';
import { call, on, asProblem } from './bridge.js';
import { S, publish, subscribe, currentModel, connection, findModel } from './state.js';
import { renderTree, updateTree } from './tree.js';
import { button, iconButton, openMenu, dialog, confirm, toast, toastProblem, copyText, locationBadge, problemPanel,
  emptyState, inspSection, progressBar, LOCATION } from './ui.js';
import { capabilityBadges, locationSentence, modelMeta } from './models.js';
import { extras } from './extras.js';

let host = null;        // the main panel
let conv = null;        // the conversation on screen, or null for a new one
let staged = [];        // attachments waiting to be sent
let scroller, column, composerNote, textarea, sendBtn, stagedRow, problemSlot, jumpBtn, headEl;
let stick = true;       // follow the answer as it is written
let waitTimer = null;
let taskMode = false;   // the composer is in Task mode for this screen
const unsub = [];

export const chatView = {
  title: 'Chat',
  async mount(main, params = {}) {
    host = main;
    taskMode = false;
    staged = params.attach ? [...params.attach] : [];
    if (params.id) {
      try { conv = await call('chat.get', { id: params.id }); }
      catch (e) { conv = null; toastProblem(e); }
    } else {
      conv = null;
    }
    syncSelection();
    draw();
    unsub.push(on('chat.stream', onStream), on('chat.done', onDone), on('chat.title', onTitle),
      subscribe('models', paintNote), subscribe('sel', paintNote), subscribe('files.dropped', (paths) => attachPaths(paths)),
      on('task.changed', onTaskChanged), subscribe('chat.stage', (views) => addStaged(views)));
    textarea && textarea.focus();
  },
  unmount() {
    for (const u of unsub.splice(0)) u && u();
    clearInterval(waitTimer);
    host = null;
  },
  inspector(panel) { drawInspector(panel); },
  conversationId() { return conv ? conv.id : null; },
  command(name) {
    if (name === 'attach') return pickFiles();
    if (name === 'export') return conv && exportConversation('md');
    if (name === 'rename') return conv && startRename();
    if (name === 'delete') return conv && deleteConversation(conv.id, conv.title);
    if (name === 'focus') return textarea && textarea.focus();
    if (name === 'stop') return conv && conv.streaming && call('chat.stop', { id: conv.id });
  },
  // The model picker calls this when the user chooses a model.
  async pickModel(m) {
    S.sel = { connection: m.connection, model: m.name };
    publish('sel');
    if (conv) {
      try { conv = Object.assign(conv, pickMeta(await call('chat.setModel', { id: conv.id, connection: m.connection, model: m.name }))); }
      catch (e) { toastProblem(e); }
    }
    publish('inspector');
  },
};

function pickMeta(v) { return { model: v.model, connection: v.connection, cloud_consent: v.cloud_consent, scope: v.scope, overrides: v.overrides, title: v.title }; }

function syncSelection() {
  if (conv) S.sel = { connection: conv.connection, model: conv.model };
  else S.sel = { connection: S.prefs.active_connection, model: S.prefs.default_model || '' };
  publish('sel');
}

// ---------- Drawing ----------
function draw() {
  if (!host) return;
  clear(host);
  headEl = el('div', { class: 'chat-head' });
  paintHead();
  column = el('div', { class: 'chat-col' });
  scroller = el('div', { class: 'chat-scroll', on: { scroll: onScroll } }, column);
  jumpBtn = el('button', { class: 'btn small jump hidden', on: { click: () => { stick = true; toBottom(); } } }, icon('down', 13), 'Latest');
  host.append(el('div', { class: 'chat' }, headEl, scroller, jumpBtn, drawComposer()));
  paintMessages();
  paintNote();
  paintStaged();
  publish('inspector');
  stick = true; toBottom();
}

function paintHead() {
  clear(headEl);
  if (!conv) { headEl.append(el('span', { class: 'title', text: 'New conversation' })); return; }
  headEl.append(
    el('button', { class: 'title', title: 'Rename (F2)', text: conv.title, on: { click: startRename } }),
    el('span', { class: 'grow' }),
    iconButton('more', 'Conversation actions', (e) => {
      const r = e.currentTarget.getBoundingClientRect();
      openMenu({ x: r.right, y: r.bottom + 4, alignRight: true }, [
        { label: 'Rename', icon: 'edit', keys: 'F2', run: startRename },
        { label: 'Export as Markdown…', icon: 'export', keys: 'Ctrl+E', run: () => exportConversation('md') },
        { label: 'Export as JSON…', icon: 'export', run: () => exportConversation('json') },
        { sep: true },
        { label: 'Delete conversation', icon: 'trash', danger: true, run: () => deleteConversation(conv.id, conv.title) },
      ]);
    }));
}

function startRename() {
  if (!conv) return;
  const input = el('input', { class: 'title', value: conv.title, spellcheck: 'false' });
  const done = async (save) => {
    if (save && input.value.trim() && input.value.trim() !== conv.title) {
      try { conv.title = (await call('chat.rename', { id: conv.id, title: input.value })).title; }
      catch (e) { toastProblem(e); }
    }
    paintHead();
  };
  input.addEventListener('keydown', (e) => { if (e.key === 'Enter') done(true); if (e.key === 'Escape') { e.stopPropagation(); done(false); } });
  input.addEventListener('blur', () => done(true));
  headEl.firstChild.replaceWith(input);
  input.focus(); input.select();
}

export async function exportConversation(format, id) {
  try {
    const saved = await call('chat.export', { id: id || conv.id, format });
    if (saved) toast('Saved to ' + saved, 'ok');
  } catch (e) { toastProblem(e); }
}

export async function deleteConversation(id, title) {
  if (S.prefs.confirm_delete) {
    const ok = await confirm('Delete this conversation?', '“' + title + '” will be removed from this computer. This cannot be undone.');
    if (!ok) return;
  }
  try {
    await call('chat.delete', { id });
    if (conv && conv.id === id) publish('go', { route: 'chat', params: {} });
  } catch (e) { toastProblem(e); }
}

function paintMessages() {
  clear(column);
  clearInterval(waitTimer);
  if (!conv || !conv.messages.length) { column.append(emptyChat()); return; }
  conv.messages.forEach((m, i) => column.append(messageEl(m, i === conv.messages.length - 1)));
}

function emptyChat() {
  const ml = S.models;
  if (ml && ml.problem) {
    return el('div', { class: 'empty' }, el('div', { class: 'glyph' }, icon('alert', 22)), el('h2', { text: ml.problem.title }),
      el('p', { text: ml.problem.detail }), ml.problem.fix ? el('p', { class: 'selectable', text: ml.problem.fix }) : null,
      el('div', { class: 'actions' }, button('Try again', () => publish('refresh-models'), { ic: 'refresh' }),
        button('Connection settings', () => publish('go', { route: 'settings', params: { section: 'models' } }))));
  }
  const m = currentModel();
  return emptyState({
    glyph: 'chat', title: 'What are you working on?',
    text: m ? 'Ask a question, paste output you want explained, or attach a file.' : 'Choose a model at the top of the window to begin.',
    actions: [
      button('Attach a file', pickFiles, { ic: 'attach' }),
      ...extras.emptyChatActions(),
    ],
  });
}

function attachmentChip(a, onRemove) {
  const kindIcon = { image: 'image', evidence: 'evidence', hosts: 'hosts', task: 'task', file: 'file' }[a.kind] || 'file';
  return el('span', { class: 'chip', title: a.name + ' · ' + fmtBytes(a.size) + (a.sha256 ? ' · SHA-256 ' + a.sha256.slice(0, 16) + '…' : '') + (a.truncated ? ' · only the first part is sent' : '') },
    icon(kindIcon, 13), el('span', { class: 'ellipsis', text: a.name }), a.truncated ? el('span', { class: 'faint', text: 'cut' }) : null,
    onRemove ? el('button', { title: 'Remove', 'aria-label': 'Remove ' + a.name, on: { click: onRemove } }, icon('x', 12)) : null);
}

function messageEl(m, last) {
  if (m.role === 'user') {
    return el('div', { class: 'msg user', data: { id: m.id } },
      m.attachments && m.attachments.length ? el('div', { class: 'atts' }, m.attachments.map(a => attachmentChip(a))) : null,
      m.content ? el('div', { class: 'bubble selectable', text: m.content }) : null);
  }
  if (m.role === 'task') return extras.taskMessage(m, conv);
  const a = m.answer || {};
  const streaming = a.state === 'streaming';
  const node = el('div', { class: 'msg assistant' + (last ? ' last' : ''), data: { id: m.id } });
  node.append(el('div', { class: 'who' }, el('span', { class: 'model', text: a.model || 'Model' }), locationBadge(a.location),
    el('span', { class: 'faint', text: fmtClock(a.created) })));
  if (a.thinking) node.append(thinkingEl(a.thinking, streaming && !a.content));
  const prose = el('div', { class: 'prose selectable' + (S.prefs.code_wrap ? ' wrap-code' : '') });
  updateTree(prose, a.tree);
  node.append(prose);
  if (streaming) {
    if (!a.content) node.append(waitingEl(a));
    else prose.append(el('span', { class: 'caret' }));
  }
  if (a.state === 'stopped') node.append(el('div', { class: 'state-note' }, icon('stop', 11), 'You stopped this answer.'));
  if (a.state === 'partial') node.append(el('div', { class: 'state-note' }, icon('alert', 13), 'This answer is incomplete. ' + ((a.problem && a.problem.title) || 'The connection to the model was lost.')));
  if (a.state === 'error' && a.problem) {
    node.append(problemPanel(a.problem, last ? [button('Try again', () => regenerate(), { ic: 'refresh', small: true })] : []));
  }
  if (!streaming) node.append(footEl(m, a, last));
  return node;
}

function thinkingEl(text, open) {
  return el('details', { class: 'thinking', open }, el('summary', null, icon('spark', 13), 'Reasoning'), el('div', { text }));
}

function waitingEl(a) {
  const started = Date.now();
  const label = el('span', { text: 'Waiting for ' + (a.model || 'the model') + '…' });
  clearInterval(waitTimer);
  waitTimer = setInterval(() => {
    const s = Math.round((Date.now() - started) / 1000);
    if (!label.isConnected) return clearInterval(waitTimer);
    label.textContent = s < 6 ? 'Waiting for ' + a.model + '…'
      : (a.location === 'on-device' ? 'Still waiting (' + s + ' s). A model that is not loaded yet can take a minute to start.'
        : 'Still waiting (' + s + ' s)…');
  }, 1000);
  return el('div', { class: 'waiting' }, el('span', { class: 'spinner' }), label);
}

function footEl(m, a, last) {
  const foot = el('div', { class: 'foot' });
  if (m.answers > 1) {
    foot.append(el('span', { class: 'pager' },
      iconButton('left', 'Earlier answer', () => showAnswer(m, m.current - 1), { small: true }),
      (m.current + 1) + ' / ' + m.answers,
      iconButton('right', 'Later answer', () => showAnswer(m, m.current + 1), { small: true })));
  }
  if (a.content) foot.append(iconButton('copy', 'Copy answer', () => copyText(a.content, 'Answer copied'), { small: true }));
  if (last && !(conv && conv.streaming)) foot.append(iconButton('refresh', 'Answer again with ' + (S.sel.model || 'the selected model'), () => regenerate(), { small: true }));
  if (a.stats) {
    const st = a.stats; const bits = [];
    bits.push(fmtNum(st.output_tokens) + ' tokens');
    if (st.tokens_per_second) bits.push(st.tokens_per_second.toFixed(1) + ' tokens/s');
    if (st.duration_ms) bits.push(fmtDuration(st.duration_ms));
    foot.append(el('span', { class: 'stats', title: 'Prompt ' + fmtNum(st.prompt_tokens) + ' tokens' + (st.load_ms > 500 ? ' · model load ' + fmtDuration(st.load_ms) : ''), text: bits.join(' · ') }));
  }
  return foot;
}

async function showAnswer(m, index) {
  if (index < 0 || index >= m.answers) return;
  try { conv = await call('chat.showAnswer', { id: conv.id, message: m.id, index }); paintMessages(); publish('inspector'); }
  catch (e) { toastProblem(e); }
}

// ---------- Composer ----------
function drawComposer() {
  textarea = el('textarea', { rows: 1, placeholder: 'Message', 'aria-label': 'Message', spellcheck: 'true',
    on: { input: grow, keydown: (e) => {
      if (e.key === 'Enter' && !e.shiftKey && !e.isComposing) { e.preventDefault(); send(); }
    } } });
  stagedRow = el('div', { class: 'staged hidden' });
  sendBtn = el('button', { class: 'btn icon primary', on: { click: () => (conv && conv.streaming) ? call('chat.stop', { id: conv.id }) : send() } });
  problemSlot = el('div', { style: { 'max-width': '800px', margin: '0 auto var(--s2)' } });
  composerNote = el('div', { class: 'composer-note' });
  const attach = iconButton('attach', 'Attach (Ctrl+U)', (e) => {
    const r = e.currentTarget.getBoundingClientRect();
    openMenu({ x: r.left, y: r.top - 4, top: r.top }, [
      { label: 'Files from this computer…', icon: 'file', keys: 'Ctrl+U', run: pickFiles },
      ...extras.attachMenu((views) => addStaged(views)),
    ]);
  });
  const composerApi = {
    conv: () => conv,
    setConv: (c) => { conv = c; publish('inspector'); },
    taskMode: () => taskMode,
    setTaskMode: (v) => { taskMode = !!v; paintSend(); paintNote(); },
  };
  const box = el('div', { class: 'composer' }, stagedRow, textarea,
    el('div', { class: 'bar' }, attach, extras.composerTools(composerApi), el('span', { class: 'grow' }),
      el('span', { class: 'hint', text: 'Enter to send · Shift+Enter for a new line' }), sendBtn));
  paintSend();
  return el('div', { class: 'composer-wrap' }, problemSlot, box, composerNote);
}

function grow() {
  textarea.style.height = 'auto';
  textarea.style.height = Math.min(textarea.scrollHeight, innerHeight * 0.4) + 'px';
}

function paintSend() {
  if (!sendBtn) return;
  const busy = conv && conv.streaming;
  set(sendBtn, icon(busy ? 'stop' : taskMode ? 'play' : 'send', busy ? 13 : 16));
  sendBtn.title = busy ? 'Stop (Esc)' : taskMode ? 'Run task (Enter)' : 'Send (Enter)';
  sendBtn.setAttribute('aria-label', sendBtn.title);
  sendBtn.classList.toggle('primary', !busy);
}

function paintNote() {
  if (!composerNote) return;
  clear(composerNote);
  composerNote.className = 'composer-note';
  const m = currentModel();
  if (!m) {
    if (S.models && !S.models.problem && S.sel.model) composerNote.append(icon('alert', 13), S.sel.model + ' is not on the connected server. Choose another model.');
    return;
  }
  if (taskMode) {
    composerNote.classList.add('task-mode');
    composerNote.append(icon('shield', 13), extras.taskNote ? extras.taskNote(conv) : 'Task mode');
  } else if (m.location === 'ollama-cloud') {
    composerNote.classList.add('cloud');
    composerNote.append(icon('cloud', 13), 'Cloud model: your messages are sent to Ollama’s servers. Attached material is only sent if you agree.');
  } else {
    composerNote.append(icon(LOCATION[m.location].icon, 13), locationSentence(m, connection(m.connection)));
  }
  const used = contextUse();
  if (used) composerNote.append(el('span', { class: 'grow' }), el('span', { title: 'Tokens used by the last answer, of the context length in force', text: fmtNum(used.used) + ' / ' + fmtNum(used.limit) + ' tokens' }));
  if (!conv || !conv.messages.length) { clear(column); column.append(emptyChat()); }
}

function contextUse() {
  if (!conv) return null;
  for (let i = conv.messages.length - 1; i >= 0; i--) {
    const st = conv.messages[i].answer && conv.messages[i].answer.stats;
    if (st && st.context) return { used: st.prompt_tokens + st.output_tokens, limit: st.context };
  }
  return null;
}

function paintStaged() {
  clear(stagedRow);
  stagedRow.classList.toggle('hidden', !staged.length);
  for (const a of staged) {
    stagedRow.append(attachmentChip(a, async () => {
      staged = staged.filter(x => x.id !== a.id); paintStaged();
      call('chat.unstage', { id: a.id }).catch(() => {});
    }));
  }
}

function addStaged(views) { staged.push(...views); paintStaged(); textarea && textarea.focus(); }

async function pickFiles() {
  try { handleAttached(await call('dialog.attach', {})); } catch (e) { toastProblem(e); }
}
async function attachPaths(paths) {
  if (!host || !paths || !paths.length) return;
  try { handleAttached(await call('chat.attachFiles', { paths })); } catch (e) { toastProblem(e); }
}
function handleAttached(res) {
  if (!res) return;
  addStaged(res.attachments || []);
  for (const p of res.problems || []) toast(p, 'danger', 7000);
}

function showProblem(p) {
  set(problemSlot, problemPanel(p, [button('Dismiss', () => clear(problemSlot), { small: true, kind: 'ghost' })]));
}

async function consentDialog(need) {
  const list = el('ul', { class: 'plain selectable', style: { margin: '0', 'padding-left': '1.2em' } },
    need.items.map(it => el('li', { text: it.name + ' (' + it.kind + ', ' + fmtBytes(it.size) + ')' })));
  return dialog({
    title: 'Send this material to a cloud model?', icon: 'cloud',
    body: el('div', { class: 'col' },
      el('p', { text: need.model + ' runs on Ollama’s servers, outside this computer. If you continue, the following is sent there:' }),
      list,
      el('p', { class: 'muted', text: 'Your typed messages are sent to this model either way. Your answer covers this conversation only, and you can take it back in the panel on the right.' })),
    actions: [
      { label: 'Use another model', kind: 'ghost left', value: 'switch' },
      // Cancel holds the focus: a reflexive Enter must not send material off this computer.
      { label: 'Cancel', value: false, focus: true },
      { label: 'Send to the cloud model', kind: 'primary', value: true },
    ],
  });
}

async function send(consent = false) {
  const text = textarea.value;
  if (!text.trim() && !staged.length) return;
  if (conv && conv.streaming) return;
  if (taskMode && !text.trim()) { showProblem({ title: 'Describe the task first', detail: 'A task needs a sentence saying what the model should find out.' }); return; }
  const scopeId = taskMode ? (extras.scopeForSend ? extras.scopeForSend(conv) : (conv && conv.scope) || '') : '';
  if (taskMode && !scopeId) {
    showProblem({ title: 'Choose a scope first', detail: 'A task can only run inside a scope: the hosts, ports, tools and time window you are authorized for.', fix: 'Use the scope button beside the message box.' });
    return;
  }
  clear(problemSlot);
  sendBtn.disabled = true;
  try {
    const res = taskMode
      ? await call('task.start', { conversation: conv ? conv.id : '', model: S.sel.model, connection: S.sel.connection, scope: scopeId,
        text, attachments: staged.map(a => a.id), consent })
      : await call('chat.send', { conversation: conv ? conv.id : '', model: S.sel.model, connection: S.sel.connection,
        text, attachments: staged.map(a => a.id), consent });
    if (res.need_consent) {
      const answer = await consentDialog(res.need_consent);
      if (answer === true) return await send(true);
      if (answer === 'switch') publish('open-picker');
      return;
    }
    const fresh = !conv;
    conv = res.conversation;
    staged = []; paintStaged();
    textarea.value = ''; grow();
    if (fresh) { publish('route-id', conv.id); paintHead(); }
    paintMessages(); paintSend(); paintNote(); publish('inspector');
    stick = true; toBottom();
  } catch (e) {
    showProblem(asProblem(e));
  } finally {
    sendBtn.disabled = false;
    textarea.focus();
  }
}

async function regenerate(consent = false) {
  if (!conv || conv.streaming) return;
  clear(problemSlot);
  try {
    const res = await call('chat.regenerate', { id: conv.id, connection: S.sel.connection, model: S.sel.model, consent });
    if (res.need_consent) {
      const answer = await consentDialog(res.need_consent);
      if (answer === true) return await regenerate(true);
      if (answer === 'switch') publish('open-picker');
      return;
    }
    conv = res.conversation;
    paintMessages(); paintSend(); publish('inspector');
    stick = true; toBottom();
  } catch (e) { showProblem(asProblem(e)); }
}

// ---------- Live updates ----------
function onScroll() {
  const gap = scroller.scrollHeight - scroller.scrollTop - scroller.clientHeight;
  stick = gap < 80;
  jumpBtn.classList.toggle('hidden', stick || !(conv && conv.streaming));
}
function toBottom() { if (scroller) scroller.scrollTop = scroller.scrollHeight; }

function onStream(ev) {
  if (!conv || ev.conversation !== conv.id || !column) return;
  const node = column.querySelector('[data-id="' + ev.message + '"]');
  if (!node) return;
  const prose = node.querySelector('.prose');
  const waiting = node.querySelector('.waiting');
  if (ev.thinking) {
    let th = node.querySelector('.thinking');
    if (!th) { th = thinkingEl('', true); prose.before(th); }
    th.lastChild.textContent = ev.thinking;
    if (ev.chars > 0 && th.open && !th._userOpened) th.open = false;
  }
  if (ev.chars > 0) {
    if (waiting) waiting.remove();
    const caret = prose.querySelector('.caret');
    if (caret) caret.remove();
    updateTree(prose, ev.tree);
    prose.append(el('span', { class: 'caret' }));
  }
  if (stick) toBottom();
}

function onDone(ev) {
  if (!conv || ev.conversation !== conv.id) return;
  const i = conv.messages.findIndex(m => m.id === ev.message.id);
  if (i >= 0) conv.messages[i] = ev.message;
  conv.streaming = false;
  const old = column && column.querySelector('[data-id="' + ev.message.id + '"]');
  if (old) old.replaceWith(messageEl(ev.message, i === conv.messages.length - 1));
  paintSend(); paintNote(); publish('inspector');
  jumpBtn.classList.add('hidden');
  if (stick) toBottom();
}

function onTitle(ev) {
  if (conv && ev.conversation === conv.id) { conv.title = ev.title; paintHead(); }
}

async function onTaskChanged(ev) {
  if (!conv || !ev || ev.conversation !== conv.id) return;
  try {
    const top = scroller.scrollTop;
    conv = await call('chat.get', { id: conv.id });
    paintMessages(); paintSend(); publish('inspector');
    if (stick) toBottom(); else scroller.scrollTop = top;
  } catch (e) { /* the conversation was deleted meanwhile */ }
}

// ---------- Inspector ----------
function drawInspector(panel) {
  clear(panel);
  const m = currentModel();
  panel.append(el('div', { class: 'insp-title' }, 'Conversation'));
  // Model
  const modelBody = [];
  if (m) {
    const loc = LOCATION[m.location] || {};
    modelBody.push(el('div', { class: 'row wrap' }, el('strong', { class: 'selectable', text: m.name }), locationBadge(m.location, true)),
      el('div', { class: 'muted', text: loc.text || '' }));
    const meta = modelMeta(m);
    if (meta) modelBody.push(el('div', { class: 'faint', text: meta }));
    const caps = capabilityBadges(m);
    if (caps.length) modelBody.push(el('div', { class: 'row wrap' }, caps));
    const use = contextUse();
    if (use) {
      const f = use.used / use.limit;
      modelBody.push(el('div', { class: 'ctxbar', title: 'How much of the model’s context the last answer used' },
        el('div', { class: 'nums' }, el('span', { text: 'Context used' }), el('span', { text: fmtNum(use.used) + ' / ' + fmtNum(use.limit) })),
        progressBar(f, f > 0.9 ? 'danger' : f > 0.75 ? 'warn' : '')));
      if (f > 0.9) modelBody.push(el('div', { class: 'notice warn' }, icon('alert', 14), 'This conversation nearly fills the model’s context. The oldest messages may be dropped. Start a new conversation or raise the context length in Settings.'));
    } else if (m.loaded_context) {
      modelBody.push(el('div', { class: 'faint', text: 'Context length ' + fmtNum(m.loaded_context) + ' tokens' }));
    }
  } else {
    modelBody.push(el('div', { class: 'muted', text: S.sel.model ? S.sel.model + ' is not on the connected server.' : 'No model chosen yet.' }));
  }
  panel.append(inspSection('Model', modelBody, 'model'));

  // Data sharing
  const share = [];
  if (!m || m.location === 'on-device') {
    share.push(el('div', { class: 'row' }, el('span', { class: 'dot ok' }), el('span', { text: 'Nothing in this conversation leaves this computer.' })));
  } else if (m.location === 'private-server') {
    const c = connection(m.connection);
    share.push(el('div', { text: 'Messages and attachments go to ' + (c ? c.name : 'your server') + '.' }),
      c ? el('div', { class: 'mono faint selectable', text: c.endpoint }) : null,
      S.models && S.models.encrypted === false ? el('div', { class: 'notice warn' }, icon('alert', 14), 'This connection is not encrypted. Anyone on the network path can read it.') : null);
  } else {
    share.push(el('div', { text: 'Typed messages are sent to Ollama’s cloud.' }));
    if (conv && conv.cloud_consent) {
      share.push(el('div', { class: 'notice cloud' }, icon('cloud', 14), el('div', null,
        'You agreed on ' + fmtTime(conv.cloud_consent.at) + ' to send attached material in this conversation to ' + conv.cloud_consent.model + '.')),
        button('Take back this permission', async () => {
          try { conv = Object.assign(conv, pickMeta(await call('chat.withdrawConsent', { id: conv.id }))); publish('inspector'); }
          catch (e) { toastProblem(e); }
        }, { small: true }));
    } else {
      share.push(el('div', { class: 'muted', text: 'Attached files, evidence and task results are not sent to a cloud model until you agree. You will be asked first.' }));
    }
  }
  panel.append(inspSection('Data sharing', share, 'share'));

  // Attachments in this conversation
  const atts = [];
  for (const msg of (conv ? conv.messages : [])) for (const a of msg.attachments || []) atts.push(a);
  if (atts.length) {
    panel.append(inspSection('Attached (' + atts.length + ')', atts.map(a => el('div', { class: 'col', style: { gap: '0' } },
      el('div', { class: 'ellipsis selectable', text: a.name, title: a.name }),
      el('div', { class: 'faint mono', text: fmtBytes(a.size) + (a.sha256 ? ' · ' + a.sha256.slice(0, 12) : '') + (a.truncated ? ' · first part only' : '') }))), 'atts'));
  }
  extras.chatInspector(panel, conv, (c) => { conv = c; draw(); });
}
