+++
identifier = "help-page-apps"
title = "Page Apps: Agent-Authored Apps (OpenUI Lang)"

[wiki]
system = true
+++

# Page Apps: Agent-Authored OpenUI Lang Apps

A **page app page** renders an app the agent wrote, either composed **above** the page's markdown content (a top-level ```` ```wiki-page-app ```` fence managed by `PageAppService`) or **embedded inline inside markdown prose** (```` ```wiki-page-app inline ````, ```` ```openui ````, or ```` ```openui-lang ```` fences that flow directly in place between headings, paragraphs, and tables — including fences interpolated inside or emitted by Go `text/template` loops). The agent writes **OpenUI Lang** (against the wiki's own component library, `wiki-core@10`); the wiki parses and renders it in-page with its own Lit components — **no arbitrary HTML/JS executes anywhere**. State persists server-side via `PageAppStateService` and syncs live across tabs and devices via `WatchPageApp`.

Use `PageAppService` and `PageAppStateService` for authoring and state. Both are exposed as gRPC and MCP tools (auto-generated from the proto).

## The language (ground rules — verified against the parser)

- **Every statement is an assignment**: `identifier = Expression`. The **entry point is always `root = <Component>(...)`** — a program without `root =` is rejected at write time.
- **Component calls are positional**: args map onto the component's props in its declared order — `Card("Pomodoro", "body text")` sets `title` then `content`. Named syntax (`title: "x"`) is NOT valid; a mismatched arg is dropped with `excess-args`. Optional trailing props (variants, labels, actions) pass `undefined` to skip: `Button("cancel", undefined, "secondary")`.
- **Children are an array argument**: `Stack([Text("hello"), Button("press")])`.
- **Reactive state is a `$name` declaration**: `$completed = 0`. References interpolate by **string concatenation** — `"sessions: " + $completed` (there is no `{expr}` string interpolation).
- **Unknown components and invalid statements are dropped, never fatal** — the rest renders. Errors come back structured (`{code, component, statementId, message}`) so you can self-correct.
- **Missing a component?** If an app needs a component that isn't in `wiki-core@10`, do **not** fake it with nested `Stack` hacks or drop the feature silently. Build the best program you can **without** the component, tell the user which component is missing and what app it blocked, and **open a feature-request issue on the SimpleWiki GitHub project** (`github.com/brendanjerwin/simple_wiki/issues`) naming the component and the real app it would enable — components get built based on demand from actual apps, so a concrete request with a real use case is the fastest path to getting it. (`Flex`, `Grid`, `Card` variants, `Divider`, `SectionHeader`, `ActionBar`, `Stat`, `Sparkline`, `StreakCalendar`, `Callout`, `KeyValue`, `EmptyState`, `Avatar`, `Badge`, `Icon`, `Skeleton`, `List`, `Image`, `Tooltip`, `Tabs`, `Accordion`, `Switch`, `Checkbox`, `Radio`, `Select`, `SegmentedControl`, `Rating`, `Stepper`, `ChipSelect`, `Slider`, `NumberInput`, `Textarea`, `DatePicker`, `Stopwatch`, `IntervalTimer`, `WikiLink`, `CopyButton`, `Dialog`, `Toast`, `Drawer`, and `MicButton` exist as of `wiki-core@10`.)

## Expressions, conditionals & live aggregations

OpenUI Lang supports reactive expressions and built-in array/date/string functions directly inside programs — prefer these over hardcoding computed totals or duplicating layouts:

- **Conditionals & comparisons**: ternary `cond ? thenExpr : elseExpr` with `==`, `!=`, `<`, `>`, `<=`, `>=` — great for rendering the active wizard step (`$step == 1 ? step1 : step2`) or toggling reactive `disabled` states (`Button("Submit", @Set($done, true), "primary", $name == "")`).
- **Live query & collection builtins**: `@Count(arr)`, `@Sum(arr)`, `@Avg(arr)`, `@Min(arr)`, `@Max(arr)`, `@Round(n, digits?)`, `@Filter(arr, "field", "==", value)`, `@Sort(arr, "field")`, `@Pluck(arr, "field")`, `@Search(arr, query, fields?)` (case-insensitive substring match across dot-paths or all scalar fields), `@Unique(arr, field?)`, `@GroupBy(arr, field)` (`[{ key, items, count }]`), `@Find(arr, field, value)`, `@Slice(arr, start, end?)`, `@Join(arr, sep?)`, `@Concat(a, b)`, `@Includes(haystack, needle)`, `@Each(arr, "item", Component(item.field))`.
- **Date & string builtins**: `@Today()` (local `YYYY-MM-DD`), `@Now()` (UTC ISO-8601), `@Lower(text)`, `@Upper(text)`, `@Trim(text)`.
- **Important `@Each` rule**: inline the template expression inside `@Each(...)` (the loop variable is only in scope inside `@Each`, never in an outer assignment).

```
rows = Query("api_v1_ChecklistService_ListItems", { listName: "groceries" })
remaining = @Count(@Filter(rows.items, "checked", "==", false))
root = Card("Groceries", Stack([
  Text("Remaining: " + remaining, "caption"),
  Table(["Item"], rows.items),
]))
```

## Time-based apps: `Countdown`

`Countdown(seconds, label?, onComplete?, running?)` renders a live countdown that ticks down once per second and shows the remaining time as `m:ss` (`h:mm:ss` past an hour). It is **idle until `running` is true** — the gate's default and a fresh page load both leave it idle (the one exception: the gate value itself is persisted, so if a writer left `$running = true` the reload re-arms, as covered below). `running=false` pauses where the clock stands; a fresh `running=true` after a finish restarts from the full duration. When it reaches zero, `onComplete` runs (any action) and the clock stops.

**The run gate is program-owned.** Bind `running` to a `$variable`, start it with `@Set`, and **pair the stop with the tally inside `onComplete`** — `Action([@Set($holds, $holds + 1), @Set($running, false)])`. That false→true↔true→false cycle is what makes the next start a *real edge* the timer can see; a program that leaves `$running = true` forever cannot restart its timer. For chained/looping timers (Pomodoro phases), `@Set` the next timer's `seconds` (and `running` edges) from `onComplete`. Countdowns are **not persisted timing**: reloading a page starts the clock over at full duration. One nuance to know: `$running` *is* persisted like any `$variable`, so if a writer left it `true` and the page reloads mid-hold, the timer starts fresh at full duration on load — the gate resets only when `onComplete` (or a button) sets it false. That's why the paired `@Set($running, false)` in `onComplete` matters.

**Stretch-timer hold** — a timer per leg, each armed by its own start button:

```
$leftRunning = false
$rightRunning = false
$holds = 0
root = Card("Hamstring routine", Stack([
  Text("holds completed: " + $holds),
  Button("start left-leg hold", @Set($leftRunning, true)),
  Countdown(30, "left leg hold", Action([
    @Set($holds, $holds + 1),
    @Beep(),
    @Set($leftRunning, false),
  ]), $leftRunning),
  Button("start right-leg hold", @Set($rightRunning, true)),
  Countdown(30, "right leg hold", Action([
    @Set($holds, $holds + 1),
    @Beep(),
    @Set($rightRunning, false),
  ]), $rightRunning),
]))
```

Each timer's fourth positional argument binds its `$running` gate. Completing a hold tallies, beeps, and sets the gate false, so the next `@Set(..., true)` is a genuine false→true edge and the timer restarts from 30 — press the next button when you're actually ready for that hold.

### Audio, speech, clipboard, toast, navigation & tool actions: `@Beep`, `@Speak`, `@Copy`, `@Notify`, `@Navigate`, `@Call`

