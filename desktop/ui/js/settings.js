// One place for every setting.
import { el, icon, clear, set, fmtBytes, fmtNum } from './dom.js';
import { call, on, asProblem } from './bridge.js';
import { S, publish, subscribe, refreshModels, savePrefs, setUI, connection } from './state.js';
import { button, iconButton, openMenu, dialog, confirm, toast, toastProblem, field, toggle, segmented, select, settingRow,
  locationBadge, problemPanel, progressBar, LOCATION } from './ui.js';
import { capabilityBadges } from './models.js';
import { extras } from './extras.js';

const SECTIONS = [
  { id: 'general', label: 'General', icon: 'settings' },
  { id: 'models', label: 'AI and Models', icon: 'spark' },
  { id: 'appearance', label: 'Appearance', icon: 'sun' },
  { id: 'tools', label: 'Tools', icon: 'tools' },
  { id: 'scope', label: 'Scope and Approvals', icon: 'shield' },
  { id: 'privacy', label: 'Privacy and Storage', icon: 'lock' },
  { id: 'advanced', label: 'Advanced', icon: 'bolt' },
  { id: 'about', label: 'About', icon: 'info' },
];

let pane, navEl, current = 'general';
const unsub = [];
const pulls = new Map(); // model -> latest progress

export const settingsView = {
  title: 'Settings',
  mount(main, params = {}) {
    current = params.section || current;
    navEl = el('nav', { 'aria-label': 'Settings sections' }, el('h1', { text: 'Settings' }),
      SECTIONS.filter(available).map(s => el('button', { class: 'nav-item', data: { id: s.id }, on: { click: () => show(s.id) } }, icon(s.icon, 16), s.label)));
    pane = el('div', { class: 'pane' });
    main.append(el('div', { class: 'settings' }, navEl, pane));
    unsub.push(subscribe('models', () => { if (current === 'models') paintModels(); }),
      on('models.pull', onPull));
    show(current);
  },
  unmount() { for (const u of unsub.splice(0)) u && u(); pane = null; },
  inspector: null,
};

function available(s) {
  if (s.id === 'tools' || s.id === 'scope') return !!extras.settings[s.id];
  return true;
}

function show(id) {
  if (!SECTIONS.some(s => s.id === id && available(s))) id = 'general';
  current = id;
  for (const b of navEl.querySelectorAll('.nav-item')) b.classList.toggle('active', b.dataset.id === id);
  const page = el('div', { class: 'page' });
  set(pane, page);
  pane.scrollTop = 0;
  ({ general, models, appearance, privacy, advanced, about, tools: (p) => extras.settings.tools(p), scope: (p) => extras.settings.scope(p) })[id](page);
}

function section(title, lede, ...body) {
  return el('section', { class: 'section' }, el('h2', { text: title }), lede ? el('p', { class: 'lede', text: lede }) : null, body);
}
function group(...items) { return el('div', { class: 'group' }, items); }
const save = (change) => savePrefs(change).catch(toastProblem);

// ---------- General ----------
function general(page) {
  const p = S.prefs;
  page.append(section('General', null, group(
    settingRow('When Aylmeri starts', 'Open a new conversation, or return to where you were.',
      segmented([{ value: 'new', label: 'New conversation' }, { value: 'last', label: 'Where I left off' }], p.start_in, v => save(x => { x.start_in = v; }))),
    settingRow('Ask before deleting', 'Confirm before a conversation, evidence item or report is removed.',
      toggle(p.confirm_delete, v => save(x => { x.confirm_delete = v; }), 'Ask before deleting')),
    settingRow('Suggest conversation titles', 'After the first answer, ask the same model for a short title. Only your first message is sent for this. When off, the title is the start of your first message.',
      toggle(p.generate_titles, v => save(x => { x.generate_titles = v; }), 'Suggest conversation titles')),
    settingRow('Setup guide', 'Go through finding Ollama and choosing a model again.',
      button('Show the guide', () => publish('go-command', 'onboarding'))))));
}

