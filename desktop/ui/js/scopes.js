// Scopes: the boundary a task may act inside, edited in one place and
// kept as ordinary JSON files. Validation happens in Go; this file only
// puts a form around it.
import { el, icon, clear, fmtTime } from './dom.js';
import { call, asProblem } from './bridge.js';
import { S, publish, savePrefs } from './state.js';
import { button, iconButton, dialog, confirm, toast, toastProblem, field, toggle, settingRow, problemPanel } from './ui.js';
import { pick } from './parts.js';

const pad = (n) => String(n).padStart(2, '0');
function toLocalInput(iso) {
  const d = new Date(iso);
  if (isNaN(d)) return '';
  return d.getFullYear() + '-' + pad(d.getMonth() + 1) + '-' + pad(d.getDate()) + 'T' + pad(d.getHours()) + ':' + pad(d.getMinutes());
}
function fromLocalInput(v) {
  if (!v) return null;
  const d = new Date(v);
  return isNaN(d) ? null : d.toISOString();
}
const splitList = (s) => String(s || '').split(/[\s,;]+/).map(x => x.trim()).filter(Boolean);

async function actionList() {
  try { return await call('actions.list', {}); } catch (e) { return []; }
}

// scopeDialog opens the editor for a new scope, a saved one, or a scope
// loaded from a file. Resolves with the saved ScopeView or null.
export async function scopeDialog(existing) {
  const e = existing || {};
  const actions = await actionList();
  const hours = S.prefs.scope_validity_hours || 24;
  const name = el('input', { class: 'input', value: e.name || '', placeholder: 'For example: Internal web servers, ticket 421', 'data-autofocus': true });
  const auth = el('input', { class: 'input', value: e.authorization || '', placeholder: 'Who authorized this assessment and under what reference' });
  const before = el('input', { class: 'input', type: 'datetime-local', value: toLocalInput(e.not_before || new Date()) });
  const after = el('input', { class: 'input', type: 'datetime-local', value: toLocalInput(e.not_after || new Date(Date.now() + hours * 3600e3)) });
  const targets = el('textarea', { class: 'textarea mono', rows: 2, placeholder: '192.0.2.10, 192.0.2.0/29' });
  targets.value = (e.targets || []).join('\n');
  const ports = el('input', { class: 'input mono', value: (e.ports || []).join(', '), placeholder: '22, 80, 443', spellcheck: 'false' });
  const budgets = e.budgets || { max_tool_calls: S.prefs.task_max_tool_calls || 20, max_model_calls: S.prefs.task_max_model_calls || 24, max_output_bytes: 16384, tool_timeout_ms: 3000, min_tool_interval_ms: 250 };
  const num = (val, attrs) => el('input', { class: 'input', type: 'number', value: val, ...attrs });
  const maxTools = num(budgets.max_tool_calls, { min: 1, max: 1000, step: 1 });
  const maxModel = num(budgets.max_model_calls, { min: 1, max: 1000, step: 1 });
  const maxBytes = num(budgets.max_output_bytes, { min: 1, max: 1048576, step: 1024 });
  const timeout = num(budgets.tool_timeout_ms, { min: 1, max: 30000, step: 500 });
  const interval = num(budgets.min_tool_interval_ms, { min: 0, max: 60000, step: 50 });

  const chosen = new Set((e.tools || []).length ? e.tools : ['scope_summary']);
  const toolsBox = el('div', { class: 'tool-checks' }, actions.map(a => {
    const box = el('input', { type: 'checkbox', checked: chosen.has(a.name) });
    box.addEventListener('change', () => { if (box.checked) chosen.add(a.name); else chosen.delete(a.name); });
    return el('label', { class: 'tool-check', title: a.summary },
      box, el('span', { class: 'grow' }, el('span', { class: 'name', text: a.title }), el('span', { class: 'faint mono', text: a.name })),
      el('span', { class: 'badge ' + (a.effect === 'probe' ? 'warn' : ''), text: a.effect === 'probe' ? 'contacts target' : 'read only' }));
  }));
  if (!actions.length) toolsBox.append(el('div', { class: 'faint', text: 'The list of built-in actions could not be loaded.' }));

  const err = el('div');
  const form = el('div', { class: 'col', style: { gap: 'var(--s3)' } },
    el('div', { class: 'grid2' }, field('Name', name), field('Authorization', auth)),
    el('div', { class: 'grid2' }, field('Valid from', before), field('Valid until', after, 'Outside this window every proposed action is refused.'),
    ),
    field('Targets', targets, 'IP addresses or CIDR ranges only, separated by commas or new lines. Hostnames are not accepted, so a DNS answer cannot move a target out of scope.'),
    field('Ports', ports, 'The only ports an action may touch, separated by commas.'),
    el('div', { class: 'field' }, el('label', { text: 'Allowed tools' }),
      el('div', { class: 'hint', text: 'Only these built-in actions can be proposed inside this scope. Outside tools are never run by Aylmeri.' }), toolsBox),
    el('details', null, el('summary', { class: 'muted', text: 'Task limits' }),
      el('div', { class: 'grid2', style: { 'margin-top': 'var(--s2)' } },
        field('Tool calls at most', maxTools), field('Model calls at most', maxModel),
        field('Raw output bytes per call', maxBytes), field('Tool timeout (ms)', timeout),
        field('Minimum gap between calls (ms)', interval))),
    el('p', { class: 'faint', text: 'Aylmeri checks every proposed action against this scope in Go before anything happens. The model cannot widen it.' }),
    err);
  const box = await dialog({
    title: e.id ? 'Edit scope' : 'New scope', wide: true, icon: 'shield', body: form,
    actions: [
      { label: 'Open a scope file…', left: true, run: async () => {
        try {
          const v = await call('dialog.scopeFile', {});
          if (v) fillFrom(v, { name, auth, before, after, targets, ports, maxTools, maxModel, maxBytes, timeout, interval, chosen, toolsBox });
        } catch (er) { setErr(err, asProblem(er)); }
        return false;
      } },
      { label: 'Cancel', value: null },
      { label: 'Save scope', kind: 'primary', run: async () => {
        const nb = fromLocalInput(before.value), na = fromLocalInput(after.value);
        if (!nb || !na) { setErr(err, { title: 'Both dates are required', detail: 'Choose when the scope starts and when it ends.' }); return false; }
        const payload = {
          id: e.id || '', name: name.value, authorization: auth.value, not_before: nb, not_after: na,
          targets: splitList(targets.value), ports: splitList(ports.value).map(Number).filter(n => Number.isInteger(n)),
          tools: [...chosen],
          budgets: { max_tool_calls: Number(maxTools.value), max_model_calls: Number(maxModel.value), max_output_bytes: Number(maxBytes.value), tool_timeout_ms: Number(timeout.value), min_tool_interval_ms: Number(interval.value) },
        };
        try {
          const saved = await call('scopes.save', payload);
          toast('Scope “' + saved.name + '” saved', 'ok');
          return saved;
        } catch (er) { setErr(err, asProblem(er)); return false; }
      } },
    ],
  });
  // dialog resolves with the action's value; for run returning saved it is the saved object.
  return box && typeof box === 'object' ? box : null;
}

