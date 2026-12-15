// Start-up, the window frame, navigation and keyboard shortcuts.
import { el, icon, clear, set, dayBucket, debounce } from './dom.js';
import { call, on, asProblem } from './bridge.js';
import { S, publish, subscribe, refreshModels, savePrefs, ui, setUI, connection } from './state.js';
import { button, iconButton, openMenu, closeMenu, contextMenu, dialog, toast, toastProblem, searchInput, problemPanel, promptText } from './ui.js';
import { modelButton, rememberModel } from './models.js';
import { chatView, exportConversation, deleteConversation } from './chat.js';
import { settingsView } from './settings.js';
import { runOnboarding } from './onboarding.js';
import './workspace.js';
import { extras } from './extras.js';

const root = document.getElementById('app');
let mainEl, inspEl, navListEl, navItemsEl, statusEl, pickerBtn;
let view = null;
let convQuery = '';
let convs = [];
let currentConvId = null;

const views = { chat: chatView, settings: settingsView, ...extras.views };

const NAV = [
  { route: 'chat', label: 'Chat', icon: 'chat', keys: 'Ctrl+1' },
  ...extras.nav,
  { route: 'settings', label: 'Settings', icon: 'settings', keys: 'Ctrl+,', foot: true },
];

// ---------- Appearance ----------
const media = matchMedia('(prefers-color-scheme: dark)');
function applyAppearance() {
  const p = S.prefs;
  const theme = p.theme === 'system' ? (media.matches ? 'dark' : 'light') : p.theme;
  const html = document.documentElement;
  html.dataset.theme = theme;
  html.dataset.density = p.density;
  html.style.setProperty('--scale', String(p.font_scale || 1));
}
media.addEventListener('change', () => S.prefs && applyAppearance());

// ---------- Start ----------
async function start() {
  try {
    S.boot = await call('boot');
  } catch (e) {
    root.className = 'app bare';
    root.removeAttribute('aria-busy');
    set(root, el('div', { class: 'main' }, el('div', { class: 'empty' }, el('div', { class: 'glyph' }, icon('alert', 22)),
      el('h2', { text: 'Aylmeri could not start' }), problemPanel(asProblem(e)),
      el('p', { class: 'muted', text: 'Nothing was changed or deleted. Fix the problem above and start Aylmeri again.' }))));
    return;
  }
  S.prefs = S.boot.preferences;
  S.window = S.boot.window || {};
  applyAppearance();
  subscribe('prefs', applyAppearance);
  on('preferences', (p) => { S.prefs = p; publish('prefs', p); });
  await refreshModels();
  if (!S.prefs.onboarding_done) {
    root.className = 'app bare';
    await runOnboarding(root);
  }
  buildShell();
  root.removeAttribute('aria-busy');
  const last = ui('route', 'chat');
  if (S.prefs.start_in === 'last' && ui('conversation')) go('chat', { id: ui('conversation') });
  else if (S.prefs.start_in === 'last' && views[last]) go(last);
  else go('chat');
  if (S.boot.migration && !ui('migration_seen')) showMigration(S.boot.migration);
}

function showMigration(m) {
  setUI('migration_seen', true);
  dialog({
    title: 'Your earlier workspace was brought forward', icon: 'info',
    body: el('div', { class: 'col' }, el('p', { class: 'muted', text: 'Aylmeri found data from version ' + m.from + '. Nothing was deleted.' }),
      el('ul', { class: 'selectable', style: { margin: '0', 'padding-left': '1.2em' } }, (m.actions || []).map(a => el('li', { text: a })))),
    actions: [{ label: 'OK', kind: 'primary', focus: true }],
  });
}