// ---------- AI and Models ----------
let connBox, modelBox, pullBox;
function models(page) {
  connBox = el('div', { class: 'group' });
  modelBox = el('div');
  pullBox = el('div', { class: 'col' });
  const nameInput = el('input', { class: 'input', placeholder: 'Model name, for example llama3.2 or qwen3:8b', spellcheck: 'false', style: { 'max-width': '380px' } });
  const pull = async () => {
    const name = nameInput.value.trim();
    if (!name) return nameInput.focus();
    try { await call('models.pull', { connection: S.prefs.active_connection, name }); pulls.set(name, { model: name, status: 'starting' }); nameInput.value = ''; paintPulls(); }
    catch (e) { toastProblem(e); }
  };
  nameInput.addEventListener('keydown', (e) => { if (e.key === 'Enter') pull(); });

  page.append(
    section('Connections', 'Aylmeri talks to Ollama, the program that runs models. It can use Ollama on this computer, on another computer you control, or Ollama’s cloud.',
      connBox, el('div', { class: 'row', style: { 'margin-top': 'var(--s2)' } },
        button('Add a connection', () => editConnection(null), { ic: 'plus' }),
        button('Add Ollama cloud', () => editConnection({ name: 'Ollama cloud', endpoint: 'https://ollama.com' }), { ic: 'cloud' }))),
    section('Models', 'Every model the connected server reports is listed. Aylmeri does not hide or approve models by name.',
      modelBox,
      el('div', { class: 'group', style: { 'margin-top': 'var(--s3)' } },
        el('div', { class: 'item stack' }, el('div', { class: 'what' }, el('div', { class: 'name', text: 'Download a model' }),
          el('div', { class: 'hint', text: 'The server downloads it from the Ollama library. Large models take a while and several gigabytes of disk.' })),
          el('div', { class: 'row' }, nameInput, button('Download', pull, { ic: 'download' }))),
        el('div', { class: 'item stack hidden', id: 'pulls' }, pullBox))),
    section('Chat defaults', 'Used for every conversation unless a model or a conversation has its own. Leave a field empty to use the model’s own default.',
      settingsForm(S.prefs.chat, { thinking: true }, (v) => save(x => { x.chat = v; }))),
    section('Task defaults', 'Tasks need exact, repeatable output, so they use their own lower temperature and a fixed seed.',
      taskForm()));
  paintConnections(); paintModels(); paintPulls();
}

const KIND = { local: 'This computer', remote: 'Private server', cloud: 'Ollama cloud' };
const KIND_CLS = { local: 'device', remote: 'private', cloud: 'cloud' };
function kindOf(endpoint) {
  try {
    const u = new URL(endpoint);
    if (u.hostname === 'ollama.com' || u.hostname.endsWith('.ollama.com')) return 'cloud';
    if (['127.0.0.1', 'localhost', '[::1]', '::1'].includes(u.hostname)) return 'local';
  } catch (e) { /* shown by the test */ }
  return 'remote';
}

function paintConnections() {
  if (!connBox) return;
  clear(connBox);
  for (const c of S.prefs.connections) {
    const kind = kindOf(c.endpoint);
    const active = c.id === S.prefs.active_connection;
    const status = el('span', { class: 'row faint' }, el('span', { class: 'spinner' }));
    call('connections.test', { endpoint: c.endpoint, id: c.id, headers: c.headers }).then((r) => {
      set(status, el('span', { class: 'dot ' + (r.ok ? 'ok' : 'danger') }),
        r.ok ? 'Ollama ' + (r.version || '') + ' · ' + r.chat_ready + ' chat model' + (r.chat_ready === 1 ? '' : 's') : r.problem.title);
      status.title = r.ok ? '' : (r.problem.detail + ' ' + (r.problem.fix || ''));
      status.classList.remove('faint');
    }).catch(() => set(status, el('span', { class: 'dot danger' }), 'Could not test'));
    connBox.append(el('div', { class: 'item' },
      el('div', { class: 'what' },
        el('div', { class: 'row wrap' }, el('span', { class: 'name', text: c.name }), c.name === KIND[kind] ? null : el('span', { class: 'badge ' + KIND_CLS[kind], text: KIND[kind] }),
          active ? el('span', { class: 'badge accent', text: 'In use' }) : null, c.has_token ? el('span', { class: 'badge', title: 'A token is stored in the desktop keyring' }, icon('lock', 10), 'token') : null),
        el('div', { class: 'mono faint selectable', text: c.endpoint }), status),
      el('div', { class: 'ctl' },
        active ? null : button('Use', async () => { try { S.prefs = await call('connections.use', { id: c.id }); publish('prefs', S.prefs); S.models = null; publish('models', null); await refreshModels(true); paintConnections(); } catch (e) { toastProblem(e); } }),
        button('Edit', () => editConnection(c)),
        S.prefs.connections.length > 1 ? iconButton('trash', 'Remove this connection', async () => {
          if (!(await confirm('Remove this connection?', '“' + c.name + '” and its stored token are removed. Conversations stay.', 'Remove'))) return;
          try { S.prefs = await call('connections.delete', { id: c.id }); publish('prefs', S.prefs); await refreshModels(true); paintConnections(); } catch (e) { toastProblem(e); }
        }) : null)));
  }
}

