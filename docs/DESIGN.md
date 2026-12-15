# Aylmeri design system

The interface is a native Linux desktop workspace for security work with
local and cloud Ollama models. It should feel like a professional tool a
practitioner keeps open all day: restrained, dense where the data is
dense, readable, and quiet about the machinery underneath.

Three files hold the system:

| File | Holds |
| --- | --- |
| `desktop/ui/css/tokens.css` | Every colour, type size, spacing step, radius and transition |
| `desktop/ui/css/app.css` | Shell, navigation, panels, controls, tables, dialogs and shared components |
| `desktop/ui/css/views.css` | Screen-specific layout: chat, settings, onboarding, workspace tables, tasks, reports |

Screens are built from DOM nodes in `desktop/ui/js/` (`el()` in `dom.js`).
Nothing assigns `innerHTML`; model output, evidence text and server
responses can only ever be text. Markdown from a model is parsed in Go
into a whitelisted tree (`internal/render`) and drawn by `tree.js`.

## Tokens

All values are CSS custom properties on `:root`. No screen should
introduce a colour, size or spacing value that is not a token.

### Typography

- UI font stack: Inter, Noto Sans, Cantarell, Liberation Sans, system UI.
- Monospace: JetBrains Mono, JetBrainsMono Nerd Font, Cascadia Code,
  DejaVu Sans Mono.
