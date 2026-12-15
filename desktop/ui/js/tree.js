// Draws the tree the Go side parsed from Markdown. Only the node types
// listed here exist; anything else is shown as its text. Links are
// never followed: clicking one offers to copy its address.
import { el, icon } from './dom.js';
import { copyText, openMenu } from './ui.js';

function kids(node) { return (node.c || []).map(draw); }

function draw(n) {
  switch (n.t) {
    case 'p': return el('p', null, kids(n));
    case 'h': return el('h' + Math.min(6, Math.max(1, n.n || 1)), null, kids(n));
    case 'ul': return el('ul', null, kids(n));
    case 'ol': return el('ol', { start: n.n && n.n !== 1 ? n.n : null }, kids(n));
    case 'li':
      if (n.k) return el('li', { class: 'task ' + n.k }, el('span', { class: 'box', role: 'img', 'aria-label': n.k === 'done' ? 'done' : 'to do' }), el('div', null, kids(n)));
      return el('li', null, kids(n));
    case 'quote': return el('blockquote', null, kids(n));
    case 'hr': return el('hr');
    case 'code': return codeBlock(n);
    case 'table': {
      const head = (n.c || []).filter(r => r.k === 'head');
      const body = (n.c || []).filter(r => r.k !== 'head');
      const row = (r, tag) => el('tr', null, (r.c || []).map(c => el(tag, { class: c.k || null }, kids(c))));
      return el('div', { class: 'tablewrap' }, el('table', null,
        head.length ? el('thead', null, head.map(r => row(r, 'th'))) : null,
        el('tbody', null, body.map(r => row(r, 'td')))));
    }
    case 'text': return document.createTextNode(n.s || '');
    case 'em': return el('em', null, kids(n));
    case 'strong': return el('strong', null, kids(n));
    case 'del': return el('del', null, kids(n));
    case 'codespan': return el('code', { class: 'span', text: n.s || '' });
    case 'br': return el('br');
    case 'link': {
      const address = n.s || '';
      return el('span', { class: 'link', title: address, role: 'button', tabIndex: 0,
        on: { click: (e) => linkMenu(e, address), keydown: (e) => { if (e.key === 'Enter') linkMenu(e, address); } } }, kids(n));
    }
    default: return document.createTextNode(n.s || '');
  }
}

function linkMenu(e, address) {
  e.preventDefault();
  const r = e.currentTarget.getBoundingClientRect();
  openMenu({ x: r.left, y: r.bottom + 4 }, [
    { head: address.length > 80 ? address.slice(0, 80) + '…' : address },
    { label: 'Copy address', icon: 'copy', run: () => copyText(address, 'Address copied') },
    { note: 'Aylmeri does not open links.' },
  ]);
}

function codeBlock(n) {
  const text = (n.c || []).map(t => t.s || '').join('');
  const pre = el('pre', { class: 'selectable' }, el('code', null,
    (n.c || []).map(t => t.k ? el('span', { class: 'tok-' + t.k, text: t.s || '' }) : document.createTextNode(t.s || ''))));
  return el('div', { class: 'codeblock' },
    el('header', null, el('span', { text: n.k || 'text' }),
      el('button', { class: 'btn ghost small', title: 'Copy this block', on: { click: () => copyText(text, 'Copied') } }, icon('copy', 13), 'Copy')),
    pre);
}

function block(b) {
  const n = draw(b);
  return n instanceof Element ? n : el('p', null, n);
}

export function renderTree(doc) {
  const frag = document.createDocumentFragment();
  for (const b of (doc && doc.c) || []) frag.append(block(b));
  return frag;
}

// updateTree redraws only the top-level blocks that changed, so that a
// long answer being written does not rebuild everything above the
// paragraph in progress.
export function updateTree(container, doc) {
  const blocks = (doc && doc.c) || [];
  const prev = container._blocks || [];
  const keys = blocks.map(b => JSON.stringify(b));
  let i = 0;
  while (i < keys.length && i < prev.length && keys[i] === prev[i] && container.children[i]) i++;
  while (container.children.length > i) container.lastChild.remove();
  for (let j = i; j < blocks.length; j++) container.append(block(blocks[j]));
  container._blocks = keys;
}