function editConnection(c) {
  const isNew = !c || !c.id;
  const name = el('input', { class: 'input', value: (c && c.name) || '', placeholder: 'For example: GPU server', 'data-autofocus': isNew ? true : null });
  const endpoint = el('input', { class: 'input mono', value: (c && c.endpoint) || '', placeholder: 'http://192.168.1.20:11434', spellcheck: 'false' });
  const token = el('input', { class: 'input mono', type: 'password', placeholder: c && c.has_token ? 'A token is stored. Leave empty to keep it.' : 'Optional', autocomplete: 'off', spellcheck: 'false' });
  const headers = el('textarea', { class: 'textarea mono', rows: 2, placeholder: 'Header-Name: value', spellcheck: 'false' });
  headers.value = Object.entries((c && c.headers) || {}).map(([k, v]) => k + ': ' + v).join('\n');
  const result = el('div');
  const kindNote = el('div', { class: 'hint' });
  const paintKind = () => {
    const k = kindOf(endpoint.value.trim());
    kindNote.textContent = !endpoint.value.trim() ? '' : k === 'cloud' ? 'Ollama’s cloud. Models here run on Ollama’s servers and need an API key, which you create in your account on ollama.com.'
      : k === 'local' ? 'Ollama on this computer.' : 'A private server. Messages you send go to this address' + (endpoint.value.trim().startsWith('http://') ? ', and this address is not encrypted.' : '.');
  };
  endpoint.addEventListener('input', paintKind); paintKind();
  const readHeaders = () => {
    const out = {};
    for (const line of headers.value.split('\n')) { const i = line.indexOf(':'); if (i > 0) out[line.slice(0, i).trim()] = line.slice(i + 1).trim(); }
    return out;
  };
  const test = async () => {
    set(result, el('div', { class: 'row muted' }, el('span', { class: 'spinner' }), 'Testing…'));
    const r = await call('connections.test', { endpoint: endpoint.value.trim(), token: token.value, id: (c && c.id) || '', headers: readHeaders() }).catch(e => ({ ok: false, problem: asProblem(e) }));
    if (r.ok) set(result, el('div', { class: 'notice ok' }, icon('check', 14), 'Connected to Ollama ' + (r.version || '') + '. ' + r.models + ' model' + (r.models === 1 ? '' : 's') + ', ' + r.chat_ready + ' for chat.' + (r.encrypted ? '' : ' This connection is not encrypted.')));
    else set(result, problemPanel(r.problem));
    return r.ok;
  };
  const clearTok = c && c.has_token ? el('label', { class: 'row muted' }, el('input', { type: 'checkbox', id: 'clear-token' }), 'Remove the stored token') : null;
  dialog({
    title: isNew ? 'Add a connection' : 'Edit connection', wide: true,
    body: el('div', { class: 'col', style: { gap: 'var(--s3)' } },
      el('div', { class: 'grid2' }, field('Name', name), field('Address', endpoint)), kindNote,
      field('Token or API key', token, 'Stored in your desktop keyring, never in Aylmeri’s settings file.'), clearTok,
      el('details', null, el('summary', { class: 'muted', text: 'Extra request headers (for a reverse proxy)' }), el('div', { style: { 'margin-top': 'var(--s2)' } }, headers)),
      result),
    actions: [
      { label: 'Test', left: true, run: async () => { await test(); return false; } },
      { label: 'Cancel', value: null },
      { label: 'Save', kind: 'primary', run: async () => {
        try {
          const conn = { id: (c && c.id) || '', name: name.value.trim() || 'Ollama', endpoint: endpoint.value.trim(), headers: readHeaders() };
          const clearToken = !!(clearTok && clearTok.querySelector('input').checked);
          S.prefs = await call('connections.save', { connection: conn, token: token.value, clear_token: clearToken });
          publish('prefs', S.prefs);
          paintConnections(); refreshModels(true);
        } catch (e) { set(result, problemPanel(asProblem(e))); return false; }
      } },
    ],
  });
}

