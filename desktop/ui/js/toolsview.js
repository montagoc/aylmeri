// Tools: what Aylmeri can do itself, which outside tools it can read
// the output of, and which it only knows about. It runs none of the
// outside tools, and this screen says so plainly.
import { el, icon, clear, set, fmtNum, debounce } from './dom.js';
import { call } from './bridge.js';
import { S, publish, subscribe, ui, setUI } from './state.js';
import { button, toastProblem, copyText, searchInput, inspSection, segmented, settingRow, toast } from './ui.js';

let host = null, panel = null;
let tools = [];
let query = '';
let filter = 'all';
let selectedId = null;
const unsub = [];

const KIND = {
  'built-in': { label: 'Built in', cls: 'ok', title: 'One of Aylmeri’s own actions. A task can use it, inside the scope you set.' },
  import: { label: 'Reads its output', cls: 'accent', title: 'Aylmeri never runs this tool. It reads the tool’s output when you import it in Evidence.' },
  reference: { label: 'Reference only', cls: '', title: 'Aylmeri neither runs this tool nor reads hosts or findings out of its output. The output can still be kept as evidence and discussed.' },
};
const GROUPS = [
  ['built-in', 'Aylmeri’s own actions', 'The only things Aylmeri does to other systems. Each use is checked against the scope in code, needs your approval when approvals are on, and is recorded.'],
  ['import', 'Tools whose output Aylmeri reads', 'You run these yourself. Import what they produce in Evidence and Aylmeri reads hosts, ports and findings out of it.'],
  ['reference', 'Tools Aylmeri knows about', 'You run these yourself. Their output can be kept in Evidence and discussed in a conversation, but Aylmeri does not read hosts or findings out of it.'],
];

export const toolsView = {
  title: 'Tools',
  async mount(main) {
    host = main;
    filter = ui('tools.filter', 'all');
    unsub.push(subscribe('prefs', debounce(reload, 50)));
    await reload();
  },
  unmount() { for (const u of unsub.splice(0)) u && u(); host = null; },
  inspector(p) { panel = p; drawInspector(); },
};

async function reload() {
  if (!host) return;
  try { tools = await call('tools.list', {}); } catch (e) { toastProblem(e); }
  draw();
  publish('inspector');
}

function shown() {
  const q = query.trim().toLowerCase();
  return tools.filter(t => (filter === 'all' || (filter === 'installed' && t.installed) || (filter === 'reads' && t.integration !== 'reference')) &&
    (!q || (t.name + ' ' + t.category + ' ' + t.purpose + ' ' + (t.binaries || []).join(' ')).toLowerCase().includes(q)));
}

function statusCell(t) {
  if (t.integration === 'built-in') return el('span', { class: 'row', style: { gap: 'var(--s1)' } }, el('span', { class: 'dot ok' }), 'Part of Aylmeri');
  if (!t.installed) return el('span', { class: 'row faint', style: { gap: 'var(--s1)' } }, el('span', { class: 'dot' }), 'Not found');
  return el('span', { class: 'row', style: { gap: 'var(--s1)' }, title: t.path }, el('span', { class: 'dot ok' }), 'Installed', t.version ? el('span', { class: 'faint mono', text: t.version }) : null);
}

function draw() {
  if (!host) return;
  const outside = tools.filter(t => t.integration !== 'built-in');
  const found = outside.filter(t => t.installed).length;
  const head = el('div', { class: 'view-head' },
    el('h1', { text: 'Tools' }),
    el('span', { class: 'sub', text: outside.length ? found + ' of ' + outside.length + ' outside tools found on this computer' : '' }),
    el('span', { class: 'grow' }),
    segmented([{ value: 'all', label: 'All' }, { value: 'installed', label: 'Installed' }, { value: 'reads', label: 'Works with Aylmeri' }], filter, (v) => { filter = v; setUI('tools.filter', v); paint(); }),
    searchInput('Search tools', debounce((v) => { query = v; paint(); }, 120), { value: query, style: { width: '200px' } }));
  const body = el('div', { class: 'view-body', data: { role: 'tools-body' } });
  set(host, el('div', { class: 'view' }, head, body));
  paint();
}

function paint() {
  const body = host && host.querySelector('[data-role="tools-body"]');
  if (!body) return;
  clear(body);
  const rows = shown();
  const page = el('div', { class: 'detail toolpage' });
  page.append(el('div', { class: 'notice' }, icon('shield', 14), el('div', null,
    el('strong', { text: 'Aylmeri does not run outside tools, and no model can. ' }),
    'A model can only propose one of Aylmeri’s own actions below. You run everything else yourself, within what you are authorised to test, and import the results.')));
  if (!rows.length) page.append(el('div', { class: 'faint', text: 'No tool matches.' }));
  for (const [kind, title, lede] of GROUPS) {
    const group = rows.filter(t => t.integration === kind);
    if (!group.length) continue;
    page.append(el('section', null, el('h2', { text: title + ' (' + group.length + ')' }), el('p', { class: 'muted', text: lede }),
      el('div', { class: 'table-wrap inline' }, el('table', { class: 'table tools' },
        el('thead', null, el('tr', null, ['Tool', 'What it is for', 'On this computer'].map(t => el('th', { text: t })))),
        el('tbody', null, group.map(t => el('tr', { class: 'clickable' + (t.id === selectedId ? ' selected' : ''), tabIndex: 0, data: { id: t.id },
          on: { click: () => select(t.id), keydown: (e) => { if (e.key === 'Enter') select(t.id); } } },
          el('td', null, el('div', { class: 'name', text: t.name }), el('div', { class: 'faint cat', text: t.category })),
          el('td', { class: 'purpose', text: t.purpose }),
          el('td', { class: 'status' }, statusCell(t)))))))));
  }
  page.append(el('p', { class: 'faint', text: 'A tool that is not listed can still be used: run it yourself and import its output in Evidence.' }));
  body.append(page);
}