function setErr(slot, p) {
  clear(slot);
  slot.append(problemPanel({ title: p.title || 'The scope could not be saved', detail: p.detail || '', fix: p.fix || '' }));
}

function fillFrom(v, f) {
  f.name.value = v.name || '';
  f.auth.value = v.authorization || '';
  f.before.value = toLocalInput(v.not_before);
  f.after.value = toLocalInput(v.not_after);
  f.targets.value = (v.targets || []).join('\n');
  f.ports.value = (v.ports || []).join(', ');
  f.chosen.clear();
  for (const t of v.tools || []) f.chosen.add(t);
  for (const box of f.toolsBox.querySelectorAll('input[type=checkbox]')) {
    const label = box.closest('label');
    const code = label.querySelector('.mono');
    box.checked = f.chosen.has(code ? code.textContent : '');
  }
  const b = v.budgets || {};
  if (b.max_tool_calls) f.maxTools.value = b.max_tool_calls;
  if (b.max_model_calls) f.maxModel.value = b.max_model_calls;
  if (b.max_output_bytes) f.maxBytes.value = b.max_output_bytes;
  if (b.tool_timeout_ms) f.timeout.value = b.tool_timeout_ms;
  if (b.min_tool_interval_ms !== undefined) f.interval.value = b.min_tool_interval_ms;
}