// ---------- Shell ----------
function buildShell() {
  root.className = 'app';
  if (ui('nav_collapsed', false)) root.classList.add('nav-collapsed');
  if (!ui('inspector', true)) root.classList.add('insp-hidden');
  if (ui('nav_w')) root.style.setProperty('--nav-w', ui('nav_w') + 'px');
  if (ui('insp_w')) root.style.setProperty('--insp-w', ui('insp_w') + 'px');

  pickerBtn = modelButton(async (m) => {
    await rememberModel(m).catch(() => {});
    if (view === chatView) await chatView.pickModel(m);
    else { S.sel = { connection: m.connection, model: m.name }; publish('sel'); }
  });
  const top = el('header', { class: 'topbar' },
    iconButton('panelLeft', 'Show or hide the sidebar (Ctrl+B)', toggleNav),
    menubar(),
    el('span', { class: 'sep' }),
    pickerBtn,
    el('span', { class: 'grow' }),
    extras.topbar(),
    iconButton('panelRight', 'Show or hide the context panel (Ctrl+J)', toggleInspector));

  navItemsEl = el('div', { class: 'nav-items' });
  navListEl = el('div', { class: 'nav-list', role: 'list' });
  const search = searchInput('Search conversations', debounce((v) => { convQuery = v; loadConversations(); }, 150), { id: 'conv-search' });
  const nav = el('nav', { class: 'nav', 'aria-label': 'Sections' },
    el('div', { class: 'nav-head' }, el('button', { class: 'btn primary new', title: 'New conversation (Ctrl+N)', on: { click: () => go('chat', {}) } },
      icon('plus', 15), el('span', { class: 'label', text: 'New conversation' }))),
    navItemsEl,
    el('div', { class: 'nav-section' }, 'Conversations'),
    el('div', { class: 'nav-search' }, search),
    navListEl,
    el('div', { class: 'nav-foot' }, NAV.filter(n => n.foot).map(navButton)),
    resizer('right', 'nav_w', '--nav-w', 190, 420));
  for (const n of NAV.filter(n => !n.foot)) navItemsEl.append(navButton(n));

  mainEl = el('main', { class: 'main' });
  inspEl = el('div', { class: 'insp-scroll' });
  const inspWrap = el('aside', { class: 'inspector', 'aria-label': 'Context' }, resizer('left', 'insp_w', '--insp-w', 240, 520), inspEl);
  statusEl = el('footer', { class: 'statusbar' });
  set(root, top, nav, mainEl, inspWrap, statusEl);
  wireOnce();
  loadConversations();
  paintStatus();
}

let wired = false;
function wireOnce() {
  if (wired) return;
  wired = true;
  subscribe('go', ({ route, params }) => go(route, params));
  subscribe('go-command', (name) => command(name));
  subscribe('route-id', (id) => { currentConvId = id; setUI('conversation', id); loadConversations(); });
  subscribe('inspector', drawInspector);
  subscribe('models', paintStatus);
  subscribe('prefs', paintStatus);
  subscribe('status', paintStatus);
  subscribe('open-picker', () => pickerBtn.open());
  subscribe('refresh-models', async () => { await refreshModels(true); if (view === chatView && !chatView.conversationId()) go('chat', {}); });
  subscribe('nav-counts', paintNavCounts);
  on('chat.list', loadConversations);
  on('chat.done', () => { refreshModels(true); });
  on('files.dropped', (paths) => publish('files.dropped', paths));
  extras.start();
  window.addEventListener('focus', debounce(() => refreshModels(), 300));
  document.addEventListener('keydown', onKey);
  document.addEventListener('contextmenu', onContext);
}

function navButton(n) {
  return el('button', { class: 'nav-item', data: { route: n.route }, title: n.label + (n.keys ? ' (' + n.keys + ')' : ''),
    on: { click: () => go(n.route) } }, icon(n.icon, 16), el('span', { class: 'label', text: n.label }), el('span', { class: 'count', data: { count: n.route } }));
}

function paintNavCounts(counts) {
  for (const [route, c] of Object.entries(counts || {})) {
    const node = root.querySelector('.count[data-count="' + route + '"]');
    if (!node) continue;
    node.textContent = c && c.n ? String(c.n) : '';
    node.classList.toggle('alert', !!(c && c.alert));
  }
}