- **`@Beep(kind?)`** plays a short synthesized tone — no external audio files, no agent round-trip. Kinds: `@Beep()` (880 Hz), `@Beep("double")`, `@Beep("low")` (440 Hz).
- **`@Speak(text, rate?)`** speaks a short cue aloud via the browser's Web Speech Synthesis API (`rate` clamped to `0.5`–`2.0`, default `1.0`) — ideal for eyes-free routines (`@Speak("Switch to right leg")`). Degrades silently when unsupported.
- **`@Copy(text)`** copies text directly to the system clipboard (or use `CopyButton(label, text, variant?)` for built-in `"Copied!"` confirmation).
- **`@Notify(message, kind?)`** displays a self-dismissing toast notification (`kind`: `"info"` | `"success"` | `"warning"` | `"error"`) without wiring manual `$toastVisible` state.
- **`@Navigate(page, bare?)`** navigates in-app to `/<page>/view` (or `/<page>/bare` when `bare` is `true`) without opening a new tab; unsafe identifiers are rejected. Great for composing `Action([@Call(...), @Navigate("next_page")])`.
- **`@Call(tool, args?)`** invokes an allowlisted wiki tool directly from an action without an LLM round-trip (e.g. deterministic `PatchFrontmatter`, `ChecklistService` item ops, `SurveyService_SubmitResponse`, `MapService` marker ops). Live `$value` from emitting controls (`Select`, `Switch`, `Checkbox`, `Stepper`, `Rating`, `Input`, `DatePicker`, etc.) works directly inside `@Call`, `Mutation`, `@Notify`, `@Copy`, `@Speak`, `@Navigate`, and `@ToAssistant`! Subsequent steps in `Action([@Call(...), @Notify(...)])` or `Action([@Call(...), @ToAssistant(...)])` halt on failure.

Autoplay policy: the user's first interaction with the page (e.g. pressing the start button) unlocks audio; a `Countdown` or `IntervalTimer` the user started with that click then beeps/speaks on completion.

### Count-up & multi-phase timers: `Stopwatch`, `IntervalTimer`

- **`Stopwatch(label?, running?, onLap?, onStop?)`** renders a count-up timer with Start/Pause, Lap splits, and Reset. `onLap` and `onStop` receive elapsed seconds as `$value`.
- **`IntervalTimer(phases, running?, onPhaseComplete?, onComplete?)`** runs an ordered sequence of `{ label, seconds }` phases with auto-advance, phase progress bar, "Up next" preview, and Skip/Reset controls — ideal for stretch routines, HIIT, or Pomodoro cycles without wiring multiple `Countdown` state machines. `onPhaseComplete` receives the finished phase label as `$value`.

```
root = Card("Hamstring Routine", IntervalTimer([
  { label: "Left Hold", seconds: 30 },
  { label: "Rest", seconds: 10 },
  { label: "Right Hold", seconds: 30 },
], false, @Beep(), Action([@Beep("double"), @Speak("Routine complete"), @Notify("Session logged!", "success")])))
```

## Voice input: `MicButton`

`MicButton(label, template?, mode?, disabled?, onResult?, lang?, interim?)` renders a voice-input button that transcribes the user's speech via the browser's Web Speech API and dispatches a `continue_conversation` action back to you with the recognised text.

**Props:**

| Prop | Type | Default | Description |
|------|------|---------|-------------|
| `label` | string | — | Button label (required). Also used as the accessible `aria-label`. |
| `template` | string | — | Optional message template. `{{transcript}}` is replaced with the recognised text. Absent or empty → raw transcript is sent. Each `{{transcript}}` occurrence is replaced, so the same utterance can appear more than once. |
| `mode` | `"hold"` \| `"tap"` | `"hold"` | **Hold**: recognition runs while the button is physically held (pointerdown → pointerup/leave/cancel). Pointercancel and Escape abort without sending. **Tap**: first click starts, second click (or Escape) stops; Escape aborts. |
| `disabled` | boolean | `false` | Disables the button. |
| `onResult` | action | — | Optional extra action plan to run *after* the `continue_conversation` step (e.g. `@Beep()` for audio feedback). |
| `lang` | string | `navigator.language` | BCP-47 language tag, e.g. `"en-US"`. |
| `interim` | boolean | `true` | Show live interim transcript as a caption below the button while recording. |

**The `{{transcript}}` placeholder** — use it to give the agent context:

```
mic = MicButton("Add note", "Add a training note: {{transcript}}", "tap")
root = Card("Training log", mic)
```

The user speaks; the recognised text replaces `{{transcript}}`; the agent receives `"Add a training note: <what they said>"`.

**Visual design** — the button renders as a square skeuomorphic control (depth, gradient, inset highlights) with a circular microphone icon centred inside it. The `label` text appears below the button as a caption. While recording the button turns red and the mic circle pulses — users can tell at a glance that recording is active. Animation stops when recording stops and is suppressed under `prefers-reduced-motion: reduce`.

**Browser support** — `MicButton` requires Chrome, Edge, or Safari (desktop and mobile). Firefox does not expose `SpeechRecognition` today; on unsupported browsers the button renders as visually disabled with a tooltip. The app always renders — it never crashes.

**Gesture constraint** — recognition starts synchronously from the button's pointer/keyboard handler (browser policy requires microphone access to be triggered by a user gesture). An `onResult` `@Beep()` benefits from the same unlock.

```
$notes = ""
mic = MicButton("Dictate", "Append note: {{transcript}}", "tap", false, @Beep())
root = Card("Voice notes", mic)
```

## Variants, spacing, and progress

**Button variants & disabled** (third and fourth positional props): `Button("label", @action, variant?, disabled?)`. `primary` is the saturated blue CTA (default), `secondary` is the muted bordered button for tertiary actions, `ghost` is the transparent tertiary text button, `danger` is red for destructive actions. Pass a boolean (or reactive expression like `$name == ""`) as the optional fourth positional `disabled` prop to disable the button. All interactive form controls (`Input`, `Select`, `Switch`, `Checkbox`, `Radio`, `Slider`, `NumberInput`, `Textarea`, `DatePicker`) also accept an optional trailing reactive `disabled` boolean. Use one `primary` per the visual emphasis you want; destructive actions get `danger`, everything else stays `secondary`/`ghost`.

**Text size variants** (second positional prop): `Text("content", variant)` — `title` (large heading-style, use inside apps instead of faking headers with bold), `body` (default), `caption` (small secondary text for hints and asides).

**Spacing tokens & alignment**: `Stack([children], direction?, gap?, align?, justify?, wrap?)` and `Flex([children], gap?, align?, justify?, wrap?, direction?)` accept 4pt-grid `gap` tokens — `"sm"`=4px, `"md"`=8px, `"lg"`=16px, `"xl"`=24px — or a raw CSS gap value when you genuinely need one. `align` (`"start"` | `"center"` | `"end"` | `"stretch"`) sets cross-axis alignment (`align-items`), `justify` (`"start"` | `"center"` | `"end"` | `"between"` | `"around"`) sets main-axis distribution (`justify-content`), and `wrap` (boolean) controls `flex-wrap`. Cards and stacks default to a 12px rhythm (`Flex` defaults to 8px); prefer the tokens so multi-card layouts stay on the grid.

**Progress**(total, current?, label?) renders "N of M" with a fill bar; `current` is reactive — `Progress($total, $done, "label?")` and `@Set($done, $done + 1)` advance it live. Good for tallies that aren't a countdown.

**Steps**(current, total, onBack?, onNext?, label?, stepLabels?) renders "step N of M" with back/next buttons aligned like an action bar (Back on the left, Next/Finish pinned to the right): `Steps($i, 4, @Set($i, $i - 1), @Set($i, $i + 1), "routine", ["Warm-up", "Leg Swings", "Hamstring Hold", "Forward Bend"])`. A button renders only when its action is provided; pass `undefined` for `onBack` on step 1 (Next still stays pinned on the right) and clamp `$i` to the range yourself. When the optional 6th positional `stepLabels` array is provided, the indicator displays the current step name (`step 2 of 4 — Leg Swings`) and the Next button previews the next step (`Next → Hamstring Hold`, or `Finish` on the final step).

