// The model picker and the facts shown about a model.
import { el, icon, fmtBytes, clear } from './dom.js';
import { S, subscribe, refreshModels, currentModel, connection, savePrefs } from './state.js';
import { openMenu, closeMenu, locationBadge, searchInput, LOCATION } from './ui.js';
import { call } from './bridge.js';

export function capabilityBadges(m) {
  const out = [];
  if (m.vision) out.push(el('span', { class: 'badge', title: 'Can read images', text: 'vision' }));
  if (m.tools) out.push(el('span', { class: 'badge', title: 'Can call tools, which tasks use', text: 'tools' }));
  if (m.thinking) out.push(el('span', { class: 'badge', title: 'Can reason before answering', text: 'thinking' }));
  return out;
}

export function modelMeta(m) {
  const parts = [];
  if (m.parameter_size) parts.push(m.parameter_size);
  if (m.quantization) parts.push(m.quantization);
  if (m.size && m.location !== 'ollama-cloud') parts.push(fmtBytes(m.size));
  if (m.loaded) parts.push('loaded' + (m.gpu_percent ? ' · ' + m.gpu_percent + '% GPU' : ''));
  return parts.join(' · ');
}

// modelButton is the control in the top bar. onPick is called with the
// model the user chose.
export function modelButton(onPick) {
  const name = el('span', { class: 'name ellipsis' });
  const slot = el('span', { class: 'row' });
  const btn = el('button', { class: 'btn model-btn', title: 'Choose a model (Ctrl+M)', 'aria-haspopup': 'true',
    on: { click: () => openPicker(btn, onPick) } }, name, slot, icon('down', 13));
  const paint = () => {
    const m = currentModel();
    clear(slot);
    if (S.models && S.models.problem) {
      name.textContent = 'Ollama is not connected';
      slot.append(el('span', { class: 'dot danger' }));
    } else if (!S.sel.model) {
      name.textContent = 'Choose a model';
    } else if (!m) {
      name.textContent = S.sel.model;
      if (S.models) slot.append(el('span', { class: 'badge danger', title: 'This model is not on the connected server', text: 'not found' }));
    } else {
      name.textContent = m.name;
      slot.append(locationBadge(m.location));
    }
  };
  subscribe('models', paint); subscribe('sel', paint);
  paint();
  btn.open = () => openPicker(btn, onPick);
  return btn;
}

export function openPicker(anchor, onPick) {
  const r = anchor.getBoundingClientRect();
  const list = el('div', { class: 'list', role: 'listbox' });
  let rows = []; let focus = 0; let query = '';
  const paint = () => {
    clear(list); rows = [];
    const ml = S.models;
    if (!ml) { list.append(el('div', { class: 'mhead row' }, el('span', { class: 'spinner' }), 'Looking for models…')); return; }
    if (ml.problem) {
      list.append(el('div', { class: 'pad col selectable' }, el('strong', { text: ml.problem.title }),
        el('div', { class: 'muted', text: ml.problem.detail || '' }), el('div', { text: ml.problem.fix || '' })));
      return;
    }
    const all = ml.models.filter(m => m.chat && m.name.toLowerCase().includes(query));
    if (!all.length) {
      list.append(el('div', { class: 'mhead', text: ml.models.some(m => m.chat) ? 'No model matches that.' : 'This server has no chat models yet. Download one in Settings, AI and Models.' }));
      return;
    }
    const groups = [['on-device', 'On this computer'], ['private-server', 'On your server'], ['ollama-cloud', 'Ollama cloud']];
    for (const [loc, title] of groups) {
      const ms = all.filter(m => m.location === loc);
      if (!ms.length) continue;
      list.append(el('div', { class: 'mhead', text: title + (loc === 'ollama-cloud' && ml.cloud_off ? ' (turned off in Settings)' : '') }));
      for (const m of ms) {
        const off = loc === 'ollama-cloud' && ml.cloud_off;
        const row = el('button', { class: 'mrow', role: 'option', disabled: off, 'aria-selected': String(m.name === S.sel.model),
          on: { click: () => { closeMenu(); onPick(m); } } },
          el('span', { class: 'n' }, m.name === (currentModel() || {}).name ? icon('check', 13) : null, el('span', { class: 'ellipsis', text: m.name })),
          locationBadge(m.location),
          el('span', { class: 'meta' }, el('span', { text: modelMeta(m) || (off ? 'Cloud models are turned off' : '') }), capabilityBadges(m)));
        if (!off) rows.push(row);
        list.append(row);
      }
    }
    focus = Math.min(focus, rows.length - 1);
    rows.forEach((x, i) => x.classList.toggle('focus', i === focus));
  };
  const search = searchInput('Search models', (v) => { query = v.trim().toLowerCase(); focus = 0; paint(); });
  const conns = S.prefs.connections || [];
  const conn = connection();
  const foot = el('div', { class: 'foot' },
    el('span', { class: 'ellipsis', text: conn ? conn.name + (S.models && S.models.version ? ' · Ollama ' + S.models.version : '') : '' }),
    el('span', { class: 'row' },
      conns.length > 1 ? el('button', { class: 'btn ghost small', text: 'Switch server', on: { click: (e) => {
        const rr = e.currentTarget.getBoundingClientRect();
        openMenu({ x: rr.left, y: rr.bottom + 4, top: rr.top }, conns.map(c => ({ label: c.name, checked: c.id === S.prefs.active_connection,
          run: async () => { S.prefs = await call('connections.use', { id: c.id }); S.models = null; await refreshModels(true); anchor.open && anchor.open(); } })));
      } } }) : null,
      el('button', { class: 'btn ghost small', title: 'Look again', on: { click: async () => { S.models = null; paint(); await refreshModels(true); paint(); } } }, icon('refresh', 13))));
  const m = openMenu({ x: r.left, y: r.bottom + 4, top: r.top }, [{ node: el('div', { class: 'search' }, search) }, { node: list }, { node: foot }], {
    class: 'picker',
    onKey: (e) => {
      if (e.key === 'Enter' && rows[focus]) { e.preventDefault(); rows[focus].click(); }
    },
  });
  // Arrow keys move through models while the search box keeps focus.
  search.input.addEventListener('keydown', (e) => {
    if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
      e.preventDefault(); e.stopPropagation();
      if (!rows.length) return;
      focus = (focus + (e.key === 'ArrowDown' ? 1 : -1) + rows.length) % rows.length;
      rows.forEach((x, i) => x.classList.toggle('focus', i === focus));
      rows[focus].scrollIntoView({ block: 'nearest' });
    }
  }, true);
  paint();
  search.input.focus();
  refreshModels().then(() => { if (m.isConnected) paint(); });
}

export function locationSentence(m, conn) {
  if (!m) return '';
  if (m.location === 'on-device') return m.name + ' runs on this computer. Nothing you send leaves it.';
  if (m.location === 'private-server') return m.name + ' runs on ' + (conn ? conn.name : 'your server') + '. Messages go to that server.';
  return m.name + ' runs on Ollama’s cloud. Your messages are sent to Ollama’s servers.';
}

export async function rememberModel(m) {
  if (S.prefs.default_model !== m.name) await savePrefs(p => { p.default_model = m.name; });
}

export { LOCATION };