function paintModels() {
  if (!modelBox) return;
  const ml = S.models;
  if (!ml) return set(modelBox, el('div', { class: 'row muted' }, el('span', { class: 'spinner' }), 'Looking for models…'));
  if (ml.problem) return set(modelBox, problemPanel(ml.problem, [button('Try again', () => refreshModels(true), { ic: 'refresh', small: true })]));
  if (!ml.models.length) return set(modelBox, el('div', { class: 'notice' }, icon('info', 14), 'This server has no models yet. Download one below.'));
  const rows = ml.models.map(m => el('tr', null,
    el('td', null, el('div', { class: 'row wrap' }, el('span', { class: 'selectable', text: m.name }),
      m.name === S.prefs.default_model ? el('span', { class: 'badge accent', title: 'Used for new conversations', text: 'default' }) : null,
      m.loaded ? el('span', { class: 'badge ok', title: 'Loaded in memory' + (m.gpu_percent ? ', ' + m.gpu_percent + '% on the GPU' : ''), text: 'loaded' }) : null)),
    el('td', null, locationBadge(m.location, true)),
    el('td', { class: 'num muted', text: m.location === 'ollama-cloud' || !m.size ? '' : fmtBytes(m.size) }),
    el('td', null, el('div', { class: 'row caps' }, m.chat ? capabilityBadges(m) : el('span', { class: 'badge', title: 'This model turns text into numbers for search. It cannot hold a conversation, so it is not offered for chat.', text: 'embeddings only' }))),
    el('td', { class: 'actions' }, iconButton('more', 'Actions for ' + m.name, (e) => {
      const r = e.currentTarget.getBoundingClientRect();
      openMenu({ x: r.right, y: r.bottom + 4, alignRight: true }, [
        { label: 'Details and settings…', icon: 'info', run: () => modelDetails(m) },
        m.chat ? { label: 'Use for new conversations', icon: 'check', disabled: m.name === S.prefs.default_model, run: () => save(x => { x.default_model = m.name; }).then(paintModels) } : null,
        m.loaded ? { label: 'Unload from memory', icon: 'bolt', run: async () => { try { await call('models.unload', { connection: m.connection, name: m.name }); await refreshModels(true); } catch (e) { toastProblem(e); } } } : null,
        { sep: true },
        { label: 'Remove from this server…', icon: 'trash', danger: true, run: async () => {
          if (!(await confirm('Remove ' + m.name + '?', m.location === 'ollama-cloud' ? 'The entry for this cloud model is removed from the server’s list.' : 'The model’s files (' + fmtBytes(m.size) + ') are deleted from the server. You can download it again later.', 'Remove'))) return;
          try { await call('models.delete', { connection: m.connection, name: m.name }); toast(m.name + ' removed', 'ok'); await refreshModels(true); } catch (e) { toastProblem(e); }
        } },
      ]);
    }, { small: true }))));
  set(modelBox, el('div', { class: 'group', style: { overflow: 'hidden' } }, el('table', { class: 'table' },
    el('thead', null, el('tr', null, ['Model', 'Runs on', 'Size', 'Can do', ''].map((h, i) => el('th', { class: i === 2 ? 'num' : '', text: h })))),
    el('tbody', null, rows))));
}

function onPull(ev) {
  pulls.set(ev.model, ev);
  if (ev.done) {
    if (ev.problem) toastProblem(ev.problem);
    else if (!ev.cancelled) toast(ev.model + ' is ready', 'ok');
    setTimeout(() => { pulls.delete(ev.model); paintPulls(); }, ev.problem ? 8000 : 1500);
    refreshModels(true);
  }
  paintPulls();
}

