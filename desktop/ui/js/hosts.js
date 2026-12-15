// Hosts: an inventory built only from evidence and task records. What
// a tool reported, what a tool guessed and what a model concluded are
// shown apart, each with where it came from.
import { el, icon, clear, set, svgEl, fmtNum, fmtTime, debounce } from './dom.js';
import { call, on } from './bridge.js';
import { publish, ui, setUI } from './state.js';
import { button, contextMenu, toastProblem, copyText, searchInput, emptyState, inspSection, segmented } from './ui.js';
import { dataTable, sorted, nextSort, sevBadge, SEV_RANK, portList, pageHead, noteList, pick } from './parts.js';
import { findingEl } from './evidence.js';

let host = null, panel = null;
let data = { rows: [], groups: [], links: [], sources: 0 };
let index = new Map();   // address -> position in address order
let query = '';
let sourceFilter = null; // {id, name}: only hosts a given evidence item or task reported
let sort = null;
let mode = 'table';
let selectedAddr = null;
let selected = null;     // full record of the selected or open host
let openAddr = null;
let table = null;
const unsub = [];

export const hostsView = {
  title: 'Hosts',
  async mount(main, params = {}) {
    host = main;
    sort = ui('hosts.sort', { id: 'address', dir: 1 });
    mode = ui('hosts.mode', 'table');
    openAddr = params.address || null;
    sourceFilter = params.source ? { id: params.source } : null;
    if (params.source) mode = 'table';
    unsub.push(on('evidence.changed', debounce(reload, 80)));
    await reload();
  },
  unmount() { for (const u of unsub.splice(0)) u && u(); host = null; table = null; },
  inspector(p) { panel = p; drawInspector(); },
  back() { if (openAddr) { openAddr = null; draw(); return true; } return false; },
};

async function reload() {
  if (!host) return;
  try { data = await call('hosts.list', {}); } catch (e) { toastProblem(e); }
  index = new Map(data.rows.map((r, i) => [r.address, i]));
  publish('nav-counts', { hosts: { n: data.rows.length } });
  const want = openAddr || selectedAddr;
  if (want) {
    try { selected = await call('hosts.get', { address: want }); selectedAddr = selected.address; if (openAddr) openAddr = selected.address; }
    catch (e) { if (openAddr) toastProblem(e); selected = null; selectedAddr = null; openAddr = null; }
  }
  draw();
}

function draw() {
  if (!host) return;
  if (openAddr && selected) drawHost(); else drawList();
  publish('inspector');
}

// ---------- List ----------
function shownRows() {
  let rows = data.rows;
  if (sourceFilter) rows = rows.filter(r => (r.source_ids || []).includes(sourceFilter.id));
  const q = query.trim().toLowerCase();
  if (q) {
    const port = /^\d{1,5}$/.test(q) ? Number(q) : null;
    rows = rows.filter(r => (port !== null && (r.ports || []).includes(port)) ||
      (r.address + ' ' + (r.name || '') + ' ' + (r.os || '') + ' ' + (r.state || '') + ' ' + r.group).toLowerCase().includes(q));
  }
  return sorted(rows, sort, { address: r => index.get(r.address), name: r => r.name || '￿', state: r => r.state || '', open: r => r.open,
    os: r => r.os || '￿', findings: r => (SEV_RANK[r.worst] ?? -1) * 1e6 + r.findings, sources: r => r.sources, last: r => new Date(r.last_seen).getTime() });
}

function stateCell(r) {
  if (!r.state) return null;
  return el('span', { class: 'row', style: { gap: 'var(--s1)' } }, el('span', { class: 'dot ' + (r.state === 'up' ? 'ok' : '') }), r.state);
}

