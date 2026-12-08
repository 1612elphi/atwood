# atwood spec

Terminal word processor for creative writing, modelled on WordGrinder.
Markdown is the file format; the editor shows styled text with all markup
hidden. Go, Bubble Tea v2. No AI features of any kind, no network access.

## Scope

In:

- styled editing of a Markdown subset with hidden markers
- autosave in place
- optional sidebar listing the `.md` files of one folder (chapters)
- Esc menu bar plus CUA shortcuts
- find and replace, word counts, typewriter scrolling, focus mode
- settings dialog

Out: AI, spellcheck, smart quotes, underline, export (pandoc exists),
printing, nested lists, tables, images, code blocks as a style, inline
code, footnotes, split views, plugins, version history, sync, Windows
support (may work, untested).

## Stack

|Module|Version|Use|
|---|---|---|
|`charm.land/bubbletea/v2`|v2.2.0|event loop, rendering, key and mouse input|
|`charm.land/lipgloss/v2`|v2.1.1|styles, layout, overlays (menus, dialogs)|
|`charm.land/bubbles/v2`|v2.2.2|`textinput` (prompts, find bar), `key`, `help`|
|`github.com/yuin/goldmark`|v1.8.7|Markdown parsing with source positions|
|`github.com/rivo/uniseg`|v0.4.8 pre-release (pinned by bubbles)|grapheme clusters and display width|
|`github.com/fsnotify/fsnotify`|latest|folder watch|
|`github.com/BurntSushi/toml`|latest|config file|

Module path `github.com/1612elphi/atwood`, Go 1.26.

`bubbles/v2/textarea` is not used for the document. It has no undo, a hard
10,000-line cap (`maxLines`), and renders plain text only, so it cannot
hide markers or show inline italics. The editor is a custom component.

## Document model

```go
type Doc struct {
	Paras []*Para // paragraphs are immutable; an edit replaces the pointer
}

type Para struct {
	Style Style  // Plain, H1, H2, H3, Quote, Bullet, Number, Break, Raw
	Runs  []Run  // empty for Break; one unstyled run for Raw
}

type Run struct {
	Text string // may contain '\n' for hard line breaks (not in Raw)
	Attr Attr   // bitset: Bold, Italic
	Link string // URL; empty when not a link
}
```

Immutable paragraphs make undo snapshots and background saves a copy of
the `Paras` slice header plus pointers, with no deep copy.

Adjacent runs with equal `Attr` and `Link` are merged after every edit.
Cursor position is `(para index, byte offset into the concatenated run
text)`, always on a grapheme boundary.

### Modelled Markdown

|Style|Read from|Written as|
|---|---|---|
|Plain|paragraph|text on one line|
|H1–H3|ATX or setext heading level 1–3|`# `, `## `, `### `|
|Quote|block quote containing only paragraphs|`> ` prefix, `>` line between adjacent quote paragraphs|
|Bullet|list item of an unnested `-`/`*`/`+` list, single paragraph|`- `|
|Number|list item of an unnested ordered list, single paragraph|`1. `, `2. `…, renumbered per run of adjacent Number paragraphs|
|Break|thematic break|`* * *`|