```
$i = 1
root = Card("Hamstring Routine", Stack([
  Steps($i, 4, @Set($i, $i - 1), @Set($i, $i + 1), "Daily mobility", ["Warm-up", "Leg Swings", "Hamstring Hold", "Forward Bend"]),
]))
```

### Primary action placement & `ActionBar`

**ActionBar**(primary, secondary?, destructive?) is the canonical footer bar for card, wizard, and form views. Always use `ActionBar` instead of hand-rolling a horizontal `Stack` of navigation buttons:

- **One primary CTA, right-aligned**: `primary` (first positional, required) is pinned to the trailing (right) edge — even on step 1 when `secondary` is omitted. **Never** insert an empty `Button("", ..., "ghost")` as a layout spacer (empty button labels also trigger an `empty-button-label` parse diagnostic).
- **Secondary navigation on the left**: `secondary` (second positional, optional) holds `Back`, `Cancel`, or secondary/ghost buttons on the leading (left) edge. Accepts a single button or an array `[Button(...), Button(...)]`.
- **Destructive actions visually isolated**: `destructive` (third positional, optional) places `danger` actions (`Reset`, `Delete`) on the far leading edge, separated from the primary CTA so destructive actions are never adjacent to primary. Skip `secondary` with `undefined` when passing only `primary` and `destructive`: `ActionBar(saveBtn, undefined, deleteBtn)`.
- **Mobile responsive**: Below 520px, `ActionBar` stacks vertically with the primary CTA on top at full width and secondary/destructive below.

```
$step = 2
$holds = 0
root = Card("Step 2 — Hamstring Hold", Stack([
  Text("Holds logged: " + $holds, "caption"),
  Button("Log hold (no timer)", @Set($holds, $holds + 1), "secondary"),
  ActionBar(
    Button("Next → Forward Bend", @Set($step, 3)),
    Button("Back", @Set($step, 1), "ghost"),
    Button("Reset routine", @Set($step, 1), "danger"),
  ),
]))
```

**When to use `Steps` vs `ActionBar`**:

- Use **`Steps`** when a wizard only needs standard sequential navigation (`step N of M` + Back + Next/Finish), optionally naming each step with `stepLabels`.
- Use **`ActionBar`** at the bottom of a card when a view needs custom button copy, multiple secondary actions, a destructive action, or form/dialog submission controls.

**Naming disambiguation (never two competing "Done" buttons)**:

- Keep **exactly one `primary` button per view**, living in `ActionBar` (or `Steps`) and reserved for advancing or finishing the view — e.g. `"Next → Forward Bend"`, `"✓ Finish routine"`, or `"Save"`.
- Give inline item-level actions inside the card body a distinct verb-first label and a `secondary`/`ghost` variant (or use `Checkbox`/`Switch`) — e.g. `"Log hold (no timer)"` or `"Record set"` rather than `"Hold done"` next to `"Done → Forward Bend"`.

## Overlays: `Dialog`, `Toast`, `Drawer`

**Drawer**(open, placement?, children, onClose?) renders a slide-in panel from one edge of the viewport when `open` is true. Clicking the backdrop dispatches `onClose`. `placement` sets the edge: `"right"` (default), `"left"`, or `"bottom"`. Use for detail panels and settings without a full-screen modal.

```
$drawerOpen = false
details = Stack([Text("Exercise details", "title"), Text("3 sets of 12 reps"), Button("Close", @Set($drawerOpen, false), "secondary")])
drawer = Drawer($drawerOpen, "right", [details], @Set($drawerOpen, false))
root = Card("Routine", Stack([Button("View details", @Set($drawerOpen, true)), drawer]))
```

**Dialog**(title?, open, children, onClose?) renders a modal overlay when `open` is true. Bind `$open = false` and use @Set to open/close. Clicking the backdrop or the × button dispatches `onClose`. Use this for confirmation flows that previously routed through @ToAssistant.

```
$open = false
body = Stack([
  Text("This will clear all progress. Continue?"),
  Stack([
    Button("Clear", @ToAssistant("clear my progress"), "danger"),
    Button("Cancel", @Set($open, false), "secondary"),
  ], "horizontal", "md"),
])
dlg = Dialog("Confirm Reset", $open, [body], @Set($open, false))
root = Card("Hamstring Routine", Stack([
  Button("Reset", @Set($open, true), "danger"),
  dlg,
]))
```

**Toast**(message, visible, kind?, onDismiss?, durationMs?) renders a brief notification fixed at the bottom-right of the viewport when `visible` is true. Kinds: `"info"` (default, blue), `"success"` (green), `"warning"` (amber), `"error"` (red). The × button dispatches `onDismiss` — use `@Set($visible, false)`. Pass optional 5th positional `durationMs` (e.g. `3000`) to auto-dismiss, or use `@Notify("Session saved!", "success")` from any action without wiring `$visible` state.

```
$toastVisible = false
toast = Toast("Session saved!", $toastVisible, "success", @Set($toastVisible, false))
root = Card("App", Stack([
  Button("Save", @Set($toastVisible, true)),
  toast,
]))
```

## Form controls: `Switch`, `Checkbox`, `Radio`, `Select`, `Slider`, `NumberInput`, `Textarea`, `DatePicker`

**Switch**(label?, checked, onChange) renders a boolean toggle — the right choice for "Struggled / Completed" toggles and any on/off state, replacing restyled Buttons. Bind a boolean `$variable` and update it with `@Set($var, $value)` (where `$value` is the new checked boolean):

```
$struggled = false
sw = Switch("Struggled", $struggled, @Set($struggled, $value))
root = Card("Leg hold", Stack([
  sw,
  Text("status: " + $struggled),
]))
```

**Checkbox**(label?, checked, onChange) renders a native square checkbox — the standard checkmark control for boolean states like task completion, opt-ins, and "done" flags. Like Switch it binds a boolean `$variable` and updates it with `@Set($var, $value)`:

```
$done = false
cb = Checkbox("Done", $done, @Set($done, $value))
root = Card("Task", Stack([
  cb,
  Text("status: " + $done),
]))
```

**Select**(label?, value, onChange, options) renders a dropdown that lets the user pick one item from an `options` list. Bind a `$variable` to persist the selection and react to changes with `@Set($var, $value)`:

```
$routine = "strength"
picker = Select("Routine type", $routine, @Set($routine, $value), ["strength", "mobility", "cardio"])
root = Card("Workout Picker", Stack([
  picker,
  Text("selected: " + $routine),
]))
```

**Radio**(label?, options, selected, onSelect) renders a radio group that lets the user pick exactly one option from an `options` list. Bind a `$variable` to the current choice and react to changes with `@Set($var, $value)`:

```
$size = "md"
picker = Radio("Size", ["sm", "md", "lg"], $size, @Set($size, $value))
root = Card("Shirt Picker", Stack([
  picker,
  Text("selected: " + $size),
]))
```

**Slider**(label?, min, max, step, value, onChange) renders a native range slider for picking a number within bounds. Bind a numeric `$variable` to persist the value and update it with `@Set($var, $value)` (where `$value` is the new number). Defaults when omitted: `min` 0, `max` 100, `step` 1:

```
$holdSeconds = 30
sl = Slider("Hold seconds", 5, 120, 5, $holdSeconds, @Set($holdSeconds, $value))
root = Card("Leg Hold Timer", Stack([
  sl,
  Text("configured: " + $holdSeconds + "s"),
]))
```