function paintPulls() {
  if (!pullBox) return;
  const box = document.getElementById('pulls');
  if (box) box.classList.toggle('hidden', !pulls.size);
  clear(pullBox);
  for (const p of pulls.values()) {
    const f = p.total ? p.completed / p.total : 0;
    pullBox.append(el('div', { class: 'col', style: { gap: 'var(--s0)' } },
      el('div', { class: 'row' }, el('strong', { text: p.model }), el('span', { class: 'muted grow', text: p.problem ? p.problem.title : p.status + (p.total ? ' · ' + fmtBytes(p.completed) + ' of ' + fmtBytes(p.total) : '') }),
        p.done ? null : button('Cancel', () => call('models.cancelPull', { connection: S.prefs.active_connection, name: p.model }), { small: true })),
      progressBar(p.done && !p.problem && !p.cancelled ? 1 : f, p.problem ? 'danger' : '')));
  }
}

// A form for inference settings. Empty fields mean "use the default".
function settingsForm(value, opts, onSave) {
  const v = value || {};
  const num = (val, ph, attrs = {}) => el('input', { class: 'input', type: 'number', value: val ?? '', placeholder: ph, ...attrs });
  const ctx = num(v.context || '', 'Model default', { min: 512, step: 1024 });
  const temp = num(v.temperature ?? '', 'Model default', { min: 0, max: 2, step: 0.1 });
  const topp = num(v.top_p ?? '', 'Model default', { min: 0, max: 1, step: 0.05 });
  const seed = num(v.seed ?? '', 'Random', { step: 1 });
  const max = num(v.max_tokens || '', 'No limit', { min: 0, step: 256 });
  const keep = el('input', { class: 'input', value: v.keep_alive || '', placeholder: 'Server default (5m)', spellcheck: 'false' });
  const think = select([{ value: '', label: 'Model default' }, { value: 'on', label: 'On' }, { value: 'off', label: 'Off' },
    { value: 'low', label: 'Low' }, { value: 'medium', label: 'Medium' }, { value: 'high', label: 'High' }], v.think || '', () => {});
  const system = el('textarea', { class: 'textarea', rows: 3, placeholder: 'Empty uses Aylmeri’s own instructions, which tell the model to treat attached material as data.' });
  system.value = v.system || '';
  const read = () => {
    const out = {};
    const n = (i) => i.value.trim() === '' ? null : Number(i.value);
    if (n(ctx)) out.context = n(ctx);
    if (n(temp) !== null) out.temperature = n(temp);
    if (n(topp) !== null) out.top_p = n(topp);
    if (n(seed) !== null) out.seed = Math.trunc(n(seed));
    if (n(max)) out.max_tokens = n(max);
    if (think.value) out.think = think.value;
    if (keep.value.trim()) out.keep_alive = keep.value.trim();
    if (system.value.trim()) out.system = system.value;
    return out;
  };
  const saved = el('span', { class: 'faint' });
  const body = el('div', { class: 'group' },
    settingRow('Context length', 'How many tokens the model can consider at once, including the conversation so far. Larger needs more memory.' + (opts.maxContext ? ' This model supports up to ' + fmtNum(opts.maxContext) + '.' : ''), ctx),
    settingRow('Temperature', 'Lower is more predictable; higher is more varied. Between 0 and 2.', temp),
    settingRow('Top-p', 'Limits word choices to the most likely ones. Between 0 and 1.', topp),
    settingRow('Seed', 'A fixed number makes answers repeatable.', seed),
    settingRow('Output limit', 'The most tokens one answer may use.', max),
    opts.thinking ? settingRow('Thinking', 'For models that can reason before answering. Only sent to models that support it.', think) : null,
    settingRow('Keep loaded for', 'How long the server keeps the model in memory after an answer, such as 5m, 1h or 0.', keep),
    el('div', { class: 'item stack' }, el('div', { class: 'what' }, el('div', { class: 'name', text: 'System prompt' }),
      el('div', { class: 'hint', text: 'Instructions given to the model before the conversation.' })), system),
    el('div', { class: 'item' }, el('div', { class: 'what' }, saved), el('div', { class: 'ctl' },
      opts.reset ? button('Reset to defaults', async () => { await onSave({}); if (opts.reset) opts.reset(); }) : null,
      button('Save', async () => { try { await onSave(read()); saved.textContent = 'Saved'; setTimeout(() => { saved.textContent = ''; }, 1800); } catch (e) { toastProblem(asProblem(e)); } }, { kind: 'primary' }))));
  body.read = read;
  return body;
}