function select(id) {
  selectedId = id;
  for (const tr of host.querySelectorAll('tr[data-id]')) tr.classList.toggle('selected', tr.dataset.id === id);
  // In a narrow window the context panel floats closed; open it for the detail.
  const app = document.getElementById('app');
  if (matchMedia('(max-width: 1099px)').matches) app.classList.add('insp-open');
  publish('inspector');
}

function drawInspector() {
  if (!panel) return;
  clear(panel);
  const t = tools.find(x => x.id === selectedId);
  if (!t) {
    panel.append(el('div', { class: 'insp-title' }, 'Tools'), el('div', { class: 'insp-hint', text: 'Select a tool to see what it needs, what it produces and exactly how far Aylmeri’s support for it goes.' }));
    return;
  }
  const k = KIND[t.integration];
  panel.append(el('div', { class: 'insp-title' }, icon('tools', 15), el('span', { class: 'ellipsis', text: t.name })),
    el('div', { class: 'insp-pad col' }, el('div', { class: 'row wrap' }, el('span', { class: 'badge ' + k.cls, title: k.title, text: k.label }), el('span', { class: 'faint', text: t.category })),
      el('div', { class: 'selectable', text: t.purpose })));
  const text = (s) => [el('div', { class: 'selectable', text: s })];
  panel.append(inspSection('What Aylmeri does with it', text(t.integration === 'built-in' ? (t.effect === 'probe' ? 'Runs it in a task. It makes one connection to a host and port the scope allows.' : 'Runs it in a task. It only reads what Aylmeri already holds.')
    : t.integration === 'import' ? 'Reads ' + t.imports : 'Nothing automatic. Output is kept as a file or as text.'), 'tool.does'));
  panel.append(inspSection('What it needs', text(t.inputs), 'tool.in'));
  panel.append(inspSection('What it produces', text(t.outputs), 'tool.out'));
  panel.append(inspSection('Permissions', text(t.permissions), 'tool.perm'));
  panel.append(inspSection('Limits', text(t.limitations), 'tool.lim'));
  if (t.integration !== 'built-in') {
    const here = [];
    if (t.installed) {
      here.push(el('div', { class: 'row' }, el('span', { class: 'dot ok' }), 'Installed' + (t.version ? ', version ' + t.version : '')),
        el('div', { class: 'mono faint selectable', style: { 'overflow-wrap': 'anywhere' }, text: t.path }),
        t.custom ? el('div', { class: 'faint', text: 'You set this location. The version is not read, because Aylmeri does not run the program.' })
          : el('div', { class: 'faint', text: 'Found on the PATH. The version comes from the package manager’s records.' }));
    } else {
      here.push(el('div', { class: 'row' }, el('span', { class: 'dot' }), 'Not found on the PATH'),
        t.package ? el('div', null, el('span', { class: 'faint', text: 'On BlackArch or Arch it is usually installed with: ' }),
          el('div', { class: 'row' }, el('code', { class: 'mono selectable', text: 'sudo pacman -S ' + t.package }), button('Copy', () => copyText('sudo pacman -S ' + t.package, 'Command copied'), { small: true, ic: 'copy' }))) : null);
    }
    here.push(el('div', { class: 'row wrap' },
      button(t.custom ? 'Change location…' : 'It is installed elsewhere…', async () => { try { const p = await call('dialog.toolPath', { id: t.id }); if (p) { S.prefs = p; publish('prefs', p); } } catch (e) { toastProblem(e); } }, { small: true }),
      t.custom ? button('Forget location', async () => { try { const p = await call('tools.setPath', { id: t.id, path: '' }); S.prefs = p; publish('prefs', p); } catch (e) { toastProblem(e); } }, { small: true }) : null));
    panel.append(inspSection('On this computer', here, 'tool.here'));
  }
}

// The Tools page of Settings.
export function toolsSettings(page) {
  const paths = Object.entries(S.prefs.tool_paths || {});
  page.append(el('section', { class: 'section' }, el('h2', { text: 'Tools' }),
    el('p', { class: 'lede', text: 'Aylmeri has a small set of its own actions and a catalogue of outside security tools. It never runs outside tools, and a model cannot ask it to.' }),
    el('div', { class: 'group' },
      settingRow('Tool catalogue', 'See every tool, whether it is installed here, and how far Aylmeri’s support for it goes.', button('Open Tools', () => publish('go', { route: 'tools' }))),
      settingRow('How installed tools are found', 'By looking for the program on the PATH. Versions come from the package manager’s records. No tool is started to find out.'),
      settingRow('What a model may run', 'Only Aylmeri’s own actions, one at a time, inside the scope, after Aylmeri checks each one in code. There is no general command execution and no elevated privilege.'))),
    el('section', { class: 'section' }, el('h2', { text: 'Programs you pointed to' }),
      el('p', { class: 'lede', text: 'For a tool installed outside the PATH you can say where its program is, in Tools. The location is only used to show the tool as installed.' }),
      el('div', { class: 'group' }, paths.length ? paths.map(([id, path]) => settingRow(id, path,
        button('Forget', async () => { try { const p = await call('tools.setPath', { id, path: '' }); S.prefs = p; publish('prefs', p); clear(page); toolsSettings(page); toast('Location forgotten', 'ok', 1500); } catch (e) { toastProblem(e); } }, { small: true })))
        : el('div', { class: 'item' }, el('div', { class: 'what' }, el('div', { class: 'hint', text: 'None. Every tool is looked for on the PATH.' }))))));
}