- Scale (multiplied by `--scale`, set from the user's text-size setting):
  - `--fs-xs` 11.5 px: labels, badges, timestamps, table captions.
  - `--fs-sm` 12.5 px: secondary text, hints, buttons in tables.
  - `--fs-md` 13.5 px: default interface text and tables.
  - `--fs-lg` 15 px: view headings, dialog titles.
  - `--fs-xl` 18 px: report/empty-state headings.
  - `--fs-2xl` 22 px: onboarding heading.
  - `--fs-prose` 14.5 px: chat answers, line-height 1.62.
  - `--fs-code` 12.5 px: code, hashes, monospace fields.
- Body line height is 1.45; prose is 1.62; code is 1.55.

### Spacing and sizing

- Steps: `--s0` 4 px, `--s1` 6, `--s2` 8, `--s3` 12, `--s4` 16,
  `--s5` 20, `--s6` 24, `--s7` 32, `--s8` 48.
- `--row` 30 px is the height of a row, input and ordinary button
  (26 px in compact density).
- `--bar` 40 px is the top bar; `--status` 24 px is the status bar.
- Radii are small and limited: `--r-sm` 4 px, `--r-md` 6 px, `--r-lg` 8 px.
  Cards do not float on shadows; borders and background steps do the
  separating.

### Colour roles

Both themes are defined on the same token names in `tokens.css`:
`[data-theme="dark"]` and `[data-theme="light"]`. `data-theme` is set to
`system`, `light` or `dark` resolved at runtime; the system preference is
followed live.

- Surfaces: `--bg` window, `--panel` side panels and cards, `--surface`
  inputs and bubbles, `--raised` menus/dialogs, `--hover`, `--selected`.
- Lines: `--border`, `--border-strong`. Text: `--text`, `--text-2`
  (secondary), `--text-3` (faint).
- Accent: `--accent` / `--accent-text` / `--accent-soft` — actions,
  selection, focus, links.
- Status: `--ok` (verified, active), `--warn` (needs attention, approvals),
  `--danger` (denials, failures, destructive actions). Each has a soft
  background pair for badges and notices.
- Location: `--device` (on this computer), `--private` (private server),
  `--cloud` (Ollama cloud). Every model name and answer carries one.
- Syntax highlighting tokens (`--tok-*`) are defined per theme.

Contrast targets: primary text on background and panel ≥ 7:1 in dark
and light; secondary ≥ 4.5:1; every badge/notice pair uses the soft
background with its matching foreground rather than coloured text on
transparent.

### Focus, motion, motion reduction

- `:focus-visible` uses `--focus`: a 2 px background-coloured ring plus a
  4 px accent ring. Keyboard focus is never removed.
- Transitions are short (`--t-fast` 90 ms, `--t-med` 160 ms) and limited
  to background, border colour and small transforms.
- `prefers-reduced-motion: reduce` stops transitions and slows spinners.
- No decorative gradients, neon, glow borders or animation that competes
  with reading. Progress uses a thin 4 px bar; streaming uses a caret.

## Layout

```
+---------------- top bar: menu, model picker, panel toggles ----------------+
| navigation | central workspace                         | context inspector |
| 244 px     | min 0, flexible                           | 300 px, optional  |
+---------------------------- status bar ------------------------------------+
```

- The shell is a CSS grid in `app.css`. The navigation and inspector
  widths are draggable (resizers with `role="separator"`; double-click
  resets). Widths and open state are saved in the state directory.
- The navigation collapses to a 48 px icon rail (`Ctrl+B`). The inspector
  collapses (`Ctrl+J`) and hides entirely on screens with nothing
  contextual to show (`insp-none`).
- Below 1100 px the inspector becomes a floating panel that starts
  closed; below 760 px the sidebar is always an icon rail and the menu
  bar hides. Minimum window is 880 × 560.
- Each workspace uses the same anatomy: `.view-head` (title, count,
  contextual controls) → optional `.tabs` → `.view-body` / `.table-wrap`.
  Detail pages use `.detail` with sections and a back button (`Esc`).
- The conversation screen is the default: header with editable title,
  scrollable `.chat-col` max 800 px, composer pinned at the bottom with
  attachment chips, scope chip, Chat/Task switch, send/stop button and a
  one-line context note (model location, task mode, token use).

## Components

Shared components live in `desktop/ui/js/ui.js` and `parts.js`:

- **Buttons** (`.btn`, `.primary`, `.danger`, `.ghost`, `.small`, `.icon`).
  Primary is used once per view for the main action. Destructive actions
  never get focus by default in a confirm dialog; the safe choice does.
- **Inputs** (`.input`, `.textarea`, `.select`) with labels in `.field`,
  hints below, and problems shown inline as `.problem` panels with a
  title, detail and a suggested fix. API failures are always `Problem`
  objects with those three parts, never raw stack text.
- **Tables** (`.table.data`, `parts.js` `dataTable`): sticky headers,
  sortable columns via `aria-sort`, keyboard row movement, rows drawn in
  portions of 150 so thousands stay responsive, context menus and
  double-click/Enter to open. Row selection is visible (`--selected`) and
  distinct from hover.
- **Dialogs** (`.scrim` + `.dialog`): modal, focus-trapped, Escape closes,
  `wide` for forms and pickers. The focus rule: a dialog that can send
  material off the machine or destroy something focuses the safe action.
- **Menus** (`.menu`): keyboard navigable (arrows, Enter, Escape),
  separators, checked items, shortcuts right-aligned.
- **Toasts** (`.toasts`): transient status only; errors also leave a
  persistent inline problem where the action happened.
- **Badges** (`.badge` + `ok`, `warn`, `danger`, `accent`, `device`,
  `private`, `cloud`): compact, uppercase-free status labels. Severity
  badges show the scanner's own rating and say so in their tooltip.
- **Notices** (`.notice` + `ok`, `warn`, `danger`): inline explanatory
  blocks for consent, limits, integrity checks and unverified findings.
- **Inspector sections** (`inspSection`): collapsible, state remembered;
  used for Model, Data sharing, Scope, Task and selection details.
- **Chips** (`.chip`): attachments, scope selection, comparison sides.
- **Empty states** (`.empty`): an icon, a plain title, one honest
  explanation and the actions that begin the task. Empty means empty; no
  sample data is ever inserted.
- **Tabs** (`.tabs`): in-screen sections such as Reports / Compare
  assessments, not another navigation level.

### Task and approval components

- The composer's scope chip shows the chosen scope (or “No scope”) and
  the Chat / Task segmented switch. Task mode tints the context note with
  the accent and explains that actions are checked against the scope.
- A task message is a bordered card: status, model, scope, time, last
  activity, statistics row, findings with “Matched to evidence” /
  “Not matched to evidence”, action footer (Open in History, Draft
  report, Stop task).
- The approval block is a `--warn` bordered panel inside the card:
  action description, tool call N of M, the action hash prefix, and two
  buttons — Reject and Allow once. It appears only after Go's scope check
  allowed the action. Nothing has been sent at that point.
- The timeline in History renders one row per recorded event: sequence,
  time, tag and line, with denials/failures coloured danger and allows/
  completion coloured ok. Scope denials include the plain-language reason
  and fix from `scope.Explain`.
- The report editor uses sectioned fields and finding cards; each finding
  shows its evidence status live (green “Supported by cited evidence” or
  yellow “Unverified interpretation”) as references are edited. The
  report inspector repeats the unverified count and offers export.

## Iconography

`dom.js` holds one inline SVG icon set: 24 × 24 viewBox, 1.75 px stroke,
round caps and joins, currentColor, no fills except stop/play. Icons are
decorative (`aria-hidden`) and every icon-only button has a title and an
`aria-label`.

## Keyboard

- Global: `Ctrl+1…6` workspaces, `Ctrl+,` settings, `Ctrl+N` new
  conversation, `Ctrl+K` conversation search, `Ctrl+U` attach, `Ctrl+E`
  export, `Ctrl+I` import evidence, `Ctrl+M` model picker, `Ctrl+L`
  focus message, `Ctrl+B`/`Ctrl+J` panels, `Ctrl++/-/0` text size,
  `Ctrl+/` shortcut list, `Ctrl+Q` quit.
- Chat: Enter sends, Shift+Enter newline, Esc stops an answer, F2 rename.
- Lists: arrows move, Enter opens, Esc backs out of a detail page, F2
  renames a conversation, Delete deletes it.
- Dialogs trap Tab; menus use arrows; all interactive controls are
  reachable buttons/inputs/selects with visible focus.

## Accessibility and desktop behaviour

- Semantic landmarks (`nav`, `main`, `aside`, `header`, `footer`), table
  headers with `aria-sort`, `aria-pressed` on segmented controls, role
  `switch` on toggles, `aria-live` on toasts, `role="alert"` on problems.
- Text is selectable wherever it carries data (answers, evidence, host
  facts, timeline, report preview). A custom context menu provides
  copy/paste because the web view's native menu is disabled.
- The window remembers size, maximised state, panel widths and routes in
  `$XDG_STATE_HOME/aylmeri/window.json`; settings live in
  `$XDG_CONFIG_HOME/aylmeri/preferences.json`; data in
  `$XDG_DATA_HOME/aylmeri`.
- Native file dialogs are used for attach, import evidence, save a copy
  and export; drag-and-drop onto the window imports evidence where the
  Evidence screen is open, or attaches files in Chat.
- The web view loads only embedded assets under a strict CSP: no inline
  scripts, no network connections, no external fonts or images.
- High-DPI: layout is in CSS pixels and scales with the compositor; the
  WebKitGTK window was verified on Hyprland/Wayland at 1.6 scale.