function resizer(side, key, prop, min, max) {
  const r = el('div', { class: 'resizer ' + side, role: 'separator', 'aria-orientation': 'vertical', title: 'Drag to resize. Double-click to reset.' });
  r.addEventListener('dblclick', () => { root.style.removeProperty(prop); setUI(key, null); });
  r.addEventListener('pointerdown', (e) => {
    e.preventDefault();
    r.setPointerCapture(e.pointerId); r.classList.add('dragging'); document.body.classList.add('resizing');
    const move = (ev) => {
      const w = side === 'right' ? ev.clientX : innerWidth - ev.clientX;
      const v = Math.max(min, Math.min(max, w));
      root.style.setProperty(prop, v + 'px'); setUI(key, v);
    };
    const up = () => { r.classList.remove('dragging'); document.body.classList.remove('resizing'); r.removeEventListener('pointermove', move); r.removeEventListener('pointerup', up); };
    r.addEventListener('pointermove', move); r.addEventListener('pointerup', up);
  });
  return r;
}

function toggleNav() { setUI('nav_collapsed', root.classList.toggle('nav-collapsed')); }
function toggleInspector() {
  // In a narrow window the panel floats and starts closed.
  if (matchMedia('(max-width: 1099px)').matches) { root.classList.toggle('insp-open'); return; }
  setUI('inspector', !root.classList.toggle('insp-hidden'));
}

// ---------- Navigation ----------
async function go(route, params = {}) {
  if (!views[route]) route = 'chat';
  closeMenu();
  if (view && view.unmount) view.unmount();
  view = views[route];
  S.route = route;
  setUI('route', route);
  if (route === 'chat') { currentConvId = params.id || null; setUI('conversation', currentConvId); }
  for (const b of root.querySelectorAll('.nav-item')) b.classList.toggle('active', b.dataset.route === route);
  paintConversations();
  clear(mainEl);
  try { await view.mount(mainEl, params); }
  catch (e) { set(mainEl, el('div', { class: 'pad' }, problemPanel(asProblem(e)))); }
  drawInspector();
}

function drawInspector() {
  if (!inspEl) return;
  clear(inspEl);
  // A screen with nothing to put in the context panel does not get an empty one.
  root.classList.toggle('insp-none', !(view && view.inspector));
  if (view && view.inspector) view.inspector(inspEl);
}

// ---------- Conversation list ----------
async function loadConversations() {
  try { convs = await call('chat.list', { query: convQuery }); } catch (e) { convs = []; }
  paintConversations();
}

function paintConversations() {
  if (!navListEl) return;
  clear(navListEl);
  if (!convs.length) {
    navListEl.append(el('div', { class: 'faint', style: { padding: 'var(--s2)', 'font-size': 'var(--fs-sm)' },
      text: convQuery ? 'No conversation matches “' + convQuery + '”.' : 'Conversations you start are kept here, on this computer.' }));
    return;
  }
  let bucket = '';
  for (const c of convs) {
    const b = convQuery ? '' : dayBucket(c.updated);
    if (b !== bucket) { bucket = b; navListEl.append(el('div', { class: 'nav-section', style: { padding: 'var(--s2) var(--s1) var(--s0)' }, text: b })); }
    navListEl.append(el('div', { class: 'conv' + (S.route === 'chat' && c.id === currentConvId ? ' active' : ''), role: 'listitem', tabIndex: 0, title: c.title,
      on: { click: () => go('chat', { id: c.id }), keydown: (e) => { if (e.key === 'Enter') go('chat', { id: c.id }); if (e.key === 'F2') renameConversation(c); if (e.key === 'Delete') deleteConversation(c.id, c.title); },
        contextmenu: (e) => { e.stopPropagation(); contextMenu(e, convMenu(c)); } } },
      el('div', { class: 'title', text: c.title }), c.snippet ? el('div', { class: 'snippet', text: c.snippet }) : null));
  }
}