function drawList() {
  const n = data.rows.length;
  const head = el('div', { class: 'view-head' },
    el('h1', { text: 'Hosts' }),
    el('span', { class: 'sub', text: n ? fmtNum(n) + (n === 1 ? ' host from ' : ' hosts from ') + data.sources + (data.sources === 1 ? ' source' : ' sources') : '' }),
    el('span', { class: 'grow' }),
    n ? segmented([{ value: 'table', label: 'Table' }, { value: 'ranges', label: 'Address ranges' }, { value: 'paths', label: 'Traceroute paths' }], mode,
      (v) => { mode = v; setUI('hosts.mode', v); drawList(); }) : null,
    n && mode !== 'paths' ? searchInput('Address, name, port or OS', debounce((v) => { query = v; paintBody(); }, 120), { value: query, style: { width: '230px' } }) : null);
  const body = el('div', { class: 'view-fill', data: { role: 'hosts-body' } });
  set(host, el('div', { class: 'view' }, head, body));
  if (!n) {
    table = null;
    body.append(emptyState({
      glyph: 'hosts', title: 'No hosts yet',
      text: 'Hosts appear here when you import evidence that describes them, such as an Nmap scan, or when a task observes one. Aylmeri never adds a host, a service or a relationship that a source did not report.',
      actions: [button('Import evidence…', () => publish('go', { route: 'evidence', params: { import: true } }), { kind: 'primary', ic: 'import' })],
    }));
    return;
  }
  paintBody();
}

function paintBody() {
  const body = host && host.querySelector('[data-role="hosts-body"]');
  if (!body) return;
  clear(body);
  if (mode === 'paths') { table = null; body.append(drawPaths()); return; }
  const rows = shownRows();
  if (sourceFilter) {
    body.append(el('div', { class: 'filterbar' }, icon('evidence', 13), 'Showing only hosts reported by one source (' + rows.length + ').',
      el('button', { class: 'textlink', text: 'Show all hosts', on: { click: () => { sourceFilter = null; paintBody(); } } })));
  }
  if (mode === 'ranges') { table = null; body.append(drawRanges(rows)); return; }
  table = dataTable([
    { id: 'address', label: 'Address', sort: true, cell: r => el('span', { class: 'mono', text: r.address }) },
    { id: 'name', label: 'Name', sort: true, cell: r => r.name ? el('span', null, r.name, r.names > 1 ? el('span', { class: 'faint', text: ' +' + (r.names - 1) }) : null) : null, title: r => r.name || '' },
    { id: 'state', label: 'State', sort: true, cell: stateCell },
    { id: 'open', label: 'Open ports', sort: true, cell: r => r.open ? el('span', null, portList(r.ports, r.open), r.differs ? el('span', { class: 'badge warn', style: { 'margin-left': 'var(--s2)' }, title: 'Sources disagree about a port on this host', text: 'differs' }) : null) : null },
    { id: 'os', label: 'OS guess', sort: true, cell: r => r.os ? el('span', { class: 'guess', title: 'A guess by the scanner' + (r.os_accuracy ? ', ' + r.os_accuracy + '% by its own estimate' : '') + '. Not confirmed.', text: r.os }) : null },
    { id: 'findings', label: 'Reported issues', sort: true, cell: r => r.findings ? el('span', { class: 'row', style: { gap: 'var(--s1)' } }, sevBadge(r.worst), fmtNum(r.findings)) : null },
    { id: 'sources', label: 'Sources', sort: true, num: true, cell: r => String(r.sources) },
    { id: 'last', label: 'Last reported', sort: true, cell: r => fmtTime(r.last_seen) },
  ], {
    rows, key: r => r.address, sort, selected: selectedAddr,
    onSort: (id) => { sort = nextSort(sort, id, ['open', 'findings', 'sources', 'last'].includes(id) ? -1 : 1); setUI('hosts.sort', sort); table.update(shownRows(), sort); },
    onSelect: (r) => select(r.address),
    onOpen: (r) => open(r.address),
    menu: (e, r) => contextMenu(e, [
      { label: 'Open', icon: 'hosts', keys: 'Enter', run: () => open(r.address) },
      { label: 'Discuss in a new conversation', icon: 'chat', run: () => discuss([r.address]) },
      { label: 'Discuss all ' + Math.min(rows.length, 40) + ' shown hosts', icon: 'chat', disabled: rows.length < 2, run: () => discuss(rows.slice(0, 40).map(x => x.address)) },
      { sep: true },
      { label: 'Copy address', icon: 'copy', run: () => copyText(r.address, 'Address copied') },
    ]),
    empty: () => 'No host matches “' + query + '”.',
  });
  body.append(table);
}

