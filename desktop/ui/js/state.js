// Shared state of the interface, and the remembered layout.
import { call } from './bridge.js';
import { debounce } from './dom.js';

export const S = {
  boot: null,      // what Go said at start
  prefs: null,     // current preferences
  models: null,    // what the active connection offers
  route: 'chat',
  sel: { connection: '', model: '' }, // model chosen for the conversation on screen
  window: {},      // remembered layout
};

const subs = new Map();
export function subscribe(topic, fn) {
  if (!subs.has(topic)) subs.set(topic, new Set());
  subs.get(topic).add(fn);
  return () => subs.get(topic).delete(fn);
}
export function publish(topic, data) {
  for (const fn of subs.get(topic) || []) { try { fn(data); } catch (e) { console.error(e); } }
}

const saveWindow = debounce(() => { call('window.save', S.window).catch(() => {}); }, 400);
export function ui(key, fallback) { return key in S.window ? S.window[key] : fallback; }
export function setUI(key, value) { S.window[key] = value; saveWindow(); }

export function findModel(name) {
  return ((S.models && S.models.models) || []).find(m => m.name === name || m.name === name + ':latest') || null;
}
export function currentModel() { return findModel(S.sel.model); }
export function connection(id) {
  return (S.prefs.connections || []).find(c => c.id === (id || S.prefs.active_connection)) || null;
}

export async function refreshModels(force = false) {
  try {
    S.models = await call('models.list', { connection: S.prefs.active_connection, refresh: force });
  } catch (e) {
    S.models = { models: [], problem: { title: e.title, detail: e.detail, fix: e.fix, raw: e.raw } };
  }
  publish('models', S.models);
  return S.models;
}

export async function savePrefs(change) {
  const next = JSON.parse(JSON.stringify(S.prefs));
  change(next);
  S.prefs = await call('prefs.set', next);
  publish('prefs', S.prefs);
  return S.prefs;
}