function taskForm() {
  const t = S.prefs.task;
  const mk = (val, attrs) => el('input', { class: 'input', type: 'number', value: val, ...attrs });
  const ctx = mk(t.context, { min: 1024, step: 1024 }), temp = mk(t.temperature, { min: 0, max: 2, step: 0.1 });
  const seed = mk(t.seed, { step: 1 }), max = mk(t.max_tokens, { min: 1, step: 128 });
  const saved = el('span', { class: 'faint' });
  return el('div', { class: 'group' },
    settingRow('Context length', 'Tokens available for the task’s instructions, results and history.', ctx),
    settingRow('Temperature', 'Kept low so the model follows the required format.', temp),
    settingRow('Seed', 'Fixed, so a task can be repeated.', seed),
    settingRow('Output limit', 'Tokens per step. One step is one proposed action.', max),
    el('div', { class: 'item' }, el('div', { class: 'what' }, saved), el('div', { class: 'ctl' },
      button('Save', async () => {
        try {
          await savePrefs(x => { x.task = { ...x.task, context: Number(ctx.value), temperature: Number(temp.value), seed: Math.trunc(Number(seed.value)), max_tokens: Number(max.value) }; });
          saved.textContent = 'Saved'; setTimeout(() => { saved.textContent = ''; }, 1800);
        } catch (e) { toastProblem(asProblem(e)); }
      }, { kind: 'primary' }))));
}

async function modelDetails(m) {
  let d;
  try { d = await call('models.details', { connection: m.connection, name: m.name }); }
  catch (e) { return toastProblem(e); }
  const loc = LOCATION[d.location] || {};
  const facts = el('dl', { class: 'kv selectable' });
  const add = (k, v) => { if (v) facts.append(el('dt', { text: k }), el('dd', null, v)); };
  add('Runs on', el('span', null, locationBadge(d.location, true), ' ', loc.text || ''));
  add('Family', d.family); add('Parameters', d.parameter_size); add('Quantization', d.quantization);
  add('Size on disk', d.location === 'ollama-cloud' ? '' : fmtBytes(d.size));
  add('Largest context', d.max_context ? fmtNum(d.max_context) + ' tokens' : '');
  add('Context set by the model', d.num_ctx ? fmtNum(d.num_ctx) + ' tokens' : '');
  add('Loaded now', d.loaded ? 'Yes' + (d.loaded_context ? ', with ' + fmtNum(d.loaded_context) + ' tokens of context' : '') + (d.gpu_percent ? ', ' + d.gpu_percent + '% on the GPU' : '') : '');
  add('Can do', (d.capabilities || []).join(', '));
  const form = settingsForm(d.settings, { thinking: d.thinking, maxContext: d.max_context, reset: () => toast('Settings for ' + d.name + ' reset', 'ok') },
    async (v) => { S.prefs = await call('models.setSettings', { name: d.name, settings: v }); publish('prefs', S.prefs); });
  dialog({
    title: d.name, wide: true,
    body: el('div', { class: 'col', style: { gap: 'var(--s4)' } }, facts,
      d.chat ? el('div', null, el('h3', { style: { 'font-size': 'var(--fs-md)', 'margin-bottom': 'var(--s2)' }, text: 'Settings for this model' }), form) : null,
      d.parameters ? el('details', null, el('summary', { class: 'muted', text: 'Parameters set in the model file' }), el('pre', { class: 'mono selectable', text: d.parameters })) : null,
      d.license ? el('details', null, el('summary', { class: 'muted', text: 'License' }), el('pre', { class: 'mono selectable', style: { 'white-space': 'pre-wrap' }, text: d.license })) : null),
    actions: [{ label: 'Close', kind: 'primary' }],
  });
}

