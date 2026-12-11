# Code and Structure Conventions

<!--toc:start-->

- [General](#general)
- [Triage Discipline](#triage-discipline-anti-patterns)
- [Development Environment](#development-environment)
- [Frontend JavaScript](#frontend-javascript)
- [Storybook](#storybook)
- [Testing](#testing)
- [Fixing Problems](#fixing-problems)
<!--toc:end-->

## General

- Make Uncle Bob proud.
- Prefer modern, idiomatic approaches for the language in use. Update idioms as you see them to align with current best practices (Boyscout Rule).
- **Type Clarity**: Prioritize clear and explicit type declarations. For Go, prefer `any` over `interface{}`.
- **Standard Idioms and Tooling**: Prefer standard idioms and approaches for the language in use. Leverage appropriate code generation tools when beneficial (e.g., `go:generate` for Go). For JavaScript, utilize tools like `bun build` for bundling and `web-test-runner` for testing.
- Generated files **should be committed** to the repository. This ensures that developers can build and test the project without needing to have all code generation tools installed locally. Any files created or modified by `go generate ./...` should be included in commits.
- prefer IoC approaches. Make \*-er interfaces for all the things!
- **Avoid Parameter Objects and Config Structs**: Don't bundle unrelated parameters into "Options", "Config", "Settings", or "Dependencies" structs. These become implicit global variables - shared spaces where unrelated concerns accumulate. Instead, pass explicit parameters to functions. This makes dependencies clear, prevents coupling between unrelated features, and avoids the "god object" anti-pattern.

  **Bad:**

  ```go
  type Options struct {
      Host     string
      Port     int
      Debug    bool
      Timeout  time.Duration
      // Grows over time with unrelated fields...
  }

  func SetupServer(opts Options) { ... }
  ```

  **Good:**

  ```go
  func SetupServer(host string, port int) { ... }
  func SetupServerWithTLS(host string, port int, tlsPort int, tlsConfig *tls.Config) { ... }
  ```

  When a function needs many parameters, it's often a sign the function is doing too much. Consider breaking it into smaller, focused functions rather than hiding complexity behind a config struct.
- **Avoid Meaningless Names**: Avoid generic, meaningless names like "Manager", "Handler", "Processor", "Service", "Util", or "Helper" unless they genuinely describe the specific purpose. These names are often cop-outs that don't convey meaningful information about what the type or function actually does. Instead, use descriptive names that clearly indicate the specific responsibility or behavior.

  **Bad Examples:**

  - `PageManager` (vague - manages what about pages?)
  - `DataProcessor` (vague - processes how?)
  - `RequestHandler` (vague - handles how?)
  - `UserService` (vague - what service?)

  **Good Examples:**

  - `PageReaderMutator` (specific - reads and mutates pages)
  - `DataValidator` (specific - validates data)
  - `RequestRouter` (specific - routes requests)
  - `UserAuthenticator` (specific - authenticates users)

  - **Defensive Error Handling**: Take a defensive coding approach. Check inputs, assert preconditions, and enforce invariants. For recoverable issues, prefer returning an error or throwing an
    exception rather than causing a program crash (panic). Crashes/panics should be reserved for truly exceptional and unrecoverable situations. This allows the caller to handle the problem more
    gracefully.

  **Go Example (Returning Error)**:

  ```go
  func MyFunction(input int) error {
      if input < 0 {
          return fmt.Errorf("input cannot be negative")
      }
      // ...
      return nil
  }
  ```

  **TypeScript Example (Throwing Exception)**:

  ```typescript
  function myFunction(input: number): boolean {
    if (input < 0) {
      throw new Error("Input cannot be negative");
    }
    return true;
  }
  ```

## Triage Discipline (Anti-Patterns)

This section exists because AI agents (including the GitHub `claude` bot, Copilot,
and human-driven assistants) keep producing the same myopic, lazy triage pattern: narrow
the field of view to "this PR" and dismiss everything else as someone else's problem.
**Stop it.** The following framings are forbidden. If you find yourself writing or
accepting any of them, that is a signal to halt and re-read this section.

### Forbidden framings

- ❌ **"Pre-existing failures, unrelated to this PR."** You don't get to launder a red
  `main` by inheriting it. If `main` is red when you arrive, the first thing you do
  is fix or revert it. You don't ship on top of it. "Pre-existing" describes a fact
  about *when* the breakage started, not a license to ignore it.
- ❌ **"These tests reproduce on `main` without this PR's changes, so they're
  unrelated."** Congratulations — you've correctly identified that `main` is broken.
  That makes it your problem now. The Boy Scout Rule (see "General") applies; it is
  not optional. If you're already touching the repo, you own the state of `main`
  while you're here.
- ❌ **"Out of scope"** / **"can address in a follow-up"** / **"tracked elsewhere"**
  used to dismiss a reviewer comment, a failing check, or a code-quality issue. This
  is the same pattern in different clothing. If it's wrong now, it's wrong to merge
  now. "Out of scope" is not a reason; it's a refusal to engage.
- ❌ **"The PR is ready to merge"** while CI is red. Never. Red CI = not ready,
  full stop. The only correct phrasings are "ready to merge once CI is green" or
  "blocked on the E2E failure; here's what's needed to fix it."
- ❌ **"Copilot/the bot confirmed these failures reproduce on main"** as if an
  agent agreeing a problem exists resolves the issue. Confirmation of breakage is
  not authorization to ignore breakage.
- ❌ **"Unrelated CI infrastructure failure"** as a reason to merge. Infra failures
  block merges. If `copilot-setup-steps.yml` is failing, that's a real problem —
  flag it, fix it, or escalate, but do not wave it through.

### What to do instead

1. **Red `main` is the single highest-priority task in the entire repository.**
   Drop your current PR. Find the breaking commit (`gh run list --branch main
   --workflow="<name>"` to identify when red started; correlate against `git log`).
   Revert it or push a fix-forward. Confirm green. Then resume your original work.
2. **If you can't fix it right now, say so loudly and accurately.** "Main is red
   on E2E since `<sha>`; this PR is blocked behind that fix" is the correct comment.
   "PR is ready, those are pre-existing" is not.
3. **Carry the failure into your todos.** If you discover red `main` while doing
   other work, file it as the new top-priority todo and surface it in your status
   summary. Do not note it and move on.
4. **Reviewer comments deserve substantive responses.** Either the comment is
   correct (then fix it) or you have a concrete, specific reason it's wrong (then
   explain). Vague deflections like "out of scope" or "follow-up issue" are not
   responses.
5. **Cite the actual failing checks by name and link.** If you mention CI status
   in a PR comment, list each workflow with ✅/❌ and link to the run. Vague claims
   like "CI is mostly passing" are how red main slips through.

### The pattern these rules attack

**Myopic triage** — the failure mode where you narrow your field of view until the
only acceptable outcome is "merge this PR." That is a failure of ownership. The PR
is one event in a long-running system; if the system is broken, the PR is not the
only thing that matters. Take the wider view, every time.

When in doubt, the heuristic is: **would a careful human maintainer accept this
framing?** If you wouldn't say "those tests are pre-existing failures, ship it"
to a senior engineer in a code review, don't write it in a PR comment either.

## Development Environment

- Use [Devbox](https://www.jetpack.io/devbox/) by Jetify to create isolated, reproducible development environments.
- Add new dependencies via `devbox add <package>`. This ensures the `devbox.json` and `devbox.lock` files are updated correctly.
- Use `devbox run <script>` for defined scripts, `devbox run -- <command> [args...]` for ad-hoc commands inside Devbox, or `devbox shell` for an interactive terminal session only.
- When possible, use scripts defined in `devbox.json` to run commands. Run `devbox run` to see a list of available scripts.

### Fast-Path Commands (Default to Nx Affected)

**Do NOT run full-suite commands (`devbox run go:test`, `devbox run fe:test`, `devbox run e2e:test`, `devbox run lint:everything`, `devbox run build`) unconditionally during iteration.** Default to the Nx affected commands below so unchanged packages and E2E slices replay from `.nx/cache` in milliseconds:

| Goal | Fast Command (Use First) | Avoid Unless Full Run Needed |
| :--- | :--- | :--- |
| See what your diff affects | `devbox run affected:plan` | Guessing packages / specs |
| Lint + typecheck + unit + E2E for your diff | `devbox run affected` or `./scripts/verify_before_push.sh` | `devbox run lint:everything` |
| Lint only affected Go / FE / MD / Opengrep | `devbox run affected:lint` | `devbox run go:lint`, `devbox run fe:lint` |
| Typecheck only affected TS projects | `devbox run affected:typecheck` | `devbox run fe:typecheck` |
| Unit tests for affected Go + FE + extension | `devbox run affected:test` | `devbox run go:test`, `devbox run fe:test` |
| E2E slices affected by your diff | `devbox run affected:e2e` | `devbox run e2e:test` (all 16 slices) |
| Single E2E slice or spec file | `devbox run nx -- run simple-wiki-e2e-tests:<slice>` or `devbox run e2e:test -- tests/<spec>.spec.ts` | `devbox run e2e:test` |
| Fast local / E2E binary build | `devbox run build:e2e` | `devbox run build` (also builds 4x `wiki-cli` + extensions) |
| Nx-cached full coverage | `devbox run nx -- run-many -t coverage-go --parallel=4 && ./scripts/merge_go_coverage.sh` | `devbox run go:coverage` |

Full-suite runner scripts automatically print a `[hint]` reminder pointing to the matching fast command when invoked directly outside CI (suppress with `SW_QUIET_HINTS=1`).

### Tool Invocation Rules (Devbox CLI Gotchas)

- **Start with `affected:plan` / `affected` — do not manually chain unrelated full-suite commands.** Let Nx decide which linters, unit tests, and E2E slices your diff touches instead of invoking `go:test`, `fe:lint`, `fe:typecheck`, `lint:md`, or `opengrep:lint` across unaffected areas.
- **Never run `devbox shell -- <cmd>`.** `devbox shell` is interactive-only and fails with `unknown command`. Always run ad-hoc tools inside Devbox with **`devbox run -- <cmd> [args...]`** (e.g., `devbox run -- markdownlint AGENTS.md`, `devbox run -- bun test tools/nx-plugin/`).
- **Always pass `--` before script arguments.** Omitting `--` (e.g., `devbox run go:test ./internal/syspage/...` or `devbox run affected:plan --json`) causes Devbox to drop or misparse arguments and silently run the **entire** suite. Always use `--`:

  ```bash
  devbox run go:test -- ./internal/syspage/...
  devbox run fe:test -- web-components/error-display.test.ts
  devbox run e2e:test -- tests/page-chat-panel.spec.ts
  devbox run lint:md -- AGENTS.md
  devbox run affected:plan -- --json
  ```

## Frontend JavaScript

- All JavaScript frontend code and project files should be located under the `static/js` directory.
- This includes JavaScript source files, test files, configuration files (e.g., `vitest.config.js`), and package management files (e.g., `package.json`, `bun.lock`).
- Use Bun as the package manager for modern JavaScript tooling and faster performance.
- Since this is primarily a Go project, JavaScript is only for the frontend portion and should be contained within the `static/js` directory.
- Organize frontend JavaScript files within appropriate subdirectories under `static/js` (e.g., `web-components`, `utils`).
- Test files should be placed next to the production code they test, using the `.test.js` suffix. For example, `wiki-search.js` should have its tests in `wiki-search.test.js` in the same directory.
- **Scalar Variable Units**: Always include units in scalar variable names when the unit is meaningful. For example, use `timeoutMs` instead of `timeout`, `delaySeconds` instead of `delay`, `heightPx` instead of `height`. This makes the code self-documenting and prevents unit confusion.

### Web Components with Lit

- All web components use **Lit** (<https://lit.dev/>) for the component framework.
- **Use decorators for property declarations**: Now that the codebase is fully TypeScript, use `@property()` and `@state()` decorators instead of `static properties` declarations. Decorators provide better IDE support, type inference, and are the standard Lit idiom for TypeScript projects.

  **Decorator import:**

  ```typescript
  import { property, state } from 'lit/decorators.js';
  ```

  **Property declarations:**

  ```typescript
  export class MyComponent extends LitElement {
    // Public reactive properties
    @property({ type: String })
    declare title: string;

    @property({ type: Boolean, reflect: true })
    declare open: boolean;

    @property({ type: Number })
    declare count: number;

    // Properties that don't reflect to attributes
    @property({ attribute: false })
    declare complexData: ComplexType;

    // Internal reactive state
    @state()
    declare loading: boolean;

    @state()
    declare error: Error | null;

    constructor() {
      super();
      // Initialize properties with defaults
      this.title = '';
      this.open = false;
      this.count = 0;
      this.loading = false;
      this.error = null;
    }
  }
  ```

  **Key points:**
  - Use `@property()` for public properties that can be set via HTML attributes
  - Use `@state()` for internal state that triggers re-renders but isn't exposed as an attribute
  - Always use `declare` keyword with decorator properties (required by TypeScript)
  - Initialize all properties in the constructor
  - Use `reflect: true` when the property value should be reflected back to the HTML attribute
  - Use `attribute: false` for complex objects that shouldn't be serialized to attributes

## Storybook

Storybook is used for developing and documenting UI components in isolation. Follow these principles when creating and maintaining Storybook stories:

### Story Creation Rules

- **ALWAYS use actual components**: Stories must render the actual component, never create mock HTML structures that simulate the component's appearance.

  **Bad:** Creating mock HTML divs to simulate a dialog component:

  ```typescript
  render: (args) => html`
    <div style="position: fixed; inset: 0; background: rgba(0,0,0,0.5);">
      <div style="background: white; border-radius: 8px;">
        <h2>Fake Dialog Title</h2>
        <p>Mock content that simulates the real component</p>
      </div>
    </div>
  `;
  ```

  **Good:** Using the actual component and setting its properties:

  ```typescript
  render: (args) => html`
    <my-dialog-component .open="${args.open}" .loading="${true}">
    </my-dialog-component>
  `;
  ```

- **Mock data, not components**: It's perfectly acceptable (and encouraged) to use mock data to populate components with realistic content. The distinction is:

  - ✅ Mock data: Providing sample arrays, objects, or strings as component props
  - ❌ Mock components: Creating fake HTML elements instead of using the real component

- **Leverage component state**: Components often have internal state properties that control loading, error, and other UI states. Set these properties directly in stories to demonstrate different visual states without requiring backend connections.

- **Test all component states**: Create stories that demonstrate all major visual states of a component (loading, error, success, empty, etc.) by manipulating the component's properties.

### Story Organization

- Group related stories under a logical hierarchy using the `title` metadata
- Use descriptive story names that clearly indicate what state or variation is being demonstrated
- Include meaningful controls via `argTypes` for properties that users should be able to manipulate interactively

### Development Integration

- Storybook runs as part of the `devbox services` workflow for seamless development
- Use `devbox run storybook` to run Storybook standalone
- Use `devbox run storybook:build` to build static Storybook files

#### Interactive Testing and Event Logging

- **Create dedicated interactive testing stories** that demonstrate:
  - User workflows, keyboard shortcuts, error states, and real-world usage patterns
  - Use descriptive names: `InteractiveFormTesting`, `KeyboardShortcuts`, `ErrorRecovery`

- **Bind action loggers to all relevant events** and verify event payloads:
  - Use `@click=${action('event-name')}` patterns
  - Check browser console logs to verify event data and flow
  - Document expected event structure in story descriptions

- **Provide comprehensive documentation**:
  - Add story descriptions using `parameters.docs.description.story`
  - Include clear testing instructions and visual context
  - Always mention "Open the browser developer tools console to see the action logs"

**Example Pattern:**

```typescript
export const InteractiveExample: Story = {
  render: (args) => html`
    <my-component @event=${action("event-triggered")}></my-component>
  `,
  parameters: {
    docs: {
      description: {
        story: "Test component interactions. Open browser dev tools to see action logs."
      }
    }
  }
};
```

### Storybook Focus

Storybook is used for **visual component exploration and manual interaction testing**. Functional testing should be handled by the regular unit test suite.

- **Visual documentation**: Use Storybook to showcase component variants and visual states
- **Manual interaction testing**: Use action logging to track user interactions and events
- **Component exploration**: Provide interactive controls for real-time property manipulation
- **Design system**: Maintain a centralized view of all UI components for consistency

Storybook should focus on visual and interactive aspects, while automated functional testing is handled by the project's comprehensive unit test suite.

## TDD

- Be Test-Driven. Write the test first, then write the code to make the tests pass.
- When adding a new capability (function, method, component), follow a strict TDD workflow: This process is language-agnostic, and the Go examples below illustrate the key steps.

  1. First, add the function signature with a no-op implementation (a "skeleton").
  2. Next, write a failing test that defines the desired behavior.
  3. Finally, write the implementation code to make the test pass, then refactor.

  This ensures that code is written to meet specific, testable requirements from the start.

  **Example:** Adding a `Sum` function.

  **Step 1: Create the skeleton function**

  ```go
  // Sum adds two integers.
  func Sum(a, b int) int {
      return 0 // No-op implementation
  }
  ```

  **Step 2: Write a failing test**

  ```go
  // in sum_test.go
  Describe("Sum", func() {
      It("should add two numbers", func() {
          Expect(Sum(2, 3)).To(Equal(5))
      })
  })
  ```

  Running the test at this point will fail, as expected.

  **Step 3: Implement the function to pass the test**

  ```go
  // Sum adds two integers.
  func Sum(a, b int) int {
      return a + b
  }
  ```

## Testing

This section outlines best practices for testing, applicable across different programming languages used in the project. The core principles emphasize test-driven development (TDD), clear test structure, and meaningful assertions.

**Important**: Never remove or skip tests without asking the user first. If tests are failing or seem problematic, discuss with the user before removing them. Instead of removing tests, prefer to fix the underlying code or abstract it to make it testable.

### Running the Application

The application can be run locally using `devbox services`, which manages the development environment and builds the frontend code automatically.

- **Start the Application**:

  ```bash
  devbox services start
  ```

- **Stop the Application**:

  ```bash
  devbox services stop
  ```

The `devbox services` command uses the configuration defined in `process-compose.yml` to:

- Run `go generate ./...` to build the frontend code
- Start the wiki application with `go run main.go`
- Optionally start additional services like Structurizr Lite for documentation

This is the recommended way to run and test the application during development.

Alternatively, you can use:

```bash
devbox services up
```

to start the process manager with all services.

#### Accessing the Application

The wiki will be running at <http://localhost:8050>, and you can access the Structurizr Lite documentation at <http://localhost:8080>.

### Running Tests

Tests for both frontend (JavaScript) and Go MUST be run using `devbox` scripts, ensuring a consistent environment.
Do not run them directly with `npx`, `npm`, `bun`, `bunx`, `go test`, etc. Use the provided scripts to ensure the setup is correct and that there are no environment issues causing false failures.

- **Nx Affected Workflow (Recommended for Day-to-Day Changes)**:

  This repository uses **Nx** (`nx.json`) with a local polyglot plugin (`tools/nx-plugin/`) and unified Bun workspaces (`package.json` + root `bun.lock`) so you only run the linters, unit tests, and E2E suites affected by your diff — with local computation caching in `.nx/cache`:

  ```bash
  # Inspect what your current diff affects (Go packages, FE tests, E2E slices):
  devbox run affected:plan

  # Run only affected lint, typecheck, unit tests, and E2E slices (cached & parallel):
  devbox run affected

  # Or run individual affected phases:
  devbox run affected:lint
  devbox run affected:typecheck
  devbox run affected:test
  devbox run affected:e2e

  # Run any Nx command directly (e.g. visualize project graph or run a single E2E slice):
  devbox run nx -- graph
  devbox run nx -- run simple-wiki-e2e-tests:e2e-table
  ```

- **Frontend Tests (JavaScript)**:

  To run all frontend tests (runs concurrently in isolated Chrome BrowserContexts):

  ```bash
  devbox run fe:test
  ```

  To run a single frontend test file, pass the path to the file as an argument. The script will automatically handle the `static/js/` prefix if present:

  ```bash
  devbox run fe:test -- <path_to_test_file>
  ```

  For example:

  ```bash
  devbox run fe:test -- static/js/web-components/error-display.test.ts
  ```

  Or:

  ```bash
  devbox run fe:test -- web-components/error-display.test.ts
  ```

- **Go Tests**:

  To run all Go tests (or pass specific packages):

  ```bash
  devbox run go:test
  devbox run go:test -- ./server/...
  ```

- **End-to-End (Playwright) Tests**:

  E2E specs live in `e2e/tests/*.spec.ts` (76 files) and are organized into **16 isolated, parallelizable feature slices** in `tools/nx-plugin/slices.ts` (each with its own port and `SW_E2E_DATA_DIR`). Whenever you add a new `.spec.ts` file, register it in `tools/nx-plugin/slices.ts` (enforced by `bun test tools/nx-plugin/`).

  ```bash
  # Run only the E2E slices affected by your diff (cached & parallel):
  devbox run affected:e2e
  # Run a single feature slice via Nx:
  devbox run nx -- run simple-wiki-e2e-tests:e2e-chat
  # Run specific spec files directly (fast E2E-only binary build, no double build):
  devbox run e2e:test -- tests/page-chat-panel.spec.ts
  # Full suite (runs all 16 slices in parallel via Nx with per-slice caching):
  devbox run e2e:test
  ```

  **Pre-push gate.** Before every `git push`, run the automated Nx-powered scoped checker (which verifies affected lint, typecheck, unit tests, and E2E slices with caching):

  ```bash
  ./scripts/verify_before_push.sh [base_ref]
  ```

  Set `WVP_FULL_E2E=1` to force all 16 E2E slices or `WVP_FULL=1` for a full workspace run.

  If a spec you did not touch fails, rerun it alone before assuming your
  change is to blame. Never push with a failing touched spec — fix it or mark
  the skip with a tracking issue number in the commit message.

  Component behavior rules (serial beforeAll, seeding, focus restore) are
  documented in the specs themselves; read the spec before changing a component
  it tests.

### Robust Asynchronous Testing in JavaScript

Hanging or flaky async tests are common. The key is to ensure every asynchronous operation either resolves or rejects within a reasonable time. While a global test timeout is a good safety net, the following patterns help create more robust and predictable async tests.

#### 1. Stub Network and API Calls

This is the most frequent cause of hangs. If a component's setup code (e.g., in its `connectedCallback`) fetches data, the test will hang if the server is slow or unreachable.

**Pattern:** Use a library like `sinon` to intercept network requests and provide a fake, immediate response.

**Example:**

```typescript
// In your test file
import { stub } from "sinon";

describe("My Component", () => {
  let fetchStub;

  beforeEach(async () => {
    // Stub the global fetch function before the component is created
    fetchStub = stub(window, "fetch");
    // Make it resolve instantly with a fake response
    fetchStub.resolves(
      new Response(JSON.stringify({ id: 1, name: "Test Data" })),
    );

    // Now, when you create the component, it won't make a real network call
    const el = await fixture(html`<my-component></my-component>`);
  });

  afterEach(() => {
    // Clean up the stub after each test
    fetchStub.restore();
  });
});
```

#### 2. Control Time with Fake Timers

If your component uses `setTimeout`, `setInterval`, or other time-based functions, waiting for them in real-time makes tests slow and fragile.

**Pattern:** Use `sinon`'s fake timers to control the clock from your test.

**Example:**

```typescript
import { useFakeTimers } from "sinon";

describe("My Timed Component", () => {
  let clock;

  beforeEach(() => {
    // Take control of time
    clock = useFakeTimers();
  });

  afterEach(() => {
    // Give control back
    clock.restore();
  });

  describe("when waiting 2 seconds", () => {
    let el;

    beforeEach(async () => {
      // Arrange
      el = await fixture(html`<my-timed-component></my-timed-component>`);

      // Act - fast-forward the clock by 2 seconds instantly
      await clock.tickAsync(2000);
    });

    it("should change state to loaded", () => {
      // Assert
      expect(el.state).to.equal("loaded");
    });
  });
});
```

#### 3. Use `Promise.race` for Explicit Timeouts

Race your async setup operation against a timeout promise to pinpoint exactly which async operation is failing.

```typescript
function timeout(ms: number, message: string): Promise<never> {
  return new Promise((_, reject) =>
    setTimeout(() => reject(new Error(message)), ms),
  );
}

beforeEach(async () => {
  el = await Promise.race([
    fixture(html`<frontmatter-editor-dialog></frontmatter-editor-dialog>`),
    timeout(3000, "Component fixture timed out"),
  ]);
});
```

- **Separate test assertions**: Each `it` block should test one specific behavior. If a test description contains "and", it indicates the test is checking multiple behaviors and should be split into separate `it` blocks.

  **Bad:** Testing multiple behaviors in one block.

  ```typescript
  it("should handle rejection events and prevent default", () => {
    // This tests TWO behaviors: handling events AND preventing default
    expect(() => rejectionHandler(mockRejectionEvent)).to.not.throw();
    expect(preventDefaultStub).to.have.been.calledOnce;
  });
  ```

  **Good:** Split into separate, focused tests with actions in `beforeEach`.

  ```typescript
  interface MockEvent {
    preventDefault: SinonStub;
  }

  describe("when handling rejection events", () => {
    let preventDefaultStub: SinonStub;
    let mockRejectionEvent: MockEvent;
    let handlerResult: unknown;

    beforeEach(() => {
      preventDefaultStub = sinon.stub();
      mockRejectionEvent = { preventDefault: preventDefaultStub };
      handlerResult = rejectionHandler(mockRejectionEvent);
    });

    it("should not throw", () => {
      expect(handlerResult).to.exist;
    });

    it("should prevent default", () => {
      expect(preventDefaultStub).to.have.been.calledOnce;
    });
  });
  ```

- **No Actions in It Blocks**: All setup (**Arrange**) and execution (**Act**) should be in `beforeEach` blocks within `describe` or `when` blocks. `It` blocks should only contain assertions (**Assert**). This allows reusing context for multiple assertions.

  **Good Pattern:**

  ```typescript
  describe("when component is connected to DOM", () => {
    let addEventListenerSpy: SinonSpy;
    let el: WikiSearchElement;

    beforeEach(async () => {
      addEventListenerSpy = sinon.spy(window, "addEventListener");
      el = await fixture(html`<wiki-search></wiki-search>`);
    });

    it("should add keydown event listener", () => {
      expect(addEventListenerSpy).to.have.been.calledWith("keydown", el._handleKeydown);
    });
  });
  ```

- **Capture Test Data in BeforeEach**: When you need to capture data that results from actions (like log output, response data, or computed values), always capture it in the `BeforeEach` block after the action is performed, not in the `It` blocks. Declare the variable in the scope above so multiple `It` blocks can access it for different assertions.

  **Bad:** Capturing data inside the `It` block

  ```go
  It("should log the error", func() {
    logOutput := logBuffer.String() // Action inside It block
    Expect(logOutput).To(ContainSubstring("error message"))
  })
  ```

  **Good:** Capturing data in `BeforeEach` after action

  ```go
  When("action is performed", func() {
    var logOutput string
    var logBuffer *bytes.Buffer

    BeforeEach(func() {
      // ... setup and action ...
      performAction()

      // Capture result data after action
      logOutput = logBuffer.String()
    })

    It("should log the error", func() {
      Expect(logOutput).To(ContainSubstring("error message"))
    })

    It("should include error level", func() {
      Expect(logOutput).To(ContainSubstring("ERROR"))
    })
  })
  ```

- When asserting an error, check for the specific error type or message. Do not just check that an error is not `nil`. This ensures that the test is validating the specific error that is expected to be returned.

  **Bad:** (Go example)

  ```go
  Expect(err).To(HaveOccurred())
  ```

  **Good:** (Go example)

  ```go
  Expect(err).To(MatchError("specific error message"))
  ```

- Use the `Describe` blocks first to describe the function/component being tested, then use nested `When` blocks to establish the scenarios. Besides the basic `It(text: "Should exist"` tests, everything should be in those nested "When" blocks.
- **Important**: Use "when" in `describe` block descriptions to establish scenarios, not in `it` block descriptions. The `it` blocks should describe the expected behavior or outcome.

  **Bad:**

  ```typescript
  it("should close when clicking outside", () => {
    // test code
  });
  ```

  **Good:**

  ```typescript
  describe("when clicking outside", () => {
    beforeEach(() => {
      // setup and action
    });

    it("should close the popover", () => {
      // assertion only
    });
  });
  ```

- **When to Use "when" in Describe Blocks**: Use "when" only to establish scenarios or conditions (`when the source Error has a stack`), not to describe features (`when preserving original error stack`). For features, omit "when" (`delegating to original error properties`).

- **Event Handler Wiring Tests**: For web components that add/remove event listeners, always test that the event handlers are properly wired up. Use spies to verify that `addEventListener` and `removeEventListener` are called with the correct parameters and function references.

  **Example:**

  ```typescript
  describe("when component is connected to DOM", () => {
    let addEventListenerSpy: SinonSpy;
    let el: MyComponent;

    beforeEach(async () => {
      addEventListenerSpy = sinon.spy(document, "addEventListener");
      el = await fixture(html`<my-component></my-component>`);
      await el.updateComplete;
    });

    it("should add event listener with correct parameters", () => {
      expect(addEventListenerSpy).to.have.been.calledWith("click", el._handleClick);
    });
  });
  ```

  This ensures the event listeners are properly registered and prevents memory leaks from incorrectly bound functions.

- **Comprehensive Testing**: Tests should validate the entire user-facing functionality, not just internal implementation details. When unit tests are green, we should be confident the whole app works. For example, when testing a search component, verify not only that results are processed correctly but also that the results view component becomes visible to the user.

- **No CSS-Only Testing**: Tests should not assert that specific CSS properties are applied unless it's for functional reasons (e.g., verifying visibility changes). Avoid testing computed styles like `getComputedStyle(element).property` unless the test verifies functional behavior that depends on that styling. Focus tests on component behavior, state management, event handling, and user interaction rather than visual styling details.

- **Avoid Double-Entry Testing**: Don't test simple declarations or property assignments that just mirror the code being tested. Focus tests on behavior and logic, not on verifying that properties exist or have been set to specific values that are obvious from the declaration.

  **Bad:** Testing a declaration

  ```typescript
  it("should have errorKind property", () => {
    expect(augmented.errorKind).to.equal(ErrorKind.WARNING);
  });
  ```

  **Good:** Testing behavior that depends on the property

  ```typescript
  it("should display warning icon for WARNING errorKind", () => {
    expect(AugmentErrorService.getIconString(augmented.icon)).to.equal("⚠️");
  });
  ```

- Include a blank line between all the various Ginkgo blocks. This makes it easier to read the tests.
- Prefer Ginkgo/Gomega for testing in Go. The "No Actions in It Blocks" rule applies here too:

  ```go
  Describe("a component", func() {
    When("in a certain state", func() {
      var result string
      var err error

      BeforeEach(func() {
        result, err = component.DoSomething()
      })

      It("should not error", func() {
        Expect(err).NotTo(HaveOccurred())
      })

      It("should return expected result", func() {
        Expect(result).To(Equal("expected result"))
      })
    })
  })
  ```

## Fixing Problems

### Go Error Handling Patterns

Follow these modern, correct patterns for consistent error handling:

#### 1. In Functions (Service/Repo): The Error Wrapping Pattern

Action: WRAP & RETURN. Add context. Never log.

```go
return fmt.Errorf("context: %w", err)
```

#### 2. At Boundary (main, HTTP Handlers): The Boundary Handling Pattern

Action: CHECK, ACT, & LOG ONCE.

How to Check:

- **Sentinel Error Pattern**: Check for a known error value.

  ```go
  if errors.Is(err, ErrNotFound) { /* Act */ }
  ```

- **Custom Error Type Pattern**: Check for and extract a specific error type.

  ```go
  if errors.As(err, &myErr) { /* Act on myErr data */ }
  ```

How to Log:

- Log the full error chain once at the end.
- `log.Printf("error: %v", err)` (Use %v for the full chain)

#### 3. No Panics (Except in main.go and Invariant Assertions)

**Never use `panic()` in library code, service functions, or handlers.** Always return errors instead.

- Panics are reserved for truly unrecoverable situations in `main.go` (e.g., essential configuration missing at startup)
- Functions that can fail must return `(result, error)` - let the caller decide how to handle failures
- Constructor functions should return `(*T, error)` and validate required dependencies, not panic on nil

##### Exception: Invariant Assertions

Panics are acceptable for asserting internal invariants that should never be violated during normal operation. These indicate programming bugs, not runtime errors. Use clear comments to document the invariant:

```go
// INVARIANT ASSERTION: This function must be called while holding mu lock.
// Panic is intentional here to catch programming bugs during development.
if c.mu.TryLock() {
    c.mu.Unlock()
    panic("function called without holding mu lock - this is a programming bug")
}
```

**Bad:**

```go
func NewServer(logger *Logger) *Server {
    if logger == nil {
        panic("logger is required")  // Crashes the program
    }
    return &Server{logger: logger}
}
```

**Good:**

```go
func NewServer(logger *Logger) (*Server, error) {
    if logger == nil {
        return nil, errors.New("logger is required")
    }
    return &Server{logger: logger}, nil
}
```

### General Error Guidelines

- Do not obfuscate errors. When a function returns an error, inspect it to return an appropriate error to the caller. Do not wrap it in a generic error that hides the original cause or assumes a specific failure mode that may not be true. For example, if a read operation fails, don't automatically assume the file was "not found" if the underlying error could be something else, like a permissions issue.

  **Bad:**

  ```go
  // This is bad because it assumes any error from ReadFrontMatter means "not found".
  _, _, err := s.PageReadWriter.ReadFrontMatter(req.Page)
  if err != nil {
      return nil, status.Errorf(codes.NotFound, "page not found: %s", req.Page)
  }
  ```

  **Good:**

  ```go
  // This is better. We check for a specific error type and handle it,
  // falling back to a more general error for unexpected cases.
  _, _, err := s.PageReadWriter.ReadFrontMatter(req.Page)
  if err != nil {
      if os.IsNotExist(err) {
          return nil, status.Errorf(codes.NotFound, "page not found: %s", req.Page)
      }
      return nil, status.Errorf(codes.Internal, "failed to read frontmatter: %v", err)
  }
  ```

- **Be Explicit with Error State**: When handling errors, explicitly set all relevant state variables to make the error handling path clear and obvious. Even if variables have default values, explicitly setting them improves code readability and prevents confusion about the intended state.

  **Bad:**

  ```go
  // Implicit error state - success defaults to false but it's not clear
  if err := operation(); err != nil {
      logger.Error("Operation failed: %v", err)
      message = "Operation failed"
      // success remains false by default, but this is not obvious
  } else {
      message = "Success"
      success = true
  }
  ```

  **Good:**

  ```go
  // Explicit error state - clearly shows intention for both paths
  if err := operation(); err != nil {
      logger.Error("Operation failed: %v", err)
      message = "Operation failed"
      success = false  // Explicitly set to make error handling clear
  } else {
      message = "Success"
      success = true
  }
  ```

- If a problem is due to an invalid parameter, don't just fix the parameter value. *also* add an input validation to the function/method receiving the parameter such that the error being fixed is perfectly clear to the next developer.
- Do not use `recover` to hide panics. A panic indicates a serious bug that should crash the program during development and be fixed. Catching panics in handlers can obfuscate the problem and make debugging difficult. Instead, write defensive code to prevent panics in the first place, for example by checking for `nil`.
- **Never Branch Logic on Error Messages**: Error messages are intended for human consumption and should never be used for conditional logic or control flow. Use proper error types, error codes, or structured error objects instead.

  **Bad (TypeScript):**

  ```typescript
  try {
    await client.getFrontmatter(request);
  } catch (err: unknown) {
    if (err instanceof Error && err.message.includes("UNAVAILABLE")) {
      this.error = "Unable to connect to server";
    } else if (err instanceof Error && err.message.includes("PERMISSION_DENIED")) {
      this.error = "Access denied";
    }
  }
  ```

  **Good (TypeScript):**

  ```typescript
  import { ConnectError, Code } from "@connectrpc/connect";

  try {
    await client.getFrontmatter(request);
  } catch (err: unknown) {
    if (err instanceof ConnectError) {
      switch (err.code) {
        case Code.Unavailable:
          this.error = "Unable to connect to server";
          break;
        case Code.PermissionDenied:
          this.error = "Access denied";
          break;
        default:
          this.error = "An unexpected error occurred";
      }
    }
  }
  ```

  This approach ensures that:

  - Error logic remains stable when error message wording changes
  - Code is more maintainable and less fragile
  - Error handling is explicit and type-safe
  - Error messages can be localized without breaking logic

- **Never Just Log Errors**: Console logging (e.g., `console.error`, `console.warn`) is never sufficient error handling. Errors must always become part of control flow and be communicated to the user through the UX. Logging alone hides problems from users and makes the application appear to work when it's actually broken.

  **Bad:**

  ```typescript
  try {
    await saveData();
  } catch (err) {
    console.error('Save failed:', err);
    // User has no idea the save failed
  }
  ```

  **Good:**

  ```typescript
  try {
    await saveData();
  } catch (err) {
    this.error = err instanceof Error ? err : new Error(String(err));
    // Error is visible to user in the UI via this.error.message in template
  }
  ```

  For cleanup operations where UI feedback isn't possible (e.g., disconnecting resources), let errors propagate or handle them silently - but never add console logging as a compromise.

- **Never Invent Opaque Error Strings**: Setting `this.error = "Some generic message"` is an antipattern that discards valuable error information. Errors are inherently unknown at catch time - preserve the original error and let it bubble to the UX edge. At the edge, display the actual error or use an error service that preserves context.

  **Bad:**

  ```typescript
  } catch {
    this.error = 'Search failed. Please try again.';
    // Original error is lost - was it network? Permission? Server error?
  }
  ```

  **Good:**

  ```typescript
  } catch (err) {
    // Preserve the actual error - let error display component handle it
    this.error = err;
    // Or use an error service that augments while preserving
    this.augmentedError = ErrorService.augment(err, 'search');
  }
  ```

  The UX component at the edge should handle displaying errors appropriately while preserving the ability to inspect the original error for debugging.

- **Keep Errors as Objects Until the UI Edge**: Error properties in components should be typed as `Error | null`, not `string`. The Error object preserves stack traces, cause chains, and type information for debugging. Convert to string only at render time in templates.

  **Property declaration:**

  ```typescript
  declare error: Error | null;  // Not string!
  ```

  **Assignment (preserve the full Error object):**

  ```typescript
  try {
    await someAsyncOperation();
  } catch (err) {
    this.error = err instanceof Error ? err : new Error(String(err));
  }
  ```

  **Template (extract message at UI edge):**

  ```typescript
  ${this.error ? html`<div class="error-message">${this.error.message}</div>` : ''}
  ```

  This pattern ensures error context is available throughout the data layer for logging and debugging, while presenting a clean message to users at the point of display.

- **Let Unrecoverable Errors Bubble Up**: Don't catch exceptions you can't meaningfully handle. Let them bubble to the global error handler for consistent user experience.

  **Bad:** Catching without meaningful recovery

  ```typescript
  class SomeComponent {
    async loadData() {
      try {
        await this.client.getData();
      } catch (err: unknown) {
        console.error('Load failed:', err);
        // No user feedback, no retry - just hiding the error
      }
    }
  }
  ```

  **Good:** Only catch when you can provide recovery

  ```typescript
  interface ProcessedError {
    message: string;
    details?: string;
  }

  class SomeComponent {
    async loadData(): Promise<void> {
      try {
        this.loading = true;
        this.error = undefined;
        await this.client.getData();
      } catch (err: unknown) {
        // Can provide user feedback and retry mechanism
        this.error = ErrorService.processError(err, 'load data');
        this.showRetryButton = true;
      } finally {
        this.loading = false;
      }
    }

    // User can retry - this is meaningful recovery
    async retry(): Promise<void> {
      await this.loadData();
    }
  }
  ```

- **Never Hide Broken Functionality**: Do not make systems appear to work when they are actually broken. This includes:

  - Avoid showing fallback data that looks like real data when services are unavailable
  - Prefer clear error messages over misleading success states
  - Components should remain blank or show clear error states rather than fake data
  - **Don't return fake placeholder values**: Functions should return empty strings, nil, or appropriate zero values rather than fake data like "unknown" or "placeholder" that could mislead developers
  - **Be explicit about limitations**: If a function cannot provide the requested data, it should clearly indicate this through its return value and/or documentation
  - This principle helps identify real problems quickly and prevents false confidence in broken systems

  **Bad (TypeScript):**

  ```typescript
  function formatTimestamp(timestamp?: Timestamp): string {
    if (!timestamp) return "Unknown";
    try {
      return timestamp.toDate().toLocaleDateString();
    } catch {
      return "Invalid date"; // This hides the real problem
    }
  }
  ```

  **Good (TypeScript):**

  ```typescript
  function formatTimestamp(timestamp: Timestamp): string {
    // Let the function throw if timestamp is invalid - don't hide the error
    const date = timestamp.toDate();
    return date.toLocaleDateString();
  }

  // Usage - handle the null case at the call site
  const formatted = buildTime ? formatTimestamp(buildTime) : "";
  ```

- **Avoid Nullable Function Parameters**: Nullable parameters (`param?: Type`) should be rare for function parameters. It's preferable to force an exception at the source of the problem rather than handle null cases inside functions. This makes the code more predictable and helps identify issues earlier.

  **Bad (TypeScript):**

  ```typescript
  function processUser(user?: User): string {
    if (!user) return "No user";
    return user.name;
  }
  ```

  **Good (TypeScript):**

  ```typescript
  function processUser(user: User): string {
    return user.name;
  }

  // Handle the null case at the call site
  const result = user ? processUser(user) : "No user";
  ```

- **Don't Hide Improperly Initialized Components**: Components should throw errors when they are not properly initialized rather than providing fallback behavior that masks the problem. This helps identify configuration issues early rather than allowing broken components to appear functional.

  **Bad:**

  ```typescript
  private get displayIcon(): string {
    if (!this.augmentedError) return '⚠️'; // Hides initialization problem
    return AugmentErrorService.getIconString(this.augmentedError.icon);
  }
  ```

  **Good:**

  ```typescript
  private get displayIcon(): string {
    if (!this.augmentedError) {
      throw new Error('ErrorDisplay component not properly initialized: augmentedError is required');
    }
    return AugmentErrorService.getIconString(this.augmentedError.icon);
  }
  ```

- **Avoid Default Behaviors Sprinkled Throughout System**: Don't scatter default fallback values throughout the codebase as this can hide real problems and make debugging difficult. Instead, ensure proper initialization and let errors surface when components are misconfigured.

  **Bad:**

  ```typescript
  // Multiple components providing their own defaults
  private get hasDetails(): boolean {
    return Boolean(this.augmentedError?.details || 'No details available');
  }
  ```

  **Good:**

  ```typescript
  // Force proper initialization, let errors surface
  private get hasDetails(): boolean {
    if (!this.augmentedError) {
      throw new Error('Component not properly initialized');
    }
    return Boolean(this.augmentedError.details && this.augmentedError.details.trim());
  }
  ```

## Exception Handling Strategy

The application follows a **selective exception handling** strategy: **only catch exceptions you can meaningfully handle or recover from**. All unhandled exceptions bubble up to the global error handler.

**✅ DO catch when:** You can provide user feedback/retry, gracefully degrade functionality, or recover automatically  
**❌ DON'T catch when:** Just logging without handling, hiding programming bugs, or can't provide meaningful recovery

**Global Error Handler**: Catches unhandled errors/rejections, displays kernel panic screen, allows user restart.

### Running Linters

The project uses different linters for different parts of the codebase:

- **Go linting**: Use `devbox run go:lint` to run the Go linter (revive)
- **Frontend linting**: Use `devbox run fe:lint` to run the frontend TypeScript/JavaScript linter (ESLint)
- **Convention enforcement (opengrep)**: Use `devbox run opengrep:lint` to run the project-wide convention checks defined in `.semgrep/rules.yml`
- **All linting**: Use `devbox run lint:everything` to run all linters, tests, and builds

Each linter enforces specific rules:

- Go linter enforces using `any` instead of `interface{}` and other Go best practices
- Frontend linter enforces TypeScript strict typing with `@typescript-eslint/no-explicit-any` rule enabled
- Opengrep enforces project conventions (error wrapping, no opaque catch strings, no panic in library code, etc.) — same rules run in CI and at edit time

### Convention Enforcement at Edit Time

A Claude Code `PostToolUse` hook runs opengrep against any file touched by `Edit`, `Write`, or `NotebookEdit` and surfaces convention violations immediately so agents can fix them before committing. CI is still authoritative, but the hook gives same-keystroke feedback.

- **Hook script**: `.claude/hooks/run-opengrep-on-write.sh`
- **Wired in**: `.claude/settings.json` under `hooks.PostToolUse`
- **Rules**: `.semgrep/rules.yml` (shared with CI's `opengrep` job)
- **Behavior**: Exits 0 when clean, non-zero when opengrep reports findings. Non-zero exit prompts the agent to address violations before continuing.
- **Scope**: Only the files passed via `CLAUDE_FILE_PATHS` are scanned (typically <1–3s per call). The hook does not scan the whole repo.
- **Bypass**: For a single justified exception, add an inline `// nosemgrep:<rule-id>` comment with a justification at the offending line. Do not disable the hook globally.

### Required Before Each Commit to Make Sure Everything Works

- Run the tests, builds, and linters with `devbox run lint:everything`.
- Run the application and ensure you can interact with it.
- Examine any recently written tests to ensure they conform to the testing guidance.

## Architecture Decision Records (ADRs)

ADRs should document significant architectural decisions that have long-term implications for the system design. Use ADRs for:

- **Significant architectural choices**: Technology stack decisions, database choices, communication patterns between services
- **Design patterns**: Adoption of specific architectural patterns (e.g., event sourcing, CQRS, microservices vs monolith)
- **Cross-cutting concerns**: Logging, monitoring, security, authentication strategies
- **Trade-offs with consequences**: Decisions where there are clear alternatives with different pros/cons
- **Decisions that could be questioned later**: Choices that future developers might wonder "why did we do it this way?"

**Do NOT create ADRs for:**

- Simple component implementations
- UI styling decisions
- Routine feature additions
- Standard library usage
- Minor refactoring decisions
- Implementation details that don't affect overall architecture

**Example of ADR-worthy decision**: "We chose gRPC-Web over REST for frontend-backend communication"  
**Example of non-ADR decision**: "We implemented a version display component in the bottom-right corner"

## Observability

The application uses OpenTelemetry for metrics and distributed tracing, plus wiki-based
metrics for lightweight visibility. See ADR-0007 for the architectural design.

### Adding Metrics

Use `observability.Meter("your/scope")` to create metric instruments with proper units:

```go
meter := observability.Meter("simple_wiki/yourcomponent")
requestCounter, err := meter.Int64Counter(
    "yourcomponent_requests_total",
    metric.WithDescription("Total number of requests"),
    metric.WithUnit("{request}"),
)
```

### Adding Traces

Use `observability.Tracer("your/scope")` for distributed tracing:

```go
tracer := observability.Tracer("simple_wiki/yourcomponent")
ctx, span := tracer.Start(ctx, "operation-name")
defer span.End()
```

See `internal/observability/doc.go` for detailed documentation.

## Help Documentation

The wiki ships its help corpus from `internal/syspage/embedded/` — every help page is bundled into the binary and synced to the page store on startup (see `internal/syspage/loader.go`). When you add, change, or remove a feature that users interact with, you MUST update the corresponding embedded help page in the same change. This includes:

- New macros, template functions, or page conventions → update or add a page under `internal/syspage/embedded/help_*.md`.
- New or changed gRPC/MCP tools that agents use → update the relevant help page's "For Agents" section.
- New search or tagging behavior → update `help_search` and `help_hashtags`.
- New top-level features → add a new entry to `help` and a dedicated page if warranted.

Do not punt this to a follow-up. Help is part of the deliverable. If you can't update the help in the same PR, the feature isn't done. Reviewers should reject feature PRs that don't include the corresponding help update.

## Planning

For any non-trivial change (anything bigger than a typo or single-line fix), produce a written plan before implementation and break the work into discrete, TDD-shaped todos.

- **Plan file first.** Write the plan to a plan file (the harness's plan-mode flow is the right tool — `/plan ...` then `ExitPlanMode`). The plan file is the authoritative task list, not chat memory.
- **Per-capability TDD todos.** For each new function/method/component: emit four distinct todos following the project TDD workflow — **Skeleton → Red → Green → Refactor**:
  1. Skeleton — add the no-op signature so dependents can compile.
  2. Red — write a failing test that pins down the desired behavior.
  3. Green — minimal implementation to pass the test.
  4. Refactor — clean up while keeping tests green.
- **Use `TaskCreate`/`TaskUpdate`.** Mirror the plan file into the harness's task list. Mark each todo `in_progress` when started and `completed` immediately when its tests pass — no batching at the end.
- **No off-the-books work.** Every concrete action that mutates state — branch creation, issue updates, follow-up issue filings, refactors of adjacent files, doc updates, lint runs, smoke tests, code-review subagents, transcript-review subagents, commits, pushes, PR creation, deploys — must be its own todo before it happens. If you do something that wasn't a todo, you've drifted from the plan; stop and add the todo (or amend the plan) before continuing. The bar isn't "did I track most things" — it's "could a reviewer reconcile every line of the diff with a specific todo, and every commit/push/deploy with a specific todo".
- **End-of-work review todos are mandatory for non-trivial work.** Every plan that produces a substantive diff must end with two review-subagent todos before the ship steps:
  1. **Plan-vs-code review** — spawn a fresh subagent with the plan file and `git diff main...HEAD`. It must report any code change without a backing todo, any todo without a corresponding code change, and any deviation from the plan's design decisions. Block on its findings until resolved or explicitly waived.
  2. **Plan-vs-transcript review** — spawn a fresh subagent with the plan file and the session transcript (`~/.claude/projects/<project-slug>/<session-id>.jsonl`). It must report any tool call not on the todo list, any silently skipped todo, and any unilateral design change made without updating the plan first.

  These reviewers exist to catch the operator's own drift. Don't skip them because "the diff looks fine" — the whole point is that the operator who wrote the code is the wrong person to judge whether they stuck to the plan.
- **Audit at plan time, not implementation time.** When a plan references a function name, file path, error API, or framework convention you don't know exactly, look it up before locking the plan. Don't list "open question to resolve during impl" for things you could resolve in 30 seconds with a `grep` or a file read. Mid-flight investigations during execution are how plans turn into vibes.
- **Surface parallelism.** Group todos by dependency. Items with no shared files and no upstream blockers should be flagged as parallelizable so the executor can dispatch them concurrently. Items that must wait should declare what they're waiting on.
- **Help docs ride along.** Each feature todo group should include an entry that updates the relevant `internal/syspage/embedded/help_*.md` page (see "Help Documentation" above) — the help update is part of "Done" for that feature, not a follow-up.

This applies to both human contributors and agents. If you find yourself implementing without a plan, stop and write one.

## README

- When updating the readme, match the tone of voice in the rest of the README. Its the face of the project. Marketing matters.
