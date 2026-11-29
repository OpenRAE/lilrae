---
design: 1
issue: 1749
packages:
  - path: internal/projectenv
    component: project-environment
    imports:
      - github.com/OpenRAE/lilrae/internal/config
      - github.com/OpenRAE/lilrae/internal/securefile
      - github.com/compose-spec/compose-go/v2
      - github.com/sirupsen/logrus
model_changes:
  - component:project-environment
---

# Issue #1749 read-only project environment design

[ADR-073](../adrs/adr-073-read-only-project-credential-sources.md) defines the Go credential boundary.
The [runtime architecture](go-range-runtime.md) and its [security design](go-range-runtime-security.md) define the lifetime and access controls.

## Component

`internal/projectenv` is a core component.
It uses the existing configuration locators and the selected project directory handle from `securefile`.
It opens only the selected `.env` file. The caller selects and authorizes the project.

The component exposes reads and in-memory bindings. It has no file write or credential generation API.
The reader admits up to 1 MiB of valid UTF-8 from the selected project file.

Use compose-go v2.17.0 `dotenv.ParseWithLookup` with a snapshot of process inputs that the caller authorized for this read.
An explicit lookup takes precedence over a preceding assignment to the same name.
The parser can also expand preceding assignments from the operator-authored file.
A bare name can inherit only from the explicit lookup. There is no ambient fallback.

A project-file descriptor selects an exact key. It grants no permission to read a process variable.
A process-only binding need not open `.env`.

## Bindings

| Origin | Selected value and rule |
| --- | --- |
| Authored | Read the exact declared input. An ordinary setting with no supplied value can be empty. |
| Generated | Read the admitted output for the exact producer, output, and consumer. Resolution carries no generation or file staging. |
| Granted | Match the exact admitted pack ID, node, and declared variable. Read one named process variable or one project-file key. |
| Adapter | Use an admitted adapter for the same full pack identity. Read a declared literal fixture or resolve a declared project-key alias. The adapter supplies both from its in-memory declarations. |

An applicable operator grant takes precedence over an adapter binding. Unavailability of a selected grant stops binding.
The authenticated caller and admitted plan supply authority. Scenario text cannot choose an ambient lookup or grant itself access.

Ports that interpret RAES plans use the public RAES contracts to select a generated output and its intended consumer.
The resolver receives the resulting typed selection. It does not parse SDL or reimplement RAES authority.

Consumers declare required values and the names that reject placeholders.
Core keeps the common marker rules. Service names and issuance policy belong to their providers.

The resolved value carries its designed fixture classification. An alias retains the classification of its source.
Check the complete binding before delivery. Return safe stage errors and keep values out of generic formatting.
A refused batch identifies the declaration position and returns no partial result.

## Parser compatibility

| Input | Current Python reader | Compose reader |
| --- | --- | --- |
| Matching quotes | Strips matching outer quotes on one line. | Reads quoted values, including multiline values. |
| Comments | Skips whole-line comments. Keeps inline text. | Removes an inline comment after a space or closing quote. |
| Escapes | Keeps backslashes. | Decodes supported double-quoted escapes and escaped closing quotes. |
| `export` | Accepts a space after the prefix. | Also accepts a tab. |
| Explicit empty, duplicates | Retains the empty value and the last assignment. | Same. |
| Bare name | Ignores the line. | Consults the explicit lookup or leaves it unset. |
| Interpolation | Keeps dollar expressions as text. | Expands unquoted and double-quoted values. Single quotes keep literal dollars. |
| Other syntax | Ignores colon assignments and keeps an initial byte order mark. | Accepts colon assignments, removes the mark, and refuses malformed syntax. |

The `project-dotenv` vector preserves expected Python results. The Go tests record the Compose differences.
Discard partial results and raw parser errors. Required-value parser errors can include input text.

The Compose dependency sends interpolation diagnostics through the shared Logrus logger.
During setup, the process owner configures the complete dependency hook list and shares the resulting Parser.
The process installs the guarded hook list in one replacement before the first read.
The redaction hook runs first. Resolver construction leaves the hook list alone.

The hook replaces the dependency's unresolved-input diagnostic with fixed text.
Preserve other warnings and the parser's unset and default behavior.
Verify emitted diagnostics with synthetic input.

## Data flow

```mermaid
flowchart LR
    caller([Admitted runtime caller])
    pack([Admitted pack and adapter])
    subgraph host[Trusted local process]
        select[Check target and select source]
        dotenv[(Selected project .env)]
        process[(Explicit process names)]
        resolve[Read and validate in memory]
    end
    caller -->|Authorized operation and grants| select
    pack -->|Declared inputs and outputs| select
    select -->|Granted locators and lookup scope| resolve
    dotenv -->|Selected file content| resolve
    process -->|Selected environment values| resolve
    resolve -->|Bindings for this consumer| caller
```

## Verification boundary

| Risk | Behavioral evidence |
| --- | --- |
| An undeclared host variable or another node's grant leaks. | Test both bare inheritance and interpolation with ambient and cross-consumer canaries. |
| A source is read from the wrong project or through a link. | Exercise two projects and a link at the selected file. |
| A malformed input reveals source material. | Check stable refusal and diagnostic output with synthetic values. |
| A read changes a project or creates credential files. | Compare project contents before and after success and refusal, including a missing `.env`. |
| A selected credential is missing, empty, or a placeholder. | Exercise required and optional policy and an unavailable grant with an adapter alternative. |

The existing Go architecture, race, and mutation gates apply to this component.
The full runtime and service delivery verification belongs to the owners in the [runtime architecture](go-range-runtime.md).