// ---------- Appearance ----------
function appearance(page) {
  const p = S.prefs;
  const swatch = (value, label, colours) => el('button', { class: 'swatch', 'aria-pressed': String(p.theme === value), on: { click: async (e) => {
    await save(x => { x.theme = value; });
    for (const s of e.currentTarget.parentNode.children) s.setAttribute('aria-pressed', String(s === e.currentTarget));
  } } }, el('div', { class: 'pv' }, colours.map(c => el('i', { style: { background: c } }))), el('div', { class: 'lbl', text: label }));
  const out = el('output', { text: Math.round((p.font_scale || 1) * 100) + '%' });
  const slider = el('input', { type: 'range', min: 80, max: 150, step: 10, value: Math.round((p.font_scale || 1) * 100), 'aria-label': 'Text size',
    on: { input: () => { out.textContent = slider.value + '%'; }, change: () => save(x => { x.font_scale = Number(slider.value) / 100; }) } });
  page.append(section('Appearance', null, group(
    el('div', { class: 'item' }, el('div', { class: 'what' }, el('div', { class: 'name', text: 'Theme' }), el('div', { class: 'hint', text: 'Follow the desktop’s light or dark setting, or choose one.' })),
      el('div', { class: 'ctl swatches' },
        swatch('system', 'System', ['linear-gradient(90deg,#1a1d21 50%,#f5f6f7 50%)', 'linear-gradient(90deg,#15171a 50%,#ffffff 50%)']),
        swatch('light', 'Light', ['#f5f6f7', '#ffffff']), swatch('dark', 'Dark', ['#1a1d21', '#15171a']))),
    settingRow('Density', 'Compact fits more on screen; comfortable gives rows more room.',
      segmented([{ value: 'comfortable', label: 'Comfortable' }, { value: 'compact', label: 'Compact' }], p.density, v => save(x => { x.density = v; }))),
    settingRow('Text size', 'Scales all text. Ctrl and + or - does the same.', el('div', { class: 'slider-row' }, slider, out)),
    settingRow('Wrap long lines in code', 'When off, wide code blocks scroll sideways instead.',
      toggle(p.code_wrap, v => save(x => { x.code_wrap = v; }), 'Wrap long lines in code')))));
}

// ---------- Privacy and Storage ----------
async function privacy(page) {
  const p = S.prefs;
  const storage = el('div', { class: 'group' }, el('div', { class: 'item muted' }, el('span', { class: 'spinner' }), 'Measuring…'));
  const keyring = el('div', { class: 'hint', text: '' });
  page.append(
    section('Privacy', 'Aylmeri has no account, no telemetry and no update check. It contacts only the Ollama servers you set up, and the hosts inside a scope when you run a task.',
      group(
        settingRow('Allow cloud models', 'When off, models that run on Ollama’s cloud are listed but cannot be used by any conversation or task. When on, each answer is labelled with where it came from, and attached files, evidence and task results are only sent to a cloud model after you agree for that conversation.',
          toggle(p.allow_cloud, v => save(x => { x.allow_cloud = v; }).then(() => refreshModels(true)), 'Allow cloud models')),
        el('div', { class: 'item' }, el('div', { class: 'what' }, el('div', { class: 'name', text: 'Tokens and API keys' }), keyring)))),
    section('What leaves this computer', null, el('div', { class: 'group' },
      el('div', { class: 'item' }, el('div', { class: 'what' }, el('div', { class: 'row' }, locationBadge('on-device', true)), el('div', { class: 'hint', text: 'Nothing. The model runs here and the conversation is stored here.' }))),
      el('div', { class: 'item' }, el('div', { class: 'what' }, el('div', { class: 'row' }, locationBadge('private-server', true)), el('div', { class: 'hint', text: 'Your messages and attachments go to the server address you entered. Use https, or a network you trust.' }))),
      el('div', { class: 'item' }, el('div', { class: 'what' }, el('div', { class: 'row' }, locationBadge('ollama-cloud', true)), el('div', { class: 'hint', text: 'Your typed messages go to Ollama’s servers. Attachments, evidence, host records and task results are held back until you say yes in that conversation. Aylmeri never switches to a cloud model on its own.' }))))),
    section('Storage', 'Everything is kept in your home folder as ordinary files, readable only by your user account.', storage,
      el('div', { class: 'row', style: { 'margin-top': 'var(--s2)' } },
        button('Delete all conversations…', async () => {
          if (!(await confirm('Delete every conversation?', 'All conversations are removed from this computer. Evidence, tasks and reports are kept. This cannot be undone.', 'Delete all'))) return;
          try { const n = await call('chat.deleteAll'); toast(n + ' conversation' + (n === 1 ? '' : 's') + ' deleted', 'ok'); publish('go', { route: 'settings', params: { section: 'privacy' } }); } catch (e) { toastProblem(e); }
        }, { kind: 'danger', ic: 'trash' }))));
  call('secrets.status').then(s => { keyring.textContent = s.detail; }).catch(() => {});
  try {
    const info = await call('storage.info');
    set(storage, info.areas.map(a => el('div', { class: 'item' },
      el('div', { class: 'what' }, el('div', { class: 'name', text: a.name }), el('div', { class: 'mono faint selectable', text: a.path })),
      el('div', { class: 'ctl' }, el('span', { class: 'muted', text: a.files + ' file' + (a.files === 1 ? '' : 's') + ' · ' + fmtBytes(a.bytes) }),
        button('Open folder', () => call('app.reveal', { area: a.name }).catch(toastProblem), { small: true, ic: 'folder' })))));
  } catch (e) { set(storage, problemPanel(asProblem(e))); }
}