async function select(addr) {
  selectedAddr = addr;
  try { selected = await call('hosts.get', { address: addr }); } catch (e) { selected = null; }
  publish('inspector');
}
function open(addr) { openAddr = addr; selectedAddr = addr; reload(); }

// ---------- Address ranges ----------
// A way to browse many hosts at once. Hosts are grouped by the range
// their address falls in; nothing here says how they are connected.
function drawRanges(rows) {
  const by = new Map();
  for (const r of rows) { if (!by.has(r.group)) by.set(r.group, []); by.get(r.group).push(r); }
  const wrap = el('div', { class: 'ranges' },
    el('p', { class: 'caption', text: 'Hosts grouped by the address range they fall in (/24 for IPv4, /64 for IPv6). This is a way to browse, not a map of the network: it says nothing about how hosts are connected.' }),
    el('div', { class: 'legend' },
      el('span', null, el('i', { class: 'cell up' }), 'reported up'), el('span', null, el('i', { class: 'cell' }), 'down or not stated'),
      el('span', null, el('i', { class: 'cell up warn' }), 'a scanner reported a medium issue'), el('span', null, el('i', { class: 'cell up danger' }), 'a scanner reported a high or critical issue')));
  if (!rows.length) wrap.append(el('div', { class: 'faint', text: 'No host matches “' + query + '”.' }));
  for (const g of data.groups) {
    const members = by.get(g.label);
    if (!members) continue;
    const grid = el('div', { class: 'cells' });
    for (const r of members) {
      const short = r.family === 'ipv4' ? '.' + r.address.split('.')[3] : r.address;
      const sev = SEV_RANK[r.worst] >= 3 ? ' danger' : SEV_RANK[r.worst] === 2 ? ' warn' : '';
      grid.append(el('button', { class: 'cell' + (r.state === 'up' ? ' up' : '') + sev + (r.address === selectedAddr ? ' selected' : '') + (r.family === 'ipv4' ? '' : ' long'),
        title: r.address + (r.name ? ' · ' + r.name : '') + (r.open ? ' · open: ' + r.ports.join(', ') : '') + (r.findings ? ' · ' + r.findings + ' reported issues' : ''),
        text: short, on: { click: (e) => { for (const c of wrap.querySelectorAll('.cell.selected')) c.classList.remove('selected'); e.currentTarget.classList.add('selected'); select(r.address); },
          dblclick: () => open(r.address), keydown: (e) => { if (e.key === 'Enter') open(r.address); } } }));
    }
    wrap.append(el('section', { class: 'range' }, el('header', null, el('span', { class: 'mono', text: g.label }),
      el('span', { class: 'faint', text: members.length + (members.length === 1 ? ' host' : ' hosts') + (members.length !== g.hosts ? ' of ' + g.hosts : '') })), grid));
  }
  return wrap;
}

