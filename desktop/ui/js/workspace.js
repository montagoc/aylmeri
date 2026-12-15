// Adds the security workspaces (hosts, tools, evidence) to the frame
// and to the conversation screen. Loaded before the frame is built.
import { call, on } from './bridge.js';
import { publish } from './state.js';
import { button } from './ui.js';
import { extras } from './extras.js';
import { evidenceView, pickEvidence } from './evidence.js';
import { hostsView, pickHosts } from './hosts.js';
import { toolsView, toolsSettings } from './toolsview.js';

Object.assign(extras.views, { hosts: hostsView, tools: toolsView, evidence: evidenceView });
extras.nav.push(
  { route: 'hosts', label: 'Hosts', icon: 'hosts', keys: 'Ctrl+2' },
  { route: 'tools', label: 'Tools', icon: 'tools', keys: 'Ctrl+3' },
  { route: 'evidence', label: 'Evidence', icon: 'evidence', keys: 'Ctrl+4' });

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

async function counts() {
  try {
    const [ev, hosts] = await Promise.all([call('evidence.list', {}), call('hosts.list', {})]);
    publish('nav-counts', { evidence: { n: ev.items.length }, hosts: { n: hosts.rows.length } });
  } catch (e) { /* the counts are a convenience */ }
}
extras.start = () => { counts(); on('evidence.changed', counts); };
