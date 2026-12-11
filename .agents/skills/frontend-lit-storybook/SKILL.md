---
name: frontend-lit-storybook
description: >-
  Frontend TypeScript layout under static/js/, Lit web component decorator
  conventions, scalar variable unit naming, and Storybook story standards. Use
  when creating or editing frontend code (`static/js/**`), Lit web components,
  or Storybook stories (`*.stories.ts`). Do not use for unit or E2E test rules
  (use `testing-conventions`).
---

# Frontend, Lit Web Components, and Storybook

## Frontend Directory & Tooling Conventions

- All frontend code, tests, and configs (`web-test-runner.config.mjs`, `.eslintrc.js`, `tsconfig.json`, `static/js/package.json`) live under `static/js/`, managed via unified Bun workspaces (root `package.json` + `bun.lock` + `nx.json`).
- Organize modules in subdirectories under `static/js/` (e.g., `web-components/`, `services/`, `utils/`, `openui-lang/`).
- Use **Bun** as the package manager and `bun build` for bundling, invoked through Devbox scripts — prefer Nx affected scripts during iteration (`devbox run affected:test`, `devbox run affected:lint`, `devbox run affected:typecheck`) and use `devbox run storybook` / `devbox run storybook:build` for Storybook.
- Place unit tests alongside production files using the `.test.ts` suffix (e.g., `wiki-search.ts` -> `wiki-search.test.ts`).
- **Scalar variable units:** Always include units in scalar variable names when meaningful — e.g., `timeoutMs`, `delaySeconds`, `heightPx` instead of `timeout`, `delay`, `height`.
- **Strict TypeScript:** ESLint enforces `@typescript-eslint/no-explicit-any` and custom rule `no-string-error-on-litelement` (use `AugmentedError | null` + `<error-display>` — see `error-handling`).

## Web Components with Lit

All web components use **Lit** (<https://lit.dev/>) with TypeScript decorators (enforced by opengrep `ts.no-static-properties-in-lit` — never use `static properties = { ... }`):

```typescript
import { LitElement } from "lit";
import { property, state } from "lit/decorators.js";

export class MyComponent extends LitElement {
  @property({ type: String })
  declare title: string;

  @property({ type: Boolean, reflect: true })
  declare open: boolean;

  @property({ attribute: false })
  declare complexData: ComplexType;

  @state()
  declare loading: boolean;

  @state()
  declare error: AugmentedError | null;

  constructor() {
    super();
    this.title = "";
    this.open = false;
    this.complexData = defaultData;
    this.loading = false;
    this.error = null;
  }
}
```

Key rules:

- Use `@property()` for public reactive properties and `@state()` for internal reactive state.
- Always use the `declare` keyword on decorated properties.
- Initialize every property with a default in `constructor()`.
- Use `reflect: true` when attribute reflection is needed, and `attribute: false` for non-primitive objects.

## Storybook Standards

Storybook is for **visual component exploration and manual interaction testing** (automated functional verification belongs in unit tests).

### Commands

- Runs automatically under `devbox services up` / `devbox services start`.
- Standalone dev server: `devbox run storybook`
- Static production build: `devbox run storybook:build`

### Story Creation Rules

- **Always render the actual component:** Never hand-craft fake HTML/CSS divs that imitate the component:

  ```typescript
  // Bad: fake HTML simulating a dialog
  render: () => html`<div class="fake-dialog"><h2>Fake Title</h2></div>`

  // Good: real component driven via properties
  render: (args) => html`<my-dialog-component .open=${args.open} .loading=${true}></my-dialog-component>`
  ```

- **Mock data, not components:** Populate real components with mock arrays, objects, or strings via properties.
- **Drive internal states directly:** Set loading, error, empty, and success properties directly on the component to showcase every major visual state without needing a live backend.
- **Organization:** Group stories hierarchically via `title`, use descriptive story names, and expose interactive controls via `argTypes`.

### Interactive Testing & Event Logging Stories

Create dedicated interactive stories (`InteractiveFormTesting`, `KeyboardShortcuts`, `ErrorRecovery`) that bind Storybook action loggers and document testing steps:

```typescript
export const InteractiveExample: Story = {
  render: (args) => html`
    <my-component
      .open=${args.open}
      @event=${action("event-triggered")}
    ></my-component>
  `,
  parameters: {
    docs: {
      description: {
        story:
          "Test component interactions and verify the event payload. Open the browser developer tools console to see the action logs.",
      },
    },
  },
};
```

- Bind `@event=${action("event-name")}` to all relevant component events and document expected payloads.
- Add `parameters.docs.description.story` with clear manual instructions and always remind the reader: *"Open the browser developer tools console to see the action logs."*