// ---------- Advanced ----------
function advanced(page) {
  const p = S.prefs; const paths = S.boot.paths;
  page.append(section('Advanced', null, group(
    settingRow('Write a debug log', 'Records which requests the interface made and how long they took, never their content. Useful when reporting a problem.',
      toggle(p.debug_log, v => save(x => { x.debug_log = v; }), 'Write a debug log')),
    settingRow('Window layout', 'Forget panel sizes and which panels are open.',
      button('Reset layout', async () => { for (const k of ['nav_w', 'insp_w', 'nav_collapsed', 'inspector']) setUI(k, undefined); await call('window.save', S.window).catch(() => {}); toast('Layout reset. It applies the next time Aylmeri starts.', 'ok'); })),
    settingRow('Settings file', 'Save a copy of your settings as JSON, for a backup or to move to another computer. Stored connection tokens are never in it.',
      button('Save a copy…', async () => { try { const p = await call('settings.export', {}); if (p) toast('Saved to ' + p, 'ok'); } catch (e) { toastProblem(asProblem(e)); } }, { ic: 'export' })))),
    ...(extras.settings.advanced ? [extras.settings.advanced()] : []),
    section('Where Aylmeri keeps its files', null, el('div', { class: 'group' }, el('div', { class: 'item' }, el('dl', { class: 'kv selectable mono' },
      el('dt', { text: 'Settings' }), el('dd', { text: paths.Config }), el('dt', { text: 'Data' }), el('dd', { text: paths.Data }),
      el('dt', { text: 'State and log' }), el('dd', { text: paths.State }), el('dt', { text: 'Cache' }), el('dd', { text: paths.Cache }))))));
}

// ---------- About ----------
function about(page) {
  const conn = connection();
  page.append(section('Aylmeri ' + S.boot.version, 'A desktop workspace for security work with models you run through Ollama: ask questions, analyse evidence, run assessment tasks inside a scope you set, and write the report.',
    el('div', { class: 'group' }, el('div', { class: 'item' }, el('dl', { class: 'kv selectable' },
      el('dt', { text: 'Version' }), el('dd', { text: S.boot.version }),
      el('dt', { text: 'License' }), el('dd', { text: 'Apache License 2.0' }),
      el('dt', { text: 'Source' }), el('dd', { class: 'mono', text: 'github.com/montagoc/aylmeri' }),
      el('dt', { text: 'Ollama' }), el('dd', { text: S.models && S.models.version ? S.models.version + ' at ' + (conn ? conn.endpoint : '') : 'Not connected' }),
      el('dt', { text: 'Companion to' }), el('dd', { text: 'The Ultimate BlackArch Linux Book' }))))),
    section('How Aylmeri keeps you in control', null, el('div', { class: 'group' },
      el('div', { class: 'item' }, el('div', { class: 'what' }, el('div', { class: 'name', text: 'A model never decides what is allowed' }), el('div', { class: 'hint', text: 'Every action a model proposes in a task is checked by Aylmeri’s own code against the scope you set: which hosts, which ports, which tools, and when. Anything outside it is refused before any connection is made.' }))),
      el('div', { class: 'item' }, el('div', { class: 'what' }, el('div', { class: 'name', text: 'Findings point at evidence' }), el('div', { class: 'hint', text: 'What a tool observed is stored with its hash. A finding that does not match stored evidence is marked as unverified, not presented as fact.' }))),
      el('div', { class: 'item' }, el('div', { class: 'what' }, el('div', { class: 'name', text: 'Imported text is data' }), el('div', { class: 'hint', text: 'Files, scan output and model answers are shown as text. Aylmeri does not run them, open links in them or load anything from the network to display them.' }))))));
}