**NumberInput**(label?, min, max, step, value, onChange) renders a numeric text field for typing an exact value — the complement to Slider, which picks within bounds by dragging. It commits on change (when you leave or press Enter, not per keystroke), and binds a numeric `$variable` updated with `@Set($var, $value)`. Defaults when omitted: `step` 1; `min`/`max` unrestricted. Non-numeric input is rejected:

```
$reps = 10
num = NumberInput("Reps", 1, 100, 1, $reps, @Set($reps, $value))
root = Card("Strength Log", Stack([
  num,
  Text("logged: " + $reps + " reps"),
]))
```

**Textarea**(label?, placeholder?, rows?, value, onChange) renders a multiline text field for free-form notes — the Input sibling with more room. It commits on change (when you leave the field, not per keystroke), and binds a string `$variable` updated with `@Set($var, $value)`. Defaults when omitted: `rows` 4:

```
$notes = ""
ta = Textarea("Session notes", "how did it feel?", 6, $notes, @Set($notes, $value))
root = Card("Training Journal", Stack([
  ta,
  Text("you wrote: " + $notes),
]))
```

**DatePicker**(label?, value, onChange) renders a native date input for picking a calendar date — deadlines, session dates, log entries. Binds an ISO date string (`yyyy-mm-dd`) `$variable` updated with `@Set($var, $value)`; the browser enforces valid dates, so no custom validation. A missing or invalid value renders the empty (unset) picker:

```
$due = ""
due = DatePicker("Due date", $due, @Set($due, $value))
root = Card("Sprint Board", Stack([
  due,
  Text("sprint ends: " + $due),
]))
```


## Navigation: `Tabs`, `Accordion`

**Tabs**(labels, children, active?, onTabChange?) renders a tab bar that shows one panel at a time — the direct replacement for Steps-hack multi-section layouts. `labels` is the array of tab header strings (positional first); `children` the matching array of content panels. Bind a `$variable` to persist which tab is active across reloads:

```
$tab = 0
panelA = Stack([Text("Overview content")])
panelB = Stack([Text("Details content")])
root = Card("Hamstring Routine", Tabs(["Overview", "Details"], [panelA, panelB], $tab, @Set($tab, $value)))
```

Without `active`/`onTabChange` the first panel shows by default (clicking tabs has no visible effect — always bind `$tab = 0` for interactive use).

**Accordion**(title, children) renders a collapsible section using the browser's native `<details>`/`<summary>` elements — no `$variable` needed; the browser manages expanded state. Stack multiple Accordions to form an accordion group:

```
warmup = Stack([Text("arm circles"), Text("leg swings")])
workout = Stack([Text("squats 3×12"), Text("lunges 3×10")])
root = Card("Routine", Stack([
  Accordion("Warm-up", [warmup]),
  Accordion("Workout", [workout]),
]))
```

## Metrics, callouts & compact controls (`wiki-core@7`)

- **`Stat(label, value, delta?, trend?, caption?)`** — Big KPI metric tile (`trend`: `"up"` | `"down"` | `"neutral"`). Pair with `Grid` and `@Count`/`@Sum`/`@Avg`.
- **`Sparkline(values, label?, kind?)`** — Compact inline SVG trend (`kind`: `"line"` default or `"bar"`).
- **`StreakCalendar(dates, weeks?, label?)`** — GitHub-style habit heatmap from ISO `YYYY-MM-DD` dates (`weeks`: 1–52, default 12) with streak and total summary.
- **`Callout(title, message, kind?)`** — Persistent inline alert banner (`kind`: `"info"` | `"success"` | `"warning"` | `"error"`).
- **`KeyValue(items)`** — Aligned `Label — Value` summary list: `KeyValue([["Prep", "10 min"], ["Servings", 4]])`.
- **`EmptyState(title, description?, icon?, action?)`** — Centered zero-state block with optional curated `Icon` name and optional `Button`.
- **`SegmentedControl(options, selected, onSelect, label?, disabled?)`** — Compact horizontal pill selector (`7d | 30d | All`).
- **`Rating(value, max?, onChange?, label?, kind?, disabled?)`** — 1–10 clickable `"star"` / `"heart"` / `"scale"` picker.
- **`Stepper(value, onChange, min?, max?, step?, label?, disabled?)`** — Tactile `−  N  +` counter for reps, servings, or counts.
- **`ChipSelect(options, selected, onChange, label?, disabled?)`** — Multi-select toggleable chip group bound to a `$string[]`.
- **`Combobox(placeholder?, value, onChange, options, allowCustom?, label?, disabled?)`** — Type-to-filter autocomplete input bound to a `$string`. Pair with `@Pluck(arr, "field")` to suggest existing values from a `Query(...)` while still allowing custom entries (`allowCustom` defaults to `true`).
- **`WikiLink(page, label?, variant?)`** — Safe in-app link to another wiki page (`/<page>/view`, `variant`: `"link"` | `"button"` | `"secondary"`) without opening a new tab.
- **`CopyButton(label, text, variant?)`** — One-tap clipboard copy button with `"Copied!"` feedback.

## Display: `Avatar`, `Badge`, `Icon`, `Skeleton`, `List`, `Image`

`Badge(label, variant?)` renders a small inline pill label — the right tool for statuses, counts, and tags that used to get faked with restyled Buttons. It is **non-interactive** and takes no action. The optional second positional `variant` sets emphasis: `"primary"` (default, accent-tinted), `"secondary"` (muted bordered chip), `"ghost"` (transparent), `"danger"` (error-tinted), or `"accent"` (accent-tinted with a matching outline).

```
root = Card("Workout", Stack([
  SectionHeader("Warm-up", [Badge("5 min", "secondary")]),
  SectionHeader("Workout", [Badge("4 sets")]),
  SectionHeader("Cooldown", [Badge("injured", "danger")]),
]))
```

`Icon(name)` renders a small inline SVG glyph from a **curated set** of 31 names: `check`, `close`, `info`, `warn`, `error`, `chevron-left`, `chevron-right`, `arrow-left`, `arrow-right`, `play`, `pause`, `calendar`, `clock`, `user`, `image`, `plus`, `minus`, `trash`, `edit`, `search`, `star`, `heart`, `flame`, `trophy`, `bell`, `refresh`, `home`, `link`, `settings`, `filter`, `copy`. The icon is **decorative** (`aria-hidden`, non-interactive), follows the surrounding text color, and scales with the local font size, so it reads like a text glyph inside a `Stack` row or next to a `Badge`. Unknown names fail at parse time. There are **no external fetches** — every glyph ships inside the wiki, so icons render offline and never depend on a CDN.
```
check = Icon("check")
warn = Icon("warn")
root = Card("Workout", Stack([
  SectionHeader("Warm-up 5 min", [Badge("stretch", "secondary")]),
  Stack([check, Text("complete")], undefined, "sm"),
  Stack([warn, Text("left hamstring — 2 fails")], undefined, "sm"),
]))
```

`Avatar(src?, initials?, size?)` renders a circular avatar. `src` accepts an uploaded-file URL from `FileStorageService` (the `/uploads/...` link its upload returns) or any http(s) image URL; when `src` is absent or the image fails to load, the second-positional `initials` fallback shows instead (trimmed to two letters — no initials and you get a person glyph). `size` is the diameter: `"md"` (32px, default), `"sm"` (24px), or `"lg"` (48px). Non-interactive.

```
bj = Avatar("/uploads/sha256-CU7VONBJPNC6XSXU2I3QT2WDP2ASRMHSEKJZPQEV4DI2ML6IXJBA====", "BJ", "md")
tc = Avatar(undefined, "TC", "md")
ghost = Avatar(undefined, "WX", "md")
root = Card("Team", Stack([
  Stack([bj, Text("Brendan")], "horizontal", "sm"),
  Stack([tc, Text("Tessa")], "horizontal", "sm"),
  Stack([ghost, Text("WX (no photo yet)")], "horizontal", "sm"),
], undefined, "md"))
```