function convMenu(c) {
  return [
    { label: 'Open', icon: 'chat', run: () => go('chat', { id: c.id }) },
    { label: 'Rename…', icon: 'edit', keys: 'F2', run: () => renameConversation(c) },
    { label: 'Export as Markdown…', icon: 'export', run: () => exportConversation('md', c.id) },
    { label: 'Export as JSON…', icon: 'export', run: () => exportConversation('json', c.id) },
    { sep: true },
    { label: 'Delete', icon: 'trash', danger: true, keys: 'Del', run: () => deleteConversation(c.id, c.title) },
  ];
}

async function renameConversation(c) {
  const title = await promptText('Rename conversation', 'Title', c.title, 'Rename');
  if (!title) return;
  try { await call('chat.rename', { id: c.id, title }); if (c.id === currentConvId) go('chat', { id: c.id }); }
  catch (e) { toastProblem(e); }
}

// ---------- Status bar ----------
function paintStatus() {
  if (!statusEl) return;
  const ml = S.models; const conn = connection();
  const left = [];
  if (!ml) left.push(el('span', { class: 'item' }, el('span', { class: 'spinner' }), 'Connecting to Ollama…'));
  else if (ml.problem) left.push(el('button', { class: 'item', title: ml.problem.detail + ' ' + (ml.problem.fix || ''), on: { click: () => go('settings', { section: 'models' }) } }, el('span', { class: 'dot danger' }), ml.problem.title));
  else {
    left.push(el('button', { class: 'item', title: 'Connection settings', on: { click: () => go('settings', { section: 'models' }) } }, el('span', { class: 'dot ok' }),
      (conn ? conn.name : 'Ollama') + (ml.version ? ' · Ollama ' + ml.version : '')));
    const loaded = ml.models.filter(m => m.loaded);
    for (const m of loaded) left.push(el('span', { class: 'item', title: 'Loaded in memory' }, icon('bolt', 11), m.name + (m.gpu_percent ? ' · ' + m.gpu_percent + '% GPU' : '')));
    if (ml.kind !== 'local' && !ml.encrypted) left.push(el('span', { class: 'item', title: 'This connection is not encrypted' }, el('span', { class: 'dot warn' }), 'Not encrypted'));
  }
  const right = [];
  if (!S.prefs.allow_cloud) right.push(el('span', { class: 'item', title: 'Cloud models are turned off in Settings, Privacy and Storage' }, icon('lock', 11), 'Local only'));
  right.push(...extras.status());
  right.push(el('span', { class: 'item faint', text: 'Aylmeri ' + S.boot.version }));
  set(statusEl, left, el('span', { class: 'grow' }), right);
}