// ---------- Traceroute paths ----------
// Drawn only from hops a scanner recorded. Each column is a hop count.
function drawPaths() {
  const links = data.links || [];
  if (!links.length) {
    return emptyState({ glyph: 'graph', title: 'No traceroute data',
      text: 'This view draws the hops a scanner’s traceroute recorded, and nothing else. Import an Nmap scan that was run with --traceroute to see the route its packets took. Aylmeri does not guess how hosts are connected.' });
  }
  const MAX = 400;
  const level = new Map([['', 0]]);
  for (const l of links) { if (!level.has(l.to) || level.get(l.to) > l.ttl) level.set(l.to, l.ttl); }
  let nodes = [...level.entries()].map(([addr, ttl]) => ({ addr, ttl }));
  const cut = nodes.length > MAX;
  if (cut) nodes = nodes.sort((a, b) => a.ttl - b.ttl).slice(0, MAX);
  const keep = new Set(nodes.map(n => n.addr));
  const cols = new Map();
  for (const n of nodes) { if (!cols.has(n.ttl)) cols.set(n.ttl, []); cols.get(n.ttl).push(n); }
  const ttls = [...cols.keys()].sort((a, b) => a - b);
  const W = 176, H = 30, GX = 64, GY = 10, PAD = 16;
  let tall = 0;
  ttls.forEach((t, ci) => {
    const col = cols.get(t).sort((a, b) => a.addr.localeCompare(b.addr, 'en', { numeric: true }));
    col.forEach((n, ri) => { n.x = PAD + ci * (W + GX); n.y = PAD + 22 + ri * (H + GY); });
    tall = Math.max(tall, col.length);
  });
  const pos = new Map(nodes.map(n => [n.addr, n]));
  const width = PAD * 2 + ttls.length * W + (ttls.length - 1) * GX;
  const height = PAD * 2 + 22 + tall * (H + GY);
  const svg = svgEl('svg', { class: 'paths', width, height, viewBox: '0 0 ' + width + ' ' + height, role: 'img', 'aria-label': 'Traceroute hops recorded by scanners' });
  ttls.forEach((t, ci) => svg.append(svgEl('text', { class: 'col-label', x: PAD + ci * (W + GX), y: PAD + 8, text: t === 0 ? 'Where the scan ran' : 'Hop ' + t })));
  const seen = new Set();
  for (const l of links) {
    const a = pos.get(l.from), b = pos.get(l.to);
    const k = l.from + '>' + l.to;
    if (!a || !b || seen.has(k) || !keep.has(l.from) || !keep.has(l.to)) continue;
    seen.add(k);
    const x1 = a.x + W, y1 = a.y + H / 2, x2 = b.x, y2 = b.y + H / 2, mx = (x1 + x2) / 2;
    const path = svgEl('path', { class: 'edge', d: 'M' + x1 + ' ' + y1 + ' C' + mx + ' ' + y1 + ' ' + mx + ' ' + y2 + ' ' + x2 + ' ' + y2 });
    path.append(svgEl('title', { text: 'Hop recorded in ' + l.source.name + ' on the way to ' + l.dest }));
    svg.append(path);
  }
  for (const n of nodes) {
    const known = index.has(n.addr);
    const g = svgEl('g', { class: 'node' + (n.addr === '' ? ' origin' : known ? ' known' : ' hop') + (n.addr === selectedAddr ? ' selected' : ''), transform: 'translate(' + n.x + ' ' + n.y + ')',
      tabindex: known ? 0 : null, on: known ? { click: () => select(n.addr), dblclick: () => open(n.addr), keydown: (e) => { if (e.key === 'Enter') open(n.addr); } } : {} });
    g.append(svgEl('rect', { width: W, height: H, rx: 5 }),
      svgEl('text', { x: 10, y: 19, text: n.addr === '' ? 'Scanning machine' : n.addr.length > 22 ? n.addr.slice(0, 21) + '…' : n.addr }),
      svgEl('title', { text: n.addr === '' ? 'The machine the scan was run from' : known ? n.addr + ' is in the inventory. Double-click to open it.' : n.addr + ' answered as a hop. No scan in Evidence describes it as a host.' }));
    svg.append(g);
  }
  const names = [...new Set(links.map(l => l.source.name))];
  return el('div', { class: 'paths-wrap' },
    el('p', { class: 'caption', text: 'Each line is one hop that a scanner’s traceroute recorded (' + names.slice(0, 3).join(', ') + (names.length > 3 ? ' and ' + (names.length - 3) + ' more' : '') +
      '). It shows the route those packets took from the scanning machine at that moment. It is not a diagram of how the network is wired.' }),
    el('div', { class: 'legend' }, el('span', null, el('i', { class: 'key known' }), 'host in the inventory'), el('span', null, el('i', { class: 'key hop' }), 'answered as a hop only')),
    cut ? el('div', { class: 'notice' }, icon('info', 14), 'Only the ' + MAX + ' nodes nearest the scanning machine are drawn.') : null,
    el('div', { class: 'paths-scroll' }, svg));
}