`Skeleton(kind?)` renders a **shimmer placeholder** that marks content still loading — the grey animated bars you see in feed and dashboard apps while data is on its way. `kind` sets the shape: `"text"` (default, a full-width line), `"title"` (a shorter block), `"card"` (a full-width rounded block), or `"circle"` (a 32px circular placeholder sized to match `Avatar` md). It is **pure CSS and stateless**: the shimmer runs entirely in the wiki's design system, takes no children, dispatches no action, and is invisible to screen readers (it marks loading, it is not content). Standalone placeholders animate until the app is re-rendered without them; to drive the switch from real state, bind a `$boolean` as the second positional `loading` argument (Query-friendly): while it is `false` the block disappears and real content takes its place — flip it back to `true` and the skeleton returns.

```
$loading = true
placeholderHeader = Skeleton("card")
placeholderTeam = Stack([Skeleton("circle"), Skeleton("text", $loading)], "horizontal", "sm")
root = Card("Feed", Stack([
  placeholderHeader,
  Stack([Skeleton("title"), Skeleton("text")], "horizontal", "sm"),
  Button("content ready", @Set($loading, false)),
], undefined, "sm"))
```

In the example the ungated `Skeleton("circle")` inside `placeholderTeam` animates until a re-write of the app drops it, while the `$loading`-gated `Skeleton("text", $loading)` disappears (and returns) purely by flipping `$loading` — prefer the gate whenever a Button or `MergeState` can own the flip.

`List(items, ordered?)` renders a real bulleted or numbered list — the right tool when a `Stack` of caption rows is really an ordered procedure or a tally of values. `items` is an array of plain strings (or `Text` children, which render their text inside the bullet); the optional second positional `ordered` renders a numbered `<ol>` when true, a bulleted `<ul>` by default. Semantic `<ul>`/`<ol>`/`<li>` markup — screen readers announce a real list. Non-interactive.

```
ingredients = List(["2 leg quarters", "1 tbsp smoked paprika", "3 cloves garlic"])
steps = List(["Season the chicken", "Sear skin-side down 6 min", "Roast at 425°F for 20 min"], true)
root = Card("Paprika chicken", Stack([
  SectionHeader("Ingredients", [Text("serves 4", "caption")]),
  ingredients,
  SectionHeader("Steps", [Text("about 30 min", "caption")]),
  steps,
]))
```

`Image(src, alt?, width?, height?, fit?)` renders a content image inside the app — the direct target for the wiki's upload surface. `src` accepts an uploaded-file URL from `FileStorageService` (the `/uploads/...` link its upload returns) or a fully-qualified `https://` URL; unsafe values (`http://`, `javascript:`, `data:`, protocol-relative `//`) are rejected and render a broken-image fallback instead of fetching. `alt` decides semantics: real alt text makes an **informative** image (screen readers announce it); an empty or absent `alt` makes a **decorative** one (hidden from assistive tech). `width`/`height` are optional numbers in CSS pixels, emitted as native `<img>` attributes; `fit` sets how the image fills its box: `"cover"` (default), `"contain"`, or `"fill"`. If an upload later disappears, the image swaps to a muted broken-image glyph rather than an empty hole. Non-interactive.

```
hero = Image("/uploads/sha256-CU7VONBJPNC6XSXU2I3QT2WDP2ASRMHSEKJZPQEV4DI2ML6IXJBA===?filename=paprika-chicken.png", "paprika chicken fresh out of the oven", 720, 405, "cover")
chefBadge = Image("https://upload.wikimedia.org/wikipedia/commons/6/6a/Chef.png", "chef mascot", 96, 96, "contain")
ribbon = Image("/uploads/sha256-oBk2EDev81Ge2ce6saJlXuzvxW1gao6U0NVAXwboco6====?filename=ribbon.png")
root = Card("Paprika chicken", Stack([
  hero,
  Stack([chefBadge, Text("as made by you")], "horizontal", "sm"),
  ribbon,
]))
```

## Layout: `Stack`, `Flex`, `Grid`, `Span`, `Divider`, `SectionHeader`

**Stack**(children, direction?, gap?, align?, justify?, wrap?) — vertical-first flex container (`direction`: `"vertical"` default or `"horizontal"`). Positional args after `gap`:

- `align` (4th, optional): `"start"` | `"center"` | `"end"` | `"stretch"` (`align-items`)
- `justify` (5th, optional): `"start"` | `"center"` | `"end"` | `"between"` | `"around"` (`justify-content`)
- `wrap` (6th, optional boolean): `true` wraps items cleanly on overflow (default for horizontal `Stack`); `false` disables wrapping (`nowrap`). Horizontal `Stack`s stay horizontal on phones and wrap only when items overflow the container width — they do not unconditionally collapse to a column at 520px.

```
voiceBtn = MicButton("Dictate")
root = Card("Pantry", Stack([
  Stack([voiceBtn], "horizontal", "sm", "center", "center"),
  Text("Tap to add items by voice", "caption"),
], "vertical", "md", "center"))
```

**Flex**(children, gap?, align?, justify?, wrap?, direction?) — horizontal-first CSS flexbox container (`direction`: `"row"` default or `"column"`, `wrap`: `true` default, `align`: `"center"` default in row mode, `gap`: 8px default). Stays side-by-side on phones and wraps to the next line only when children actually overflow the container width. Prefer `Flex` for compact rows like item title + badge headers, side-by-side button pairs, wrapping chip/badge rows, or centering standalone controls without passing `"horizontal"`:

```
header = Flex([Text("Chicken Breast"), Badge("Proteins")], "sm", "center", "between")
actions = Flex([Button("Shop", undefined, "secondary"), Button("Restocked")], "sm")
tags = Flex([Badge("Freezer", "secondary"), Badge("Staple", "secondary"), Badge("High Protein")], "sm")
root = Card("Pantry Item", Stack([header, actions, Divider(), tags], "vertical", "sm"))
```

**Grid**(children, cols?, gap?) — children FIRST, then columns: `Grid([a, b, c, d], 2, "lg")` lays four children into a 2-column grid. `cols` accepts `2`, `3`, or the `"sidebar"` preset (240px main column + flexible rest). `gap` takes the same 4pt tokens as Stack. Grids collapse to one column below 520px — author as if each cell may stack vertically.

**Span**(n, children) — makes its children span `n` grid columns *inside a Grid*: `Grid([Span(2, [Text("wide")]), Text("narrow")], 2)`. `n` accepts 1, 2, or 3 — anything else is rejected at parse time. Rendered as inline `grid-column: span n`. Note the opposite argument order from Grid (count first here — `n` is a required number, so a reversed call fails loudly rather than silently mis-binding).

**Divider**() — a horizontal rule. **SectionHeader**(title, trailing?) — a titled section row with a hairline rule and optional trailing content: `SectionHeader("Workout", [Text("4 sets", "caption")])`.

```
root = Card("Routine", Stack([
  SectionHeader("Warm-up", [Text("5 min", "caption")]),
  Grid([Text("arm circles"), Text("leg swings")], 2, "md"),
  Divider(),
  SectionHeader("Workout", [Text("4 sets", "caption")]),
  Grid([Progress(3, 1, "set 1"), Progress(3, 2, "set 2")], 2),
]))
```

## Tooltips: `Tooltip`

`Tooltip(text, children?)` wraps any children with a hover tooltip that shows `text`. Pure CSS — no per-element IDs, no JavaScript. Works anywhere a child is accepted.

```
tip = Tooltip("Hold for 30 s", [Button("start")])
root = Card("Hamstring routine", Stack([tip]))
```

**Composes with anything**: wrap a `Button`, `Text`, `SectionHeader`, or any other component:

```
root = Card("Routine", Stack([
  Tooltip("Complete one set before continuing", [SectionHeader("Exercise 1")]),
  Tooltip("Tap to mark done", [Button("mark done", @Set($done, $done + 1))]),
]))
```

**Accessibility**: the `title` attribute is also set, so keyboard users and screen readers get the tooltip text natively. The CSS bubble appears on mouse hover; `title` covers the keyboard/touch path.

**Card variants** (third positional prop): `Card("title", children, variant)` — `elevated` (stronger shadow, no border) for hero content, `outlined` (flat, thin border) for quiet panels, `filled` (sunken background) for grouped secondary content, `accent` (accent-tinted wash) for highlight cards. The default card stays as before. Include `undefined` as the third arg when you want a backdrop without a variant: `Card("title", children, undefined, url)`.

**Card background image** (fourth positional prop): `Card("title", children, "elevated", "https://example.com/hero.jpg")` or with a wiki-uploaded file: `Card("title", children, undefined, "/uploads/<hash>?filename=photo.png")` (the URL you get from the FileStorageService upload tool). The image renders as a cover-fit backdrop behind the card with an automatic theme-tinted contrast layer (light scrim in light theme, dark in dark) so text stays readable. Only fully-qualified `https://` URLs or wiki `/uploads/` URLs are accepted — `http://`, `javascript:`, `data:`, and protocol-relative (`//…`) URLs are silently dropped, so a domain-restricted hero photo should be uploaded to the wiki first.

## Inline embedded apps (flowing with page content)

To embed one or more interactive OpenUI Lang widgets **directly in the flow of a markdown document** (between headings, paragraphs, or checklists), wrap each program in an inline fence using ```` ```wiki-page-app inline ````, ```` ```openui ````, or ```` ```openui-lang ````:

````markdown
## Warm-up

Spend two minutes loosening up before holds:

```openui
$warmDone = false
root = Card("Warm-up Check", Checkbox("2-minute mobility done", $warmDone, @Set($warmDone, $value)))
```

## Main Hold

```wiki-page-app inline
$holds = 0
root = Card("Hamstring Hold", Stack([
  Stat("Holds completed", $holds),
  Button("Log hold", @Set($holds, $holds + 1)),
]))
```
````

- **Multiple inline apps per page**: every inline fence renders right where it appears in the markdown without page-level "Remove the app" chrome.
- **Shared persistent state**: all inline apps on the same page share that page's `PageAppStateService` `$variables` — updating `$holds` in one inline widget immediately syncs live to sibling inline widgets on the same page and persists across reloads.
- **Top-level vs inline**: use `PageAppService` (```` ```wiki-page-app ````) when the page hosts a primary app composed above prose and installable via `/<page>/bare`; use inline fences (```` ```openui ```` / ```` ```wiki-page-app inline ````) when embedding interactive widgets inside prose sections.

## Standalone app mode & install (PWA)

Any page with a page app can be opened as a **standalone app** at `/<page>/bare` — the app fills the viewport with **no wiki chrome**: no menus, no prose, no chat panel. It uses the same wiki session/auth, and app state works exactly as on the wiki page.