// pickScope shows the saved scopes and lets the user choose, create or
// clear one. Resolves with a ScopeView, null for "no scope", or
// undefined when the user cancels.
export async function pickScope(currentId) {
  let scopes;
  try { scopes = await call('scopes.list', {}); } catch (e) { toastProblem(e); return undefined; }
  let selected = currentId || '';
  let box;
  const list = el('div', { class: 'pick picklist' });
  const paint = () => {
    clear(list);
    if (!scopes.length) {
      list.append(el('div', { class: 'faint', style: { padding: 'var(--s3)' }, text: 'No scopes saved yet. Create one to describe what you are authorized to test.' }));
      return;
    }
    for (const s of scopes) {
      const b = el('button', { role: 'option', 'aria-pressed': String(s.id === selected), data: { id: s.id }, on: {
        click: () => {
          selected = s.id;
          for (const x of list.children) x.setAttribute('aria-pressed', String(x.dataset.id === selected));
          editBtn.disabled = !selected;
        },
        dblclick: () => { selected = s.id; box && box.close('use'); },
      } },
        el('div', { class: 'grow', style: { 'min-width': '0' } },
          el('div', { class: 'row wrap' }, el('span', { class: 'ellipsis', text: s.name }),
            s.error ? el('span', { class: 'badge danger', text: 'unreadable' }) : el('span', { class: 'badge ' + (s.active ? 'ok' : 'warn'), text: s.active ? 'active now' : 'outside its window' })),
          el('div', { class: 'faint ellipsis', style: { 'font-size': 'var(--fs-xs)' }, text: s.error || ((s.targets || []).slice(0, 4).join(', ') + ((s.targets || []).length > 4 ? ' +' + (s.targets.length - 4) : '') + ' · ports ' + (s.ports || []).join(', ') + ' · until ' + fmtTime(s.not_after)) })));
      list.append(b);
    }
  };
  const editBtn = button('Edit selected scope…', async () => {
    const s = scopes.find(x => x.id === selected);
    if (!s) return;
    const saved = await scopeDialog(s);
    if (saved) { scopes = await call('scopes.list', {}); selected = saved.id; paint(); editBtn.disabled = !selected; }
  }, { small: true, ic: 'edit' });
  editBtn.disabled = !selected;
  const newBtn = button('New scope…', async () => {
    const saved = await scopeDialog(null);
    if (saved) { scopes = await call('scopes.list', {}); selected = saved.id; paint(); editBtn.disabled = !selected; }
  }, { small: true, ic: 'plus' });
  const removeBtn = button('Remove scope from this conversation', () => box && box.close('none'), { small: true, kind: 'ghost' });
  const p = dialog({
    title: 'Authorized scope', wide: true, icon: 'shield',
    body: el('div', { class: 'col' },
      el('p', { class: 'muted', text: 'A task can only act inside a scope: the hosts, ports, tools and time window you are authorized for. Choosing a scope does not start anything.' }),
      list,
      el('div', { class: 'row wrap' }, newBtn, editBtn, removeBtn)),
    actions: [{ label: 'Cancel', value: null }, { label: 'Use this scope', kind: 'primary', value: 'use', run: () => !!selected }],
  });
  box = list.closest('.dialog');
  paint();
  const use = await p;
  if (use === 'none') return null;
  if (use === 'use' || use === true) return scopes.find(s => s.id === selected) || null;
  return undefined;
}

// scopeSummaryLines returns the plain-language facts of a scope.
export function scopeFacts(s, limit = 6) {
  if (!s) return [];
  if (s.error) return ['This scope file could not be read: ' + s.error];
  const out = [];
  out.push((s.targets || []).length + (s.targets.length === 1 ? ' target: ' : ' targets: ') + (s.targets || []).slice(0, limit).join(', ') + ((s.targets || []).length > limit ? ' +' + (s.targets.length - limit) : ''));
  out.push('Ports: ' + (s.ports || []).join(', '));
  out.push('Tools: ' + (s.tools || []).join(', '));
  out.push('Window: ' + fmtTime(s.not_before) + ' to ' + fmtTime(s.not_after));
  return out;
}