// ---------- One host ----------
function sourceLink(s) {
  if (s.kind === 'evidence') return el('button', { class: 'textlink', title: 'Open this evidence', text: s.name, on: { click: () => publish('go', { route: 'evidence', params: { id: s.id } }) } });
  return el('span', { class: 'selectable', title: 'A task Aylmeri ran', text: 'Task: ' + s.name });
}
function sourceLinks(list) {
  const seen = new Set(); const out = [];
  for (const s of list) { if (seen.has(s.kind + s.id)) continue; seen.add(s.kind + s.id); if (out.length) out.push(', '); out.push(sourceLink(s)); }
  return el('span', { class: 'srcs' }, out);
}

function drawHost() {
  const h = selected;
  const head = pageHead('Hosts', () => { openAddr = null; draw(); }, h.address,
    h.state ? el('span', { class: 'badge ' + (h.state === 'up' ? 'ok' : ''), title: 'As most recently reported', text: h.state }) : null,
    h.hostnames && h.hostnames.length ? el('span', { class: 'sub selectable ellipsis', text: h.hostnames[0].value }) : null,
    el('span', { class: 'grow' }),
    button('Discuss in a conversation', () => discuss([h.address]), { kind: 'primary', ic: 'chat' }));
  const d = el('div', { class: 'detail' });

  // Reported by tools
  const facts = el('dl', { class: 'kv wide' });
  const row = (k, node) => facts.append(el('dt', { text: k }), el('dd', null, node));
  for (const n of h.hostnames || []) row('Name', el('span', null, el('span', { class: 'selectable', text: n.value }), ' ', el('span', { class: 'faint' }, 'from ', sourceLinks(n.sources))));
  for (const m of h.macs || []) row('MAC address', el('span', null, el('span', { class: 'selectable mono', text: m.value }), ' ', el('span', { class: 'faint' }, 'from ', sourceLinks(m.sources))));
  row('Address range', el('span', null, el('span', { class: 'mono', text: h.group }), el('span', { class: 'faint', text: h.family === 'name' ? '' : ' (a grouping by address, not a network)' })));
  row('First reported', fmtTime(h.first_seen));
  row('Last reported', fmtTime(h.last_seen));
  row('Reported by', sourceLinks(h.sources));
  d.append(el('section', null, el('h2', { text: 'Reported by tools' }), facts));

  // Ports
  const services = h.services || [];
  d.append(el('section', null, el('h2', { text: 'Ports (' + services.length + ')' }),
    services.length ? el('div', { class: 'table-wrap inline' }, el('table', { class: 'table' },
      el('thead', null, el('tr', null, ['Port', 'State', 'Service', 'Software', 'Detail', 'Reported by'].map(t => el('th', { text: t })))),
      el('tbody', null, services.flatMap(s => {
        const main = el('tr', null,
          el('td', { class: 'mono', text: s.port + '/' + s.proto }),
          el('td', null, el('span', { class: 'row', style: { gap: 'var(--s1)' } }, el('span', { class: 'dot ' + (s.state === 'open' ? 'ok' : '') }), s.state || '–')),
          el('td', { class: 'selectable', text: s.service || '–' }),
          el('td', { class: 'selectable', text: [s.product, s.version].filter(Boolean).join(' ') || '–' }),
          el('td', { class: 'selectable ellipsis detailcell', title: s.extra || '', text: s.extra || '–' }),
          el('td', null, sourceLinks(s.reports.map(r => r.source)), s.differs ? el('span', { class: 'badge warn', style: { 'margin-left': 'var(--s2)' }, text: 'sources differ' }) : null));
        if (!s.differs) return [main];
        return [main, el('tr', { class: 'sub' }, el('td', { colspan: 6 }, el('div', { class: 'col' }, s.reports.map(r => el('div', { class: 'row wrap' },
          el('span', { class: 'faint', text: fmtTime(r.source.at) }), sourceLink(r.source),
          el('span', { class: 'selectable', text: [r.state, r.service, r.product, r.version].filter(Boolean).join(' ') || 'nothing stated' }))))))];
      })))) : el('p', { class: 'faint', text: 'No source reports a port on this host.' })));

  // Operating system guesses
  if ((h.os || []).length) {
    d.append(el('section', null, el('h2', { text: 'Operating system guesses' }),
      el('p', { class: 'muted', text: 'A scanner guesses the operating system from how a host answers. These are guesses with the scanner’s own confidence, not confirmed facts.' }),
      el('ul', { class: 'plain' }, h.os.map(g => el('li', null, el('span', { class: 'guess selectable', text: g.name }),
        g.accuracy ? el('span', { class: 'faint', text: ' · ' + g.accuracy + '% by the tool’s own estimate' }) : null, el('span', { class: 'faint' }, ' · ', sourceLink(g.source)))))));
  }

  // Issues reported by scanners
  if ((h.findings || []).length) {
    d.append(el('section', null, el('h2', { text: 'Issues reported by scanners (' + h.findings.length + ')' }),
      el('p', { class: 'muted', text: 'Ratings are the scanner’s own. A reported issue is a lead to confirm, not proof.' }),
      el('div', { class: 'findings' }, h.findings.map(f => findingEl({ ...f, host: h.address })))));
  }

  // Observed by Aylmeri's own task actions
  if ((h.observations || []).length) {
    d.append(el('section', null, el('h2', { text: 'Observed by Aylmeri tasks (' + h.observations.length + ')' }),
      el('p', { class: 'muted', text: 'Each line is the recorded result of one action a task ran, with the hash of the raw reply kept in the task record.' }),
      el('div', { class: 'col' }, h.observations.map(o => el('div', { class: 'obs' },
        el('div', { class: 'row wrap' }, el('span', { class: 'badge', text: o.kind }), el('span', { class: 'mono selectable', text: o.subject }), el('span', { class: 'faint' }, sourceLink(o.source))),
        el('dl', { class: 'kv' }, Object.entries(o.fields || {}).filter(([, v]) => v).flatMap(([k, v]) => [el('dt', { text: k }), el('dd', { class: 'selectable', text: v })])),
        o.evidence ? el('div', { class: 'faint mono', text: 'raw reply SHA-256 ' + o.evidence.slice(0, 16) + '…' }) : null)))));
  }

  // Model conclusions: interpretation, kept apart
  if ((h.conclusions || []).length) {
    d.append(el('section', { class: 'interp' }, el('h2', null, icon('spark', 15), 'What a model concluded'),
      el('p', { class: 'muted', text: 'These statements were written by a model at the end of a task. They are interpretation, not observation. “Matched” means Aylmeri found a recorded observation with exactly that value; it does not make a conclusion true.' }),
      el('div', { class: 'col' }, h.conclusions.map(c => el('div', { class: 'row wrap' },
        el('span', { class: 'badge ' + (c.verified ? 'ok' : 'warn'), text: c.verified ? 'Matched to evidence' : 'Not matched to evidence' }),
        el('span', { class: 'selectable' }, el('span', { class: 'mono', text: c.subject }), ' ' + c.predicate + ' = ', el('strong', { text: c.value })),
        el('span', { class: 'faint' }, c.model ? c.model + ' · ' : '', sourceLink(c.source)))))));
  }

  // Notes
  d.append(el('section', null, el('h2', { text: 'Your notes' }),
    noteList(h.notes, (text) => act('hosts.note', { address: h.address, text }), (note) => act('hosts.removeNote', { address: h.address, note }), 'Add a note about this host')));

  set(host, el('div', { class: 'view' }, head, el('div', { class: 'view-body' }, d)));
}

