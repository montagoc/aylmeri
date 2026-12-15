// Hooks through which the other parts of the application (evidence,
// hosts, tools, tasks, reports, history) add themselves to the frame
// and to the conversation screen.
export const extras = {
  views: {},
  nav: [],
  keys: {},
  shortcuts: [],
  start() {},
  topbar() { return null; },
  status() { return []; },
  fileMenu() { return []; },
  command() {},
  emptyChatActions() { return []; },
  attachMenu() { return []; },
  composerTools() { return null; },
  taskMessage() { return document.createComment('task'); },
  chatInspector() {},
  settings: {},
};