// ---------- Menus and commands ----------
function menubar() {
  const defs = {
    File: () => [
      { label: 'New conversation', icon: 'plus', keys: 'Ctrl+N', run: () => command('new') },
      { label: 'Attach files…', icon: 'attach', keys: 'Ctrl+U', run: () => command('attach') },
      ...extras.fileMenu(command),
      { sep: true },
      { label: 'Export conversation…', icon: 'export', keys: 'Ctrl+E', run: () => command('export'), disabled: !(view === chatView && chatView.conversationId()) },
      { sep: true },
      { label: 'Quit', keys: 'Ctrl+Q', run: () => command('quit') },
    ],
    Edit: () => [
      { label: 'Search conversations', icon: 'search', keys: 'Ctrl+K', run: () => command('search') },
      { label: 'Rename conversation', icon: 'edit', keys: 'F2', run: () => command('rename'), disabled: !(view === chatView && chatView.conversationId()) },
      { label: 'Delete conversation', icon: 'trash', run: () => command('delete'), disabled: !(view === chatView && chatView.conversationId()) },
      { sep: true },
      { label: 'Settings', icon: 'settings', keys: 'Ctrl+,', run: () => go('settings') },
    ],
    View: () => [
      { label: 'Sidebar', checked: !root.classList.contains('nav-collapsed'), keys: 'Ctrl+B', run: toggleNav },
      { label: 'Context panel', checked: !root.classList.contains('insp-hidden'), keys: 'Ctrl+J', run: toggleInspector },
      { sep: true },
      ...['system', 'light', 'dark'].map(t => ({ label: { system: 'Follow the system theme', light: 'Light theme', dark: 'Dark theme' }[t], checked: S.prefs.theme === t,
        run: () => savePrefs(p => { p.theme = t; }).catch(toastProblem) })),
      { sep: true },
      { label: 'Larger text', keys: 'Ctrl++', run: () => command('zoom-in') },
      { label: 'Smaller text', keys: 'Ctrl+-', run: () => command('zoom-out') },
      { label: 'Normal text size', keys: 'Ctrl+0', run: () => command('zoom-reset') },
    ],
    Go: () => NAV.map(n => ({ label: n.label, icon: n.icon, keys: n.keys, checked: undefined, run: () => go(n.route) })),
    Help: () => [
      { label: 'Keyboard shortcuts', keys: 'Ctrl+/', run: () => command('shortcuts') },
      { label: 'Show the setup guide again', run: () => command('onboarding') },
      { sep: true },
      { label: 'About Aylmeri', icon: 'info', run: () => go('settings', { section: 'about' }) },
    ],
  };
  const bar = el('div', { class: 'menubar', role: 'menubar' });
  for (const [name, items] of Object.entries(defs)) {
    const b = el('button', { role: 'menuitem', 'aria-haspopup': 'true', text: name });
    const open = () => {
      const r = b.getBoundingClientRect();
      for (const x of bar.children) x.classList.remove('open');
      b.classList.add('open');
      openMenu({ x: r.left, y: r.bottom + 2 }, items(), { onClose: () => b.classList.remove('open') });
    };
    b.addEventListener('click', (e) => { e.stopPropagation(); open(); });
    b.addEventListener('mouseenter', () => { if (bar.querySelector('.open') && !b.classList.contains('open')) open(); });
    bar.append(b);
  }
  document.addEventListener('mousedown', () => { for (const x of bar.children) x.classList.remove('open'); });
  return bar;
}

const SHORTCUTS = [
  ['New conversation', 'Ctrl+N'], ['Send message', 'Enter'], ['New line in a message', 'Shift+Enter'], ['Stop the answer', 'Esc'],
  ['Choose a model', 'Ctrl+M'], ['Attach files', 'Ctrl+U'], ['Search conversations', 'Ctrl+K'], ['Rename conversation', 'F2'],
  ['Export conversation', 'Ctrl+E'], ['Show or hide the sidebar', 'Ctrl+B'], ['Show or hide the context panel', 'Ctrl+J'],
  ['Go to a section', 'Ctrl+1 … Ctrl+' + (NAV.length - 1)], ['Settings', 'Ctrl+,'], ['Larger or smaller text', 'Ctrl++ / Ctrl+-'],
  ['Focus the message box', 'Ctrl+L'], ['Keyboard shortcuts', 'Ctrl+/'], ['Quit', 'Ctrl+Q'],
  ...extras.shortcuts,
];

async function command(name) {
  switch (name) {
    case 'new': return go('chat', {});
    case 'attach': if (view !== chatView) await go('chat', currentConvId ? { id: currentConvId } : {}); return chatView.command('attach');
    case 'export': case 'rename': case 'delete': case 'stop': return view === chatView && chatView.command(name);
    case 'search': { if (root.classList.contains('nav-collapsed')) toggleNav(); const i = document.getElementById('conv-search'); i && i.focus(); return; }
    case 'quit': return call('app.quit').catch(() => {});
    case 'zoom-in': case 'zoom-out': case 'zoom-reset': {
      const cur = S.prefs.font_scale || 1;
      const next = name === 'zoom-reset' ? 1 : Math.max(0.8, Math.min(1.5, Math.round((cur + (name === 'zoom-in' ? 0.1 : -0.1)) * 10) / 10));
      return savePrefs(p => { p.font_scale = next; }).catch(toastProblem);
    }
    case 'shortcuts':
      return dialog({ title: 'Keyboard shortcuts', body: el('div', { class: 'kv', style: { 'grid-template-columns': '1fr max-content', 'font-size': 'var(--fs-md)' } },
        SHORTCUTS.flatMap(([what, keys]) => [el('dd', { text: what }), el('dt', null, el('kbd', { text: keys }))])),
        actions: [{ label: 'Close', kind: 'primary', focus: true }] });
    case 'onboarding':
      if (view && view.unmount) view.unmount();
      view = null;
      root.className = 'app bare';
      await runOnboarding(root, true);
      buildShell();
      return go('chat', {});
    default: return extras.command(name, { go, view: () => view });
  }
}