Inline: `*em*`/`_em_` and `**strong**`/`__strong__` map to Italic and
Bold, written as `*x*` and `**x**`. Inline links `[text](url)` map to
`Run.Link`. Hard line breaks (trailing two spaces or `\`) map to `\n` in
the run text, written as `\` + newline. Character references are decoded.

Adjacent Bullet or Number paragraphs are written as a tight list (no blank
line between items). Every other pair of blocks is separated by one blank
line. File ends with one newline.

### Raw blocks

Anything else becomes a Raw paragraph holding the exact source bytes of
the block: H4–H6, code blocks, tables, HTML, nested or multi-paragraph
list items, quotes containing non-paragraph content, link reference
definitions, and any paragraph containing an unmodelled inline construct
(inline code, images, autolinks, reference links, strikethrough, inline
HTML). YAML front matter (`---` on line 1 up to the next `---` line) is
cut before goldmark parsing and becomes the first Raw paragraph.

Source bytes not covered by any goldmark block node (link reference
definitions are dropped from the AST) are recovered by taking each
top-level block's source as the lines from its start line up to the next
block's start line, minus trailing blank lines.

Raw paragraphs render in the faint style with a `▏` margin marker and edit
as plain source text: no attribute toggles, no autoformat. Their bytes are
written back unchanged.

### Writer escaping

The writer escapes text so that `parse(write(doc)) == normalise(doc)`:
`\`, `*`, `_`, `[`, `]`, `` ` `` and `<` everywhere, `&` and `!` where
they would start markup, and line-start sequences that would change the
block type (`#`, `>`, `-`, `+`, `* `, `1.`, `1)`, `---`, `===`, leading
four spaces).

`normalise` is the form Markdown can express: whitespace at the edges of
bold, italic and link runs moves outside the markers, whitespace at the
start and end of each line is trimmed, a hard break at the end of a
paragraph is dropped, and an empty Plain paragraph is dropped. Character
references remain only where no plain form exists (control characters,
emphasis touching a letter inside a word).

### Normalisation rule

A file is written only after an edit. Opening and reading a file never
rewrites it, so untouched chapters keep their original formatting even
when it differs from the writer's output.

## Layout

```
 chapters ──────┐
 01-arrival     │            Chapter One
>02-the-house   │
 03-winter      │      The house stood at the end of a lane that
                │      nobody had paved. *Italic shows as italic.*
                │
                │                     * * *
                │
                │      ▏<!-- raw blocks are dimmed -->
 ───────────────┴──────────────────────────────────────────────────
 02-the-house  saved  1,204 / 48,311 words  Plain  B I
```

- Text column: fixed width (default 72), centred in the space right of the
  sidebar. Narrower terminals shrink the column to fit.
- Sidebar: 24 columns, left. Visible by default when a folder was opened,
  hidden when a single file was opened.
- Status bar: one line at the bottom. Toggle in View menu.
- Menu bar: hidden; Esc shows it over the top line.

### Rendering

|Element|Rendering|
|---|---|
|Bold, Italic|SGR bold, SGR italic|
|Link|SGR underline; URL shown in status bar while cursor is inside the link|
|H1|bold, centred, blank line below|
|H2|bold|
|H3|bold faint|
|Quote|4-column indent with `│ ` bar|
|Bullet|`• ` with hanging indent|
|Number|`N. ` with hanging indent|
|Break|`* * *` centred|
|Raw|faint, `▏` in the left margin, no wrapping changes to its content|
|Selection|reverse video|
|Focus mode|every paragraph except the cursor's paragraph faint|
|Terminators|optional WordGrinder page-edge markers, faint: a subscript-digit ruler, `◥ ▾ ▼ ◤` ticks and a `▔` rule above the first line; a `▁` rule and `◿ △ ◺` ticks below the last line; they scroll with the text|

Only SGR attributes (bold, italic, faint, underline, reverse) are used, with
the terminal's default colours, so the terminal theme applies unchanged.

### Wrapping and performance

Word wrap per paragraph at the column width, by grapheme cluster and
display width (`uniseg`). Wrapped lines are cached per `*Para` pointer and
width, so an edit rewraps only the changed paragraph. `View` renders only
the visible lines.

Targets on an M-series Mac with a 150,000-word file:

|Operation|Target|
|---|---|
|keystroke to rendered frame|≤ 5 ms|
|open and parse|≤ 100 ms|
|autosave|off the input path (in a `tea.Cmd`)|
|folder word count|background, status bar shows the file count first|

Verified with `go test -bench` in `internal/editor` and `internal/doc`
against a generated 150k-word fixture.

## Input

### Key disambiguation

Bubble Tea v2 requests kitty key disambiguation. When the terminal
reports support (`KeyboardEnhancementsMsg.SupportsKeyDisambiguation()`,
e.g. Ghostty), Ctrl+I, Tab, Shift+Enter and Ctrl+Shift+Z are distinct
keys. Without it (Apple Terminal), Ctrl+I and Tab are the same key and
both toggle italic; Shift+Enter falls back to Alt+Enter; Ctrl+Y covers
redo. Tab never inserts a tab character in body text.

### Bindings

|Key|Action|
|---|---|
|Esc|open menu bar (arrows/letters navigate, Esc closes)|
|Ctrl+S|save now|
|Ctrl+Q|quit (saves first; prompts only if the save fails)|
|Ctrl+N|new file in the folder|
|Ctrl+O|focus sidebar, showing it if hidden; Enter opens, Esc returns|
|Ctrl+\\|toggle sidebar|
|F2|rename current file|
|Ctrl+Z|undo|
|Ctrl+Shift+Z, Ctrl+Y|redo|
|Ctrl+X / Ctrl+C / Ctrl+V|cut / copy / paste|
|Ctrl+A|select all|
|Ctrl+B|bold|
|Ctrl+I|italic|
|Ctrl+K|link: prompt for URL on selection; on an existing link, edit or remove|
|Ctrl+P|paragraph style picker|
|Ctrl+F|find bar (find and replace fields)|
|Enter / Shift+Enter in find bar|next / previous match; Ctrl+G also goes to next|
|Shift+Enter, Alt+Enter|hard line break inside a paragraph|
|Enter|split paragraph; on an empty Bullet/Number/Quote item, convert it to Plain|
|Arrows, Home, End, PgUp, PgDn|move by visual line|
|Ctrl/Alt+Left/Right|move by word|
|Ctrl/Alt+Up/Down|move by paragraph|
|Ctrl+Home / Ctrl+End|document start / end|
|Shift + any motion|extend selection|

Ctrl+B and Ctrl+I with a selection toggle the attribute on the selection
(set if any part lacks it, else clear). Without a selection they toggle
the insertion attribute for the next typed text, shown as `B`/`I` in the
status bar.

### Autoformat

At the start of a Plain paragraph, typing these converts the paragraph
style and removes the typed marker:

|Typed|Style|
|---|---|
|`# `, `## `, `### `|H1, H2, H3|
|`> `|Quote|
|`- `, `* `|Bullet|
|`1. `|Number|
|`***` or `---` then Enter|Break|

`--` becomes `—` while typing (setting `em_dash`, default on). Undo right
after an autoformat or em dash reverts to the literal characters.

### Mouse

Click places the cursor, drag selects, double-click selects a word, wheel
scrolls. Clicks in the sidebar select and open files.

### Clipboard

Copy and cut serialise the selection with the Markdown writer and send it
via OSC 52 and, when present, `pbcopy` or `wl-copy`/`xclip`. Ctrl+V reads
the clipboard with `pbpaste` or `wl-paste`/`xclip -o`; Cmd+V arrives as a
bracketed paste (`tea.PasteMsg`). Pasted text is parsed as Markdown, so
styles survive a copy and paste. When the pasted text equals the last
text copied in this session, the copied paragraphs are inserted as they
were, including whitespace at their edges that Markdown drops. Inside a
Raw paragraph paste inserts the text unparsed.

## Menus

Esc opens the menu bar. Each item shows its shortcut.

|Menu|Items|
|---|---|
|File|New, Rename, Save, Quit|
|Edit|Undo, Redo, Cut, Copy, Paste, Select all, Find|
|Style|Bold, Italic, Link, Plain, Heading 1, Heading 2, Heading 3, Quote, Bullet, Numbered, Scene break|
|View|Sidebar, Status bar, Typewriter, Focus mode, Terminators|
|Settings|opens the settings dialog|

Menu and button labels are one to three words. Every longer string
(prompts, confirmations, error messages, empty states) is a copy gap left
for Ruby during implementation, filled with `slopsieve`.

## Files

### Invocation

```
atwood [path]
```

|`path`|Folder|Opens|
|---|---|---|
|omitted|current directory|last file for that folder, else first file|
|directory|that directory|last file for that folder, else first file|
|existing file|its directory|that file|
|non-existent `*.md`|its directory|empty document, created on first save|

A folder with no `.md` files opens an empty document named `untitled.md`,
created on first save.

### Sidebar

Flat list of `*.md` files in the folder (not recursive, dotfiles
excluded), natural sort so `2-x.md` precedes `10-x.md`. Names shown
without `.md`. Operations: open, new (Ctrl+N), rename (F2). Rename keeps
the `.md` extension and refuses existing names. No delete and no reorder;
order comes from filenames.

### Autosave

- Write when the document is dirty and either 2 s passed since the last
  edit, or 30 s passed since the first unsaved edit.
- Also write on file switch, quit, and SIGHUP/SIGTERM/SIGINT.
- Write path: serialise the `Paras` snapshot in a `tea.Cmd`, write to a
  temp file in the same directory, fsync, rename over the target, keep the
  original file mode.
- Status bar shows `saved`, `edited`, or `save failed`. A failed save
  retries on the next trigger. Quit with a failed save prompts.

### External changes

fsnotify watches the folder. Events for files whose content hash equals
the hash of atwood's last write are ignored.

- Current file changed, document clean: reload, keep the cursor at the
  same paragraph index (clamped). Its undo history is cleared.
- Current file changed, document dirty: prompt to keep the editor version
  or load the disk version.
- Files added, removed, renamed: sidebar refreshes.
- Current file deleted: the buffer stays open and dirty; the next save
  recreates it.

### Undo

Undo entries are snapshots of `Doc.Paras` plus the cursor and selection.
Typed text groups into one entry per word or per 1 s pause; every other
command is its own entry. Each file has its own undo and redo stacks,
kept in memory for the whole session across file switches. Stack depth
capped at 500 entries per file.

### Word count

Words are `uniseg` word segments containing a letter or digit, counted
over modelled paragraphs only (Raw excluded). Status bar shows current
file and folder total. Other files' counts are cached by mtime and size.

## Settings

The settings dialog (Settings menu) edits `~/.config/atwood/config.toml`
(`$XDG_CONFIG_HOME` honoured on every OS). Changes apply immediately and
are written immediately.

|Key|Type|Default|
|---|---|---|
|`column_width`|int, 40–120|72|
|`typewriter`|bool|false|
|`focus_mode`|bool|false|
|`em_dash`|bool|true|
|`status_bar`|bool|true|
|`terminators`|bool|false|
|`autosave_idle_ms`|int|2000|

View menu toggles write through to the same keys.

### Session state

`$XDG_STATE_HOME/atwood/state.json` (default `~/.local/state/atwood/`)
maps each folder's absolute path to its last open file and each file's
absolute path to its last cursor paragraph and offset. Written on file
switch and quit.

## Package layout

```
cmd/atwood/main.go      flags, path resolution, tea.Program
internal/doc/           Doc model, goldmark reader, writer, word count
internal/editor/        cursor, selection, edit ops, undo, wrap cache, view
internal/app/           root model: menu, sidebar, status bar, dialogs, find
internal/store/         atomic write, autosave timing, fsnotify, config, state
```

## Tests

Go convention: `_test.go` beside the code.

- `internal/doc`: golden files in `testdata/` covering every modelled
  style, every Raw case, escaping, front matter, hard breaks.
  Properties: `parse(write(d)) == d`; `write(parse(write(parse(s))))
  == write(parse(s))`; Raw bytes unchanged.
- `internal/editor`: insert and delete across paragraph boundaries,
  attribute toggles on partial selections, autoformat and its undo, undo
  grouping, wrap cache invalidation.
- `internal/store`: atomic write keeps the old file on failure, self-write
  events ignored.
- Benchmarks for the performance targets.