// The Scope and Approvals page in Settings.
export function scopesSettings(page) {
  const p = S.prefs;
  const hourInput = el('input', { class: 'input', type: 'number', min: 1, max: 720, value: p.scope_validity_hours || 24 });
  const toolsInput = el('input', { class: 'input', type: 'number', min: 1, max: 1000, value: p.task_max_tool_calls || 20 });
  const modelsInput = el('input', { class: 'input', type: 'number', min: 1, max: 1000, value: p.task_max_model_calls || 24 });
  const listBox = el('div', { class: 'group' }, el('div', { class: 'item muted' }, el('span', { class: 'spinner' }), 'Loading scopes…'));

  const saveDefaults = async () => {
    try {
      await savePrefs(x => {
        x.scope_validity_hours = Math.max(1, Math.min(720, Math.trunc(Number(hourInput.value) || 24)));
        x.task_max_tool_calls = Math.max(1, Math.min(1000, Math.trunc(Number(toolsInput.value) || 20)));
        x.task_max_model_calls = Math.max(1, Math.min(1000, Math.trunc(Number(modelsInput.value) || 24)));
      });
      toast('Scope defaults saved', 'ok', 1500);
    } catch (e) { toastProblem(asProblem(e)); }
  };

  const paintScopes = async () => {
    let scopes;
    try { scopes = await call('scopes.list', {}); } catch (e) { clear(listBox); listBox.append(el('div', { class: 'item' }, problemPanel(asProblem(e)))); return; }
    clear(listBox);
    if (!scopes.length) {
      listBox.append(el('div', { class: 'item' }, el('div', { class: 'what' }, el('div', { class: 'hint', text: 'No scopes saved yet. Create one here or from the scope button in the message box.' })),
        el('div', { class: 'ctl' }, button('New scope…', async () => { if (await scopeDialog(null)) paintScopes(); }, { kind: 'primary', ic: 'plus' }))));
      return;
    }
    for (const s of scopes) {
      listBox.append(el('div', { class: 'item' },
        el('div', { class: 'what' },
          el('div', { class: 'row wrap' }, el('span', { class: 'name', text: s.name }), s.error ? el('span', { class: 'badge danger', text: 'unreadable' }) : el('span', { class: 'badge ' + (s.active ? 'ok' : 'warn'), text: s.active ? 'active now' : 'outside its window' })),
          el('div', { class: 'hint', text: s.error || (scopeFacts(s, 4).join(' · ')) })),
        el('div', { class: 'ctl' },
          button('Edit', async () => { if (await scopeDialog(s)) paintScopes(); }, { small: true }),
          iconButton('trash', 'Delete this scope', async () => {
            if (!(await confirm('Delete the scope “' + s.name + '”?', 'Saved tasks keep their own copy of the scope that was in force. The scope can no longer be chosen for new tasks.', 'Delete'))) return;
            try { await call('scopes.delete', { id: s.id }); paintScopes(); toast('Scope deleted', 'ok', 1500); } catch (e) { toastProblem(asProblem(e)); }
          }, { small: true }))));
    }
  };

  const defaults = el('section', { class: 'section' },
    el('h2', { text: 'Scope and Approvals' }),
    el('p', { class: 'lede', text: 'A task can only act inside a scope you write: which hosts, which ports, which built-in tools, and for how long. Aylmeri checks every proposed action against the scope in its own Go code before anything happens. The model is never asked whether an action is allowed.' }),
    el('div', { class: 'group' },
      settingRow('Ask before each action', 'When on, an action that passes the scope check still waits for your explicit approval in the conversation. When off, actions inside the scope run without asking. Either way, anything outside the scope is refused before any connection is made.',
        toggle(p.require_approval, v => savePrefs(x => { x.require_approval = v; }).catch(e => toastProblem(asProblem(e))), 'Ask before each action')),
      settingRow('Default validity window (hours)', 'How long a new scope is valid by default. You can change the dates on each scope.', hourInput),
      settingRow('Default tool-call limit', 'The most actions one task may run before it stops, by default.', toolsInput),
      settingRow('Default model-call limit', 'The most times one task may ask the model before it stops, by default.', modelsInput),
      el('div', { class: 'item' },
        el('div', { class: 'what' }, el('div', { class: 'hint', text: 'These defaults apply to new scopes. Existing scopes keep their own limits.' })),
        el('div', { class: 'ctl' }, button('Save defaults', saveDefaults, { kind: 'primary' })))));
  const saved = el('section', { class: 'section' },
    el('h2', { text: 'Saved scopes' }),
    el('p', { class: 'lede', text: 'Scopes are stored as JSON files in your data folder. You can also open a scope file written elsewhere.' }),
    listBox,
    el('div', { class: 'row', style: { 'margin-top': 'var(--s2)' } },
      button('New scope…', async () => { if (await scopeDialog(null)) paintScopes(); }, { ic: 'plus' })));
  const refused = el('section', { class: 'section' },
    el('h2', { text: 'What happens when an action is refused' }),
    el('div', { class: 'notice' }, icon('shield', 14),
      el('div', null,
        el('strong', { text: 'The refusal is recorded and explained. ' }),
        'A scope denial never reaches the network, is written into the task record with the reason and a suggested fix, and is shown to you in plain language. The model may propose another in-scope action or finish with the evidence it has.')));
  page.append(defaults, saved, refused);
  paintScopes();
}

// pickEvidenceItem shows the evidence list and resolves with one item id.
export async function pickEvidenceItem({ title, action = 'Choose', multi = false, onlyText = false } = {}) {
  let items;
  try { items = (await call('evidence.list', {})).items; } catch (e) { toastProblem(asProblem(e)); return null; }
  return pick({
    title: title || 'Choose evidence', action, multi,
    items: items.filter(s => !onlyText || s.text).map(s => ({ id: s.id, label: s.name, meta: (s.tool ? s.tool + ' · ' : '') + (s.format || '') + (s.summary ? ' · ' + s.summary : '') })),
    empty: 'There is no evidence yet. Import files in Evidence first.',
  });
}