function onKey(e) {
  const mod = e.ctrlKey || e.metaKey;
  const k = e.key.toLowerCase();
  if (document.querySelector('.scrim')) return; // a dialog is open
  if (e.key === 'Escape' && view === chatView && !document.querySelector('.menu')) { chatView.command('stop'); return; }
  if (e.key === 'Escape' && view && view.back && !document.querySelector('.menu') && !/^(input|textarea|select)$/i.test(e.target.tagName)) { if (view.back()) e.preventDefault(); return; }
  if (e.key === 'F2' && view === chatView && !/^(input|textarea)$/i.test(e.target.tagName)) { e.preventDefault(); return command('rename'); }
  if (!mod) return;
  const map = { n: 'new', u: 'attach', e: 'export', k: 'search', q: 'quit', '/': 'shortcuts', '=': 'zoom-in', '+': 'zoom-in', '-': 'zoom-out', '0': 'zoom-reset' };
  if (k === 'b') { e.preventDefault(); return toggleNav(); }
  if (k === 'j') { e.preventDefault(); return toggleInspector(); }
  if (k === 'm') { e.preventDefault(); return pickerBtn.open(); }
  if (k === 'l') { e.preventDefault(); if (view !== chatView) go('chat', currentConvId ? { id: currentConvId } : {}); else chatView.command('focus'); return; }
  if (k === ',') { e.preventDefault(); return go('settings'); }
  if (/^[1-9]$/.test(k)) { const n = NAV[Number(k) - 1]; if (n) { e.preventDefault(); go(n.route); } return; }
  const extra = extras.keys[k];
  if (extra && !e.shiftKey) { e.preventDefault(); return command(extra); }
  if (map[k]) { e.preventDefault(); command(map[k]); }
}

// A context menu for text: the web view's own menu is turned off, so
// copy and paste are offered here.
function onContext(e) {
  const t = e.target;
  const editable = t.closest && t.closest('input, textarea');
  const selection = String(getSelection());
  if (!editable && !selection) { e.preventDefault(); return; }
  const items = [];
  if (editable) {
    const has = editable.selectionStart !== editable.selectionEnd;
    const picked = () => editable.value.slice(editable.selectionStart, editable.selectionEnd);
    items.push({ label: 'Cut', disabled: !has, keys: 'Ctrl+X', run: async () => { await call('clipboard.write', { text: picked() }); editable.setRangeText('', editable.selectionStart, editable.selectionEnd, 'end'); editable.dispatchEvent(new Event('input', { bubbles: true })); } },
      { label: 'Copy', disabled: !has, keys: 'Ctrl+C', run: () => call('clipboard.write', { text: picked() }) },
      { label: 'Paste', keys: 'Ctrl+V', run: async () => { const text = await call('clipboard.read'); editable.focus(); editable.setRangeText(text || '', editable.selectionStart, editable.selectionEnd, 'end'); editable.dispatchEvent(new Event('input', { bubbles: true })); } },
      { sep: true },
      { label: 'Select all', keys: 'Ctrl+A', run: () => { editable.focus(); editable.select(); } });
  } else {
    items.push({ label: 'Copy', icon: 'copy', keys: 'Ctrl+C', run: () => call('clipboard.write', { text: selection }).then(() => toast('Copied', 'ok', 1200)) });
  }
  contextMenu(e, items);
}

window.addEventListener('error', (e) => console.error('ui error', e.message, e.filename, e.lineno));
start();