That bare URL is also the **installable** surface: the shell links a per-app web app manifest (`/manifest.json?page=<page>`, standalone display, its own start URL), so modern browsers (Chrome 93+, Safari 16.4+; **no service worker needed** — see the wiki's zero-caching PWA decision) offer **Install app** from the address bar. On the wiki page, `<wiki-pwa-install>` in the compact footer next to "Remove app" renders a platform-labelled install link (**Install App** on Chrome, **Add to Home Screen** on iOS, **Add to Dock** on Mac Safari) to `/<page>/bare?install=1`. Opening `/<page>/bare?install=1` switches to app-only view, strips `?install=1` from the URL, and opens a modal dialog: on Chrome it triggers the browser's native install dialog (`beforeinstallprompt`), and on iOS Safari / macOS Safari / other browsers it displays platform-specific installation steps. Normal `/<page>/bare` visits omit install and **Remove app** chrome and lock viewport scaling for app-like touch interaction. Pages without a page app return 404 for `/bare` — there is nothing to install.

## For Agents

### Quick start (the whole authoring flow in one block)

You are on a page and the user wants an app. This is the exact sequence — nothing else needed:

1. `ReadPage` — page "help-page-apps" (this page; the language below is the whole spec).
2. Compose the program. **Mental checklist**: every statement `identifier = Expression`; entry `root = Component(positional args...)`; children are arrays `Stack([...])`; state `$name = default`; interpolation `"text " + $name` ONLY (no braces); buttons `Button("label")` or `Button("label", @ToAssistant("msg"))`.
3. Place it:
   - App about this page's content → `SetPageApp{page: "<this page>", source: <program>}` (composes above prose; prose survives).
   - App about a separate topic → `CreatePage` for a new page + `SetPageApp` there + add a wikilink here.
4. Tell the user what you built and where.
5. Iterate on request: `GetPageApp` → modify program text → `SetPageApp` (with `expected_version_hash` from step 4's read) → hot-swap happens automatically.

If `SetPageApp` rejects: the error names the violation (missing `root =`, too large, fence chars). Fix the program, resend. Do NOT guess language rules from memory — reread the ground rules above.

### The decision: where does the app live?

- **Default: new page + wikilink.** The app is about a recurring topic or belongs to other content ("make me a pomodoro", "a tracker for my habits"). `CreatePage` → `SetPageApp` on the new page → add a wikilink from the current page, and say in chat what you did and why.
- **Attached to this page** when the app is *for this page's content* ("put a dashboard on this page", "a tracker atop this list"). Prose stays; the app renders above it.
- **App alone on this page** only when the user wants this page to *be* the app (scratch page, "just the app"). Send `confirm_replace_content: true` — the mechanical guard rejects silently clearing substantial prose otherwise, and that's deliberate.
- **Never** convert: system pages, template pages, inventory/blog/checklist-structured pages, profile pages, or a page already hosting a different page app.

### Writing an app: `api_v1_PageAppService_SetPageApp`

The single write door. Program source goes in `source`; OCC via `expected_version_hash`:

```json
{
  "page": "pomodoro",
  "source": "$completed = 0\nroot = Card(\"Pomodoro\", \"sessions: \" + $completed)\n",
  "expected_version_hash": ""
}
```

- First write on a page without a page app: omit `expected_version_hash` (empty is accepted).
- Iterating: **send the full updated program** via `SetPageApp` with the hash you read (`GetPageApp`/`WatchPageApp`). (The browser host merges streamed patches itself; your reliable agent loop is read→modify→write with OCC.)
- Conflict (`Aborted`): the page app changed since you read it. Re-run `GetPageApp`, re-apply your change, retry.
- Server validation is **conservative** (structural: non-empty, has `root =`, size cap 64 KiB, must not contain a ``` fence terminator — the wiki wraps the source itself). It cannot fully parse the language — that happens in the browser. Gross violations reject with `InvalidArgument`; partial-but-renderable programs accept.
- **Stamps are server-managed**: `lang = "openui-lang"`, `version`, `version_hash`, `library = "wiki-core@10"`, `updated_at`/`updated_by`/`automated`. Never hand-write them via frontmatter tools — the `wiki.*` namespace rejects generic frontmatter writes and names the right service.

### Reading the current app: `api_v1_PageAppService_GetPageApp`

```json
{ "page": "pomodoro" }
```

Returns `source` plus the stamps (`version_hash` is your OCC handle). `NotFound` = the page has no page app.

### Persisting state: `api_v1_PageAppStateService_MergePageAppState`

Deep-merge partial state (scalars replace, arrays union, nested structs merge). CAS'd on `state_expected_version_hash` — **independent** of the page's markdown hash:

```json
{
  "page": "pomodoro",
  "state": {"$completed": 3, "weekly": {"2026-W43": 2}},
  "state_expected_version_hash": "sha256:…"
}
```

**State keys are the program's `$`-prefixed variable names** — a `$completed` declaration persists as the key `"$completed"`. A merge key the program doesn't declare is orphaned: nothing reads it back.

- Seed/derive state for charts here. `GetPageAppState` reads it; `DeletePageAppState` resets it.
- Conflict (`Aborted`): another writer (another tab, the running app) moved first. `GetPageAppState` → re-apply → retry.
- **Never use browser `localStorage`/`sessionStorage` for page app state** — it collides across page apps and the wiki shell on one origin, and it's per-device. State via this service survives reloads, other users, other devices.

### The channel back to you: `@ToAssistant`

Buttons wire a click to operations via an **action prop** (the syntax is `Button("Ask", @ToAssistant("Tell me more"))` — one bare @step as the action argument, or `Action([@step, @step])` for several). `@ToAssistant(message, context?)` turns the press into a chat message on the page, and you (the page's agent) reply, e.g. with a new `SetPageApp`. **A button with no action automatically sends its label** as the chat message (equivalent to `@ToAssistant(label)`) — that's the simplest pattern. Render→chat→reply→hot-swap closes the loop without any bespoke shim.

### The full loop (canonical example)

User: "make me a pomodoro tracker with a reset button that remembers sessions."

1. Decide placement (see above) — likely a new page `pomodoro` + link.
2. Write the program:

```
$completed = 0
root = Card("Pomodoro", Stack([
  Text("sessions: " + $completed),
  Button("session done", @ToAssistant("increment completed sessions")),
]))
```

3. `SetPageApp(page="pomodoro", source=…)` → the page renders the app above any prose; state hydrates from `GetPageAppState`; the button's `@ToAssistant` lands a chat message on the page and you react (e.g. `MergePageAppState` with `{"$completed": 1}`, then a new `SetPageApp`).
4. User: "add a weekly chart" → you read the program (`GetPageApp`), compose the updated program text (positional args!), `SetPageApp` with the hash → `WatchPageApp` hot-swaps the renderer **without a page reload**.
5. "What's saved?" → `GetPageAppState`. "Seed 3 sessions" → `MergePageAppState`. "Turn it back into notes" → `ClearPageApp` (removes only the fence + stamps; prose and history are untouched).

### Runtime contract (the things you can't discover except by breaking them)

- **Single write door**: only `SetPageApp` writes the program. The `/edit` markdown editor also works for humans — the fence is visible in the body, and the same validation+guard funnel applies there. The frontmatter editor dialog is disabled on page app pages (its save would race the page app services).
- **Composition model**: the app renders **above** the prose; the prose is never hidden and never duplicated. Clear prose only for a deliberate app-standalone page (`confirm_replace_content: true`).
- **Styling**: comes from the wiki component library — all components carry a full
  responsive design system automatically (theme vars, dark mode, mobile breakpoints).
  You cannot add per-page-app CSS in this mode.
  **Responsive rules that come free**: `Flex` and horizontal `Stack` both stay
  horizontal on phones and wrap items only when they overflow the container width
  (so compact mobile rows like `[Text(name), Badge("Tag")]` or
  `[Button("Shop"), Button("Restocked")]` stay side-by-side instead of burning
  vertical space); `Grid` and `ActionBar` collapse to a single column below 520px;
  `Table` scrolls horizontally inside the card rather than overflowing the page;
  `Card` caps at 720px and centers on wide screens; buttons/inputs use the theme's
  action colors. **Design guidance**: prefer one outer `Card` per app; use `Stack`
  (vertical) for form-like flows, `Flex` for compact horizontal rows, wrapping badge
  groups, or centered controls, and `ActionBar` for card/step footers; use `Chart`
  for any numeric comparison (labels+values arrays) and `Table` for tabular data —
  both are styled automatically; keep text in `Text`, never embed raw formatting.
  Control emphasis with button `variant`s (`primary`/`secondary`/`ghost`/`danger`)
  and text size with `Text` `variant`s (`title`/`body`/`caption`); keep spacing on
  the 4pt grid with `Stack`/`Flex` gap tokens `sm`/`md`/`lg`/`xl`.
- **No external resources**: programs must be self-contained; external CDN fetches are not loadable from the page app runtime. Media/images go through the wiki's existing upload surface if genuinely needed.
- **History**: every program write snapshots the page (ADR-0016). "Revert to an hour ago" = the page-history tooling; there is no separate page app history.

### Tool availability inside apps (the allowlist)

Apps can call only these tools from the rendered program — **fully-qualified ids, camelCase args** (short bare names like `GetPageApp`, `PatchFrontmatter`, `AddItem`, or `ListPagesByFrontmatter` also resolve, but write the qualified form):

- **All `PageAppStateService` methods**: `api_v1_PageAppStateService_GetPageAppState`, `MergePageAppState`, `DeletePageAppState` — **pinned to the app's own page**; updates sync live across open tabs and devices via `WatchPageApp` (`STATE_CHANGED`).
- **Self-page frontmatter CRUD**: `api_v1_Frontmatter_MergeFrontmatter`, `api_v1_Frontmatter_PatchFrontmatter` — **pinned to the app's own page** (any `page` argument is ignored) and guarded by reserved-namespace rules (`wiki.*`, `agent.*`, `maps.*`, `surveys.*`, `identifier` rejected). `PatchFrontmatter` supports atomic `value`, `merge`, `append`, `remove`, `increment` (with optional `min`/`max` clamps), `upsert`, batch `patches`, and optional `expectedVersionHash` OCC.
- **Self-page checklist item mutations**: `api_v1_ChecklistService_AddItem`, `UpdateItem`, `ToggleItem`, `DeleteItem`, `ReorderItem` — **pinned to the app's own page** with full wiki attribution, tombstones, and CalDAV `sync_token` advancement.
- **Self-page survey submission**: `api_v1_SurveyService_SubmitResponse` — **pinned to the app's own page**.
- **Self-page map marker mutations**: `api_v1_MapService_AddMarker`, `UpdateMarker`, `MoveMarker`, `DeleteMarker` — **pinned to the app's own page** (accepts either nested `marker`/`position` or flat `{ label, lat, lon, color }`).
- **Read-only discovery & multi-page queries**: `api_v1_PageAppService_GetPageApp`, `api_v1_PageHistoryService_ListPageVersions`, `api_v1_SearchService_SearchContent` (with optional include/exclude/return frontmatter filters), `api_v1_SearchService_ListPagesByFrontmatter`, `api_v1_PageManagementService_ReadPageOutline`, `api_v1_PageManagementService_ReadPageSection`, `api_v1_Frontmatter_GetFrontmatter`, `api_v1_MapService_ListMapElements`, `api_v1_MapService_GetMap`, `api_v1_ChecklistService_ListItems`, `api_v1_ChecklistService_GetChecklists`, `api_v1_SurveyService_GetSurvey`, `api_v1_SurveyService_ListResponses`, `api_v1_InventoryManagementService_ListContainerContents`, `api_v1_InventoryManagementService_FindItemLocation`.

Everything else — cross-page mutations, `ReplaceFrontmatter`, `RemoveKeyAtPath`, `DeletePage`, `UpdatePageContent`, `SetPageApp`, `ClearPageApp`, `RenameChecklist`, `DeleteItems`, `UpsertSurvey`, `RemoveField`, `DeleteResponse`, `DeleteMap`, `ReplaceMarkers`, `CreateInventoryItem`, `MoveInventoryItem`, and streaming RPCs — is **excluded**: a program literally cannot mutate another page or reserved data; a non-allowlisted call fails with `tool-not-found` and the rest of the program still renders.

#### Live `Query(...)` and `$state` auto-refresh (no manual Refresh button needed)

Active `Query(...)` bindings in top-level apps (including `/<page>/bare`) and inline `openui` widgets **automatically invalidate and re-fetch in place** whenever underlying data mutates:

- **Per-page queries** (`GetFrontmatter`, `ListItems`, `GetChecklists`, `GetSurvey`, `ListResponses`, `GetMap`, `ListMapElements`, `ReadPageOutline`, `ReadPageSection`, `ListContainerContents`) watch their referenced page via a shared `WatchPageApp` stream.
- **Multi-page index queries** (`ListPagesByFrontmatter`, `SearchContent`, `FindItemLocation`) watch site-wide authorized page data changes via a shared `WatchSiteChanges` stream (debounced at 300ms; `wiki.page_app_state` writes never trigger spurious refetches).
- **Live `$state` sync**: `MergePageAppState` and `DeletePageAppState` push `STATE_CHANGED` over the existing `WatchPageApp` stream so `$variables` update live across open tabs and devices without reload.

You do **not** need a manual Refresh button, though `@Run(queryName)` still works for explicit refetches:

```
$search = ""
fm = Query("api_v1_Frontmatter_GetFrontmatter", {})
items = @Search(fm.frontmatter.pantry.items, $search, ["name", "category"])
rows = @Each(items, "item", Flex([
  Text(item.name + " (" + item.qty + ")"),
  Select("Status", item.status, @Call("api_v1_Frontmatter_PatchFrontmatter", {
    path: "pantry.items",
    match: { name: item.name },
    merge: { status: $value },
  }), ["in_stock", "low", "out"]),
  Button("+1", @Call("api_v1_Frontmatter_PatchFrontmatter", {
    path: "pantry.items",
    match: { name: item.name },
    field: "qty",
    increment: 1,
  }), "secondary"),
  Button("−1", @Call("api_v1_Frontmatter_PatchFrontmatter", {
    path: "pantry.items",
    match: { name: item.name },
    field: "qty",
    increment: -1,
    min: 0,
  }), "secondary"),
], "sm", "center", "between"))
root = Card("Pantry", Stack([
  Input("Filter items", $search, @Set($search, $value)),
  Stack(rows, "vertical", "sm"),
], "vertical", "sm"))
```

You can also compose `@Call(...)` with `@ToAssistant(...)` in `Action([@Call(...), @ToAssistant(...)])` when you want the assistant informed after a deterministic write succeeds, or declare `Mutation("api_v1_Frontmatter_PatchFrontmatter", { ... })` + `@Run(mutationRef)` when you want reactive `mut.status` / `mut.error` bindings.

If an app needs a cross-page or destructive action, the channel is the conversation (`@ToAssistant`), where confirmation and permissions live — not the program.

### Common patterns (all parse-verified — copy and adapt)

**Counter with reset** — pure client-side state. Every `@Set` writes the live store snapshot to `PageAppStateService` automatically (CAS'd, conflict-safe), so the count survives reloads and other devices. **No agent round-trip is needed for simple state.**

```
$count = 0
root = Card("Count", Stack([
  Text("count: " + $count),
  Button("add", @Set($count, $count + 1)),
  Button("reset", @Reset($count)),
]))
```

**Text input bound to state** — an `Input` bound to a `$variable` hydrates from state and re-renders the app live. Inside an `onChange` step the typed value is referenced as **`$value`** (the control fires `@change` — commit/blur, not every keystroke):

```
$name = ""
root = Card("Greeter", Stack([
  Input("your name", $name, @Set($name, $value)),
  Text("hi " + $name),
]))
```

**API/data lookup** — a `Query(...)` assignment calls a read-only tool at render time and **auto-refreshes live** whenever the referenced page mutates (`@Run(queryName)` remains available if you also want an explicit button):

```
rows = Query("api_v1_ChecklistService_ListItems", { listName: "todo" })
root = Card("Todo", Table(["text"], rows.items))
```

**Editing wiki data (self-page mutations vs cross-page agent handoff)** — a program can mutate its own page app state (`@Set`/`@Reset` -> `PageAppStateService`), its own page's non-reserved frontmatter (`PatchFrontmatter` / `MergeFrontmatter`), and its own page's checklist items (`AddItem`, `UpdateItem`, `ToggleItem`, `DeleteItem`, `ReorderItem`), survey responses (`SubmitResponse`), and map markers (`AddMarker`, `UpdateMarker`, `MoveMarker`, `DeleteMarker`) — all unconditionally pinned to the host page:

- `@Set`/`@Reset` on `$variables` → host auto-flushes the state store silently (fast, no agent involved) and pushes live updates to other open tabs/devices via `STATE_CHANGED`.
- `@Call("api_v1_Frontmatter_PatchFrontmatter", { path: "pantry.items", match: { name: "Milk" }, merge: { status: "out" } })` (and `append`, `remove`, `increment`+`min`/`max`, `upsert`, or Checklist/Survey/Map self-page tools) → deterministic ~50 ms self-page write, automatically refreshing active `Query(...)` bindings across top-level, `/bare`, and inline widgets.
- Anything touching **other pages, prose, or destructive/admin operations** is excluded on purpose. Use `@ToAssistant` to hand the request to the agent, which has confirmed/attributed mutation tools:

```
$note = ""
root = Card("Notes", Stack([
  Text("current: " + $note),
  Input("new value", $note, @Set($note, $value)),
  Button("save elsewhere", @ToAssistant("update the note to: " + $note)),
]))
```

**Voice input (MicButton)** — transcribe speech and send it to the agent (hold-mode; tap-mode replaces `"hold"` with `"tap"`). Use `{{transcript}}` in the template to give the agent context:

```
mic = MicButton("Dictate note", "Append training note: {{transcript}}", "hold")
root = Card("Voice notes", mic)
```

With `@Beep()` audio confirmation and an extra action after transcription:

```
mic = MicButton("Record", "Log: {{transcript}}", "hold", false, @Beep())
root = Card("Voice log", mic)
```

**Component request when nothing fits** — if the app you're writing genuinely needs a component `wiki-core@10` doesn't have, don't degrade it into a confusing `Stack`-of-buttons. Tell the user what's missing, ship the best app you can **without** it, then **open a feature-request issue on this project** so the component eventually gets built: `Button("request a pipedream component", @OpenUrl("https://github.com/brendanjerwin/simple_wiki/issues"))` renders the one-tap link for the user; you create the issue text in the same turn. (`wiki-core@10` includes `Flex`, `Grid`/`Span`, `Divider`, `SectionHeader`, `ActionBar`, `Stat`, `Sparkline`, `StreakCalendar`, `Callout`, `KeyValue`, `EmptyState`, `Avatar`, `Badge`, `Icon`, `Skeleton`, `List`, `Image`, Card `variant`s, `Tooltip`, `Tabs`, `Accordion`, `Switch`, `Checkbox`, `Radio`, `Select`, `SegmentedControl`, `Rating`, `Stepper`, `ChipSelect`, `Slider`, `NumberInput`, `Textarea`, `DatePicker`, `Stopwatch`, `IntervalTimer`, `WikiLink`, `CopyButton`, `Dialog`, `Toast`, `Drawer`, `MicButton`, functions `@Pluck`, `@Search`, `@Unique`, `@GroupBy`, `@Find`, `@Slice`, `@Join`, `@Concat`, `@Includes`, `@Today`, `@Now`, `@Lower`, `@Upper`, `@Trim`, and actions `@Beep`, `@Speak`, `@Copy`, `@Notify`, `@Navigate`, `@Call`.)

## See Also

- [[help]] — full help index
- [[help-templating]] — page macros (checklist/map/survey templates) — often the right tool *instead of* a page app
- [[help-page-history]] — restore/revert semantics the page app inherits