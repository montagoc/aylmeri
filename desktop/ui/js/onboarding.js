// First-run guide: find Ollama, explain where models run, pick one.
import { el, icon, clear, set, fmtBytes } from './dom.js';
import { call, on, asProblem } from './bridge.js';
import { S, publish, refreshModels, savePrefs, connection } from './state.js';
import { button, problemPanel, locationBadge, segmented, progressBar, toastProblem } from './ui.js';
import { capabilityBadges, modelMeta } from './models.js';

export function runOnboarding(root, again = false) {
  return new Promise((resolve) => {
    let step = 0;
    let chosen = S.prefs.default_model || '';
    let allowCloud = S.prefs.allow_cloud;
    let offPull = null;
    const main = el('main', { class: 'main' });
    set(root, main);

    const finish = async (skip) => {
      if (offPull) offPull();
      try {
        await savePrefs(p => { p.onboarding_done = true; if (!skip) { p.allow_cloud = allowCloud; if (chosen) p.default_model = chosen; } });
      } catch (e) { toastProblem(e); }
      await refreshModels(true);
      resolve();
    };

    const frame = (title, lede, body, actions) => {
      set(main, el('div', { class: 'view-body', style: { display: 'flex' } }, el('div', { class: 'onboard' },
        el('div', { class: 'brand' }, logoMark(), 'Aylmeri'),
        el('div', { class: 'steps', role: 'img', 'aria-label': 'Step ' + (step + 1) + ' of 4' }, [0, 1, 2, 3].map(i => el('i', { class: i <= step ? 'on' : '' }))),
        el('h1', { text: title }), lede ? el('p', { class: 'lede', text: lede }) : null, body,
        el('div', { class: 'actions' }, actions))));
      const primary = main.querySelector('.btn.primary');
      primary && primary.focus();
    };
    const back = () => button('Back', () => { step--; draw(); }, { kind: 'ghost' });
    const skip = () => button(again ? 'Close the guide' : 'Skip setup', () => finish(true), { kind: 'ghost' });

    const steps = [
      // 1. Welcome
      () => frame('Welcome',
        'Aylmeri is a desktop workspace for security work with AI models you run yourself.',
        el('ul', { class: 'plain' },
          el('li', { text: 'Ask questions and have scan output, logs and configuration files explained.' }),
          el('li', { text: 'Keep evidence with its source and hash, and see which hosts and services it describes.' }),
          el('li', { text: 'Run assessment tasks inside limits you set. Aylmeri checks every step itself and asks you before anything runs.' }),
          el('li', { text: 'Write a report in which every finding points at its evidence.' })),
        [skip(), button('Get started', () => { step = 1; draw(); }, { kind: 'primary' })]),

      // 2. Find Ollama
      () => {
        const status = el('div', { class: 'col' });
        const address = el('input', { class: 'input mono', value: (connection() || {}).endpoint || 'http://127.0.0.1:11434', spellcheck: 'false' });
        const next = button('Continue', () => { step = 2; draw(); }, { kind: 'primary' });
        next.disabled = true;
        const check = async () => {
          next.disabled = true;
          set(status, el('div', { class: 'row muted' }, el('span', { class: 'spinner' }), 'Looking for Ollama at ' + address.value.trim() + '…'));
          const c = connection();
          const r = await call('connections.test', { endpoint: address.value.trim(), id: c ? c.id : '' }).catch(e => ({ ok: false, problem: asProblem(e) }));
          if (r.ok) {
            if (c && c.endpoint !== r.endpoint) {
              try { S.prefs = await call('connections.save', { connection: { ...c, endpoint: r.endpoint, name: r.kind === 'local' ? 'This computer' : r.kind === 'cloud' ? 'Ollama cloud' : 'Ollama server' } }); publish('prefs', S.prefs); }
              catch (e) { return set(status, problemPanel(asProblem(e))); }
            }
            await refreshModels(true);
            set(status, el('div', { class: 'notice ok' }, icon('check', 15), el('div', null,
              el('strong', { text: 'Found Ollama ' + (r.version || '') + '. ' }),
              r.models ? r.models + ' model' + (r.models === 1 ? ' is' : 's are') + ' installed.' : 'No models are installed yet. You can download one in a moment.')));
            next.disabled = false; next.focus();
          } else {
            set(status, problemPanel(r.problem),
              el('ol', { class: 'plain selectable' },
                el('li', { text: 'If Ollama is not installed, install the package named “ollama” with your package manager, or get it from ollama.com.' }),
                el('li', null, 'Start it: ', el('code', { class: 'mono', text: 'systemctl start ollama' }), ' or ', el('code', { class: 'mono', text: 'ollama serve' }), '.'),
                el('li', { text: 'If Ollama runs on another computer, enter its address above.' })));
          }
        };
        frame('Find Ollama',
          'Ollama is the program that runs AI models. Aylmeri sends your messages to it and shows the answers.',
          el('div', { class: 'col', style: { gap: 'var(--s3)' } },
            el('div', { class: 'row' }, address, button('Look again', check, { ic: 'refresh' })), status),
          [el('span', { class: 'row' }, back(), skip()), next]);
        address.addEventListener('keydown', (e) => { if (e.key === 'Enter') check(); });
        check();
      },

      // 3. Where models run
      () => {
        const ml = S.models || { models: [] };
        const count = (loc) => ml.models.filter(m => m.chat && m.location === loc).length;
        const card = (loc, text) => el('div', null, el('div', { class: 'row' }, locationBadge(loc, true)),
          el('div', { text }), el('div', { class: 'faint', text: count(loc) + ' available now' }));
        frame('Where a model runs',
          'Every model and every answer in Aylmeri carries one of these three labels, so you always know where your words go.',
          el('div', { class: 'col', style: { gap: 'var(--s4)' } },
            el('div', { class: 'where' },
              card('on-device', 'Runs on this computer. Nothing leaves it. Speed depends on your hardware.'),
              card('private-server', 'Runs on another computer you set up. Messages go to that address.'),
              card('ollama-cloud', 'Runs on Ollama’s servers. Larger models, but your messages leave this computer.')),
            el('div', { class: 'group' }, el('div', { class: 'item' },
              el('div', { class: 'what' }, el('div', { class: 'name', text: 'Cloud models' }),
                el('div', { class: 'hint', text: 'If allowed, Aylmeri still asks before sending any attached file, evidence or task result to a cloud model, and never switches to one on its own. You can change this later in Settings.' })),
              el('div', { class: 'ctl' }, segmented([{ value: true, label: 'Allow, and ask me' }, { value: false, label: 'Local only' }], allowCloud, v => { allowCloud = v; }))))),
          [el('span', { class: 'row' }, back(), skip()), button('Continue', () => { step = 3; draw(); }, { kind: 'primary' })]);
      },

      // 4. Choose a model
      () => {
        const list = el('div', { class: 'pick', role: 'radiogroup' });
        const done = button('Start chatting', () => finish(false), { kind: 'primary' });
        const pullBox = el('div', { class: 'col' });
        const paint = () => {
          clear(list);
          const ml = S.models || { models: [] };
          const ms = ml.models.filter(m => m.chat && (allowCloud || m.location !== 'ollama-cloud'));
          if (ml.problem) { list.replaceWith(problemPanel(ml.problem)); done.disabled = true; return; }
          if (!ms.length) {
            list.append(el('div', { class: 'muted', style: { padding: 'var(--s3)' }, text: 'No chat model is available yet. Download one below, then choose it here.' }));
            done.disabled = true; return;
          }
          if (!ms.some(m => m.name === chosen)) chosen = (ms.find(m => m.loaded) || ms.find(m => m.location === 'on-device') || ms[0]).name;
          for (const m of ms) {
            list.append(el('button', { role: 'radio', 'aria-pressed': String(m.name === chosen), 'aria-checked': String(m.name === chosen),
              on: { click: () => { chosen = m.name; paint(); } } },
              el('span', { class: 'radio' }),
              el('span', { class: 'grow col', style: { gap: '0' } }, el('span', { class: 'ellipsis', text: m.name }), el('span', { class: 'faint', style: { 'font-size': 'var(--fs-xs)' }, text: modelMeta(m) })),
              capabilityBadges(m), locationBadge(m.location)));
          }
          done.disabled = false;
        };
        const name = el('input', { class: 'input', placeholder: 'For example: llama3.2', spellcheck: 'false' });
        const pull = async () => {
          if (!name.value.trim()) return name.focus();
          try { await call('models.pull', { connection: S.prefs.active_connection, name: name.value.trim() }); set(pullBox, el('div', { class: 'row muted' }, el('span', { class: 'spinner' }), 'Starting the download…')); }
          catch (e) { set(pullBox, problemPanel(asProblem(e))); }
        };
        offPull = on('models.pull', async (ev) => {
          if (ev.done) {
            if (ev.problem) set(pullBox, problemPanel(ev.problem));
            else if (ev.cancelled) clear(pullBox);
            else { set(pullBox, el('div', { class: 'notice ok' }, icon('check', 14), ev.model + ' is ready.')); await refreshModels(true); chosen = ev.model; paint(); }
            return;
          }
          set(pullBox, el('div', { class: 'row' }, el('span', { class: 'muted grow', text: ev.status + (ev.total ? ' · ' + fmtBytes(ev.completed) + ' of ' + fmtBytes(ev.total) : '') }),
            button('Cancel', () => call('models.cancelPull', { connection: S.prefs.active_connection, name: ev.model }), { small: true })),
            progressBar(ev.total ? ev.completed / ev.total : 0));
        });
        frame('Choose a model',
          'This is the model new conversations start with. You can switch at any time from the top of the window.',
          el('div', { class: 'col', style: { gap: 'var(--s3)' } }, list,
            el('details', null, el('summary', { class: 'muted', text: 'Download another model' }),
              el('div', { class: 'col', style: { 'margin-top': 'var(--s2)' } },
                el('div', { class: 'hint faint', text: 'Enter a name from the Ollama library. The server downloads it; this can take several gigabytes.' }),
                el('div', { class: 'row' }, name, button('Download', pull, { ic: 'download' })), pullBox))),
          [el('span', { class: 'row' }, back(), skip()), done]);
        paint();
      },
    ];
    const draw = () => { if (offPull) { offPull(); offPull = null; } steps[step](); };
    draw();
  });
}

export function logoMark(size = 28) {
  const box = el('span', { class: 'mark', style: { width: size + 'px', height: size + 'px', display: 'inline-flex', 'align-items': 'center', 'justify-content': 'center',
    background: 'var(--accent)', color: 'var(--accent-text)', 'border-radius': '7px' } }, icon('logo', Math.round(size * 0.7)));
  return box;
}
