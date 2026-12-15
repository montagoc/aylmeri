// Adds the security workspaces (hosts, tools, evidence) to the frame
// and to the conversation screen. Loaded before the frame is built.
import { call, on, asProblem } from './bridge.js';
import { el, clear, set } from './dom.js';
import { publish } from './state.js';
import { button, dialog, toastProblem, toast, problemPanel } from './ui.js';
import { extras } from './extras.js';
import { evidenceView, pickEvidence } from './evidence.js';
import { hostsView, pickHosts } from './hosts.js';
import { toolsView, toolsSettings } from './toolsview.js';
import { historyView } from './history.js';
import { reportsView } from './reports.js';
import { scopesSettings } from './scopes.js';
import { installTaskUI } from './taskui.js';

Object.assign(extras.views, { hosts: hostsView, tools: toolsView, evidence: evidenceView, reports: reportsView, history: historyView });
extras.nav.push(
  { route: 'hosts', label: 'Hosts', icon: 'hosts', keys: 'Ctrl+2' },
  { route: 'tools', label: 'Tools', icon: 'tools', keys: 'Ctrl+3' },
  { route: 'evidence', label: 'Evidence', icon: 'evidence', keys: 'Ctrl+4' },
  { route: 'reports', label: 'Reports', icon: 'reports', keys: 'Ctrl+5' },
  { route: 'history', label: 'History', icon: 'history', keys: 'Ctrl+6' });
installTaskUI();

extras.keys.i = 'import-evidence';
extras.shortcuts.push(['Import evidence', 'Ctrl+I'], ['Back to the list', 'Esc']);
extras.fileMenu = (command) => [{ label: 'Import evidence…', icon: 'import', keys: 'Ctrl+I', run: () => command('import-evidence') }];
extras.command = (name, { go }) => {
  if (name === 'import-evidence') return go('evidence', { import: true });
};
extras.attachMenu = (add) => [
  { label: 'Evidence…', icon: 'evidence', run: () => pickEvidence(add) },
  { label: 'Host records…', icon: 'hosts', run: () => pickHosts(add) },
];
extras.emptyChatActions = () => [button('Attach evidence', () => pickEvidence((views) => publish('chat.stage', views)), { ic: 'evidence' })];
extras.settings.tools = toolsSettings;
extras.settings.scope = scopesSettings;
extras.settings.advanced = () => {
  const out = el('div');
  const run = async () => {
    set(out, el('div', { class: 'row muted' }, el('span', { class: 'spinner' }), 'Running the built-in checks…'));
    try {
      const r = await call('app.selftest', {});
      const wrap = el('div', { class: 'col' });
      wrap.append(el('div', { class: 'row wrap' }, el('span', { class: 'badge ' + (r.scope_passed === r.scope_total ? 'ok' : 'danger'), text: 'Scope validation ' + r.scope_passed + ' of ' + r.scope_total }),
        el('span', { class: 'badge ' + (r.scenarios.every(s => s.pass) ? 'ok' : 'danger'), text: 'Task loop ' + r.scenarios.filter(s => s.pass).length + ' of ' + r.scenarios.length })));
      if (r.problem) wrap.append(problemPanel({ title: 'The self-test could not finish', detail: r.problem }));
      const list = el('div', { class: 'col' });
      for (const s of r.scenarios) list.append(el('div', { class: 'row', style: { 'align-items': 'flex-start' } },
        el('span', { class: 'badge ' + (s.pass ? 'ok' : 'danger'), text: s.pass ? 'pass' : 'fail' }),
        el('div', { class: 'grow' }, el('div', { text: s.name }), el('div', { class: 'faint', text: s.status }),
          ...(s.problems || []).map(p => el('div', { class: 'faint selectable', text: p })))));
      wrap.append(el('details', null, el('summary', { class: 'muted', text: 'Scope checks (' + r.scope_total + ')' }),
        el('pre', { class: 'mono selectable', style: { 'white-space': 'pre-wrap' }, text: (r.scope_lines || []).join('\n') })));
      wrap.append(el('div', { class: 'faint', text: 'Scripted checks in a temporary folder. They contact no network and are never saved as evidence or history.' }));
      wrap.append(list);
      set(out, wrap);
    } catch (e) { set(out, problemPanel(asProblem(e))); }
  };
  return el('section', { class: 'section' },
    el('h2', { text: 'Self-test' }),
    el('p', { class: 'lede', text: 'Check the scope validator and the task loop against built-in scripted cases. This is a diagnostic only; results are not added to History or Evidence.' }),
    el('div', { class: 'row' }, button('Run self-test', run, { ic: 'play' })), out);
};

async function counts() {
  try {
    const [ev, hosts, reports] = await Promise.all([call('evidence.list', {}), call('hosts.list', {}), call('reports.list', {})]);
    publish('nav-counts', { evidence: { n: ev.items.length }, hosts: { n: hosts.rows.length }, reports: { n: reports.length } });
  } catch (e) { /* the counts are a convenience */ }
}
extras.start = () => { counts(); on('evidence.changed', counts); on('reports.changed', counts); };