async function act(name, args) {
  try { selected = await call(name, args); const r = data.rows.find(x => x.address === selected.address); if (r) r.notes = (selected.notes || []).length; draw(); }
  catch (e) { toastProblem(e); }
}

async function discuss(addresses) {
  try {
    const a = await call('hosts.attach', { addresses });
    publish('go', { route: 'chat', params: { attach: [a] } });
  } catch (e) { toastProblem(e); }
}

// ---------- Inspector ----------
function drawInspector() {
  if (!panel) return;
  clear(panel);
  const h = selected;
  if (!h) {
    panel.append(el('div', { class: 'insp-title' }, 'Hosts'),
      el('div', { class: 'insp-hint', text: data.rows.length ? 'Select a host to see what was reported about it and by which source.' : 'What each source reported about a host appears here.' }));
    return;
  }
  panel.append(el('div', { class: 'insp-title' }, icon('hosts', 15), el('span', { class: 'mono selectable ellipsis', text: h.address }),
    h.state ? el('span', { class: 'badge ' + (h.state === 'up' ? 'ok' : ''), text: h.state }) : null));
  const sum = [];
  if ((h.hostnames || []).length) sum.push(el('div', { class: 'selectable', text: h.hostnames.map(n => n.value).join(', ') }));
  sum.push(el('div', { class: 'faint', text: 'Last reported ' + fmtTime(h.last_seen) }));
  if (!openAddr) sum.push(el('div', { class: 'row' }, button('Open', () => open(h.address), { small: true }), button('Discuss', () => discuss([h.address]), { small: true, ic: 'chat' })));
  panel.append(inspSection('Summary', sum, 'host.sum'));

  const open_ = (h.services || []).filter(s => s.state === 'open');
  panel.append(inspSection('Open ports (' + open_.length + ')', open_.length ? open_.slice(0, 40).map(s => el('div', { class: 'row', style: { 'align-items': 'baseline' } },
    el('span', { class: 'mono', style: { 'min-width': '64px' }, text: s.port + '/' + s.proto }),
    el('span', { class: 'selectable ellipsis', title: [s.service, s.product, s.version].filter(Boolean).join(' '), text: [s.service, s.product, s.version].filter(Boolean).join(' ') || '–' })))
    : [el('div', { class: 'faint', text: 'None reported.' })], 'host.ports'));

  if ((h.os || []).length) {
    panel.append(inspSection('OS guess', [el('div', { class: 'guess selectable', text: h.os[0].name }),
      el('div', { class: 'faint', text: 'A guess by ' + (h.os[0].source.tool || 'the tool') + (h.os[0].accuracy ? ', ' + h.os[0].accuracy + '% by its own estimate' : '') + '. Not confirmed.' })], 'host.os'));
  }
  if ((h.findings || []).length) {
    panel.append(inspSection('Reported issues (' + h.findings.length + ')', h.findings.slice(0, 12).map(f => el('div', { class: 'row', style: { 'align-items': 'baseline' } }, sevBadge(f.severity),
      el('span', { class: 'ellipsis selectable', title: f.title, text: f.title }))), 'host.find'));
  }
  if ((h.conclusions || []).length) {
    panel.append(inspSection('Model conclusions (' + h.conclusions.length + ')', [el('div', { class: 'faint', text: 'Interpretation by a model, not observation.' }),
      ...h.conclusions.slice(0, 8).map(c => el('div', { class: 'selectable', text: c.predicate + ' = ' + c.value + (c.verified ? '' : ' (not matched to evidence)') }))], 'host.concl'));
  }
  panel.append(inspSection('Sources (' + h.sources.length + ')', h.sources.map(s => el('div', { class: 'col', style: { gap: '0' } }, sourceLink(s),
    el('div', { class: 'faint', text: (s.tool ? s.tool + ' · ' : '') + fmtTime(s.at) }))), 'host.src'));
  if ((h.notes || []).length) panel.append(inspSection('Notes (' + h.notes.length + ')', h.notes.map(n => el('div', { class: 'selectable', text: n.text })), 'host.notes'));
}

// For the conversation screen: choose host records to attach.
export async function pickHosts(add) {
  let rows;
  try { rows = (await call('hosts.list', {})).rows; } catch (e) { return toastProblem(e); }
  const chosen = await pick({
    title: 'Attach host records', multi: true,
    items: rows.map(r => ({ id: r.address, label: r.address + (r.name ? '  ' + r.name : ''), meta: (r.open ? r.open + ' open ports' : 'no open ports reported') + (r.findings ? ' · ' + r.findings + ' reported issues' : '') })),
    empty: 'There are no hosts yet. They appear when you import evidence that describes them.',
  });
  if (!chosen) return;
  try { add([await call('hosts.attach', { addresses: chosen })]); } catch (e) { toastProblem(e); }
}
