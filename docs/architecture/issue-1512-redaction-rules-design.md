# Issue #1512: Redaction Flag Rules Design

Reader purpose: Explanation.

This design describes how the Python and TypeScript redactors apply the
command-line flag rules and the mapping-key rules from one rule file.
[ADR-029](../adrs/adr-029-control-plane-secret-handling.md) owns the
secret-handling boundary.
[ADR-012](../adrs/adr-012-opentelemetry-integration.md) owns the
serialization guardrail.
[ADR-064](../adrs/adr-064-layered-architecture-and-code-conventions.md) owns
the module and import rules.

## Evidence

| Fact | Source |
| --- | --- |
| Each language has one regex per flag, quote form, and separator form: 27 for five flag families. | `_redaction_patterns.py` and `redaction-command-patterns.ts` at `72523bc9`. |
| Each language has five redactor functions with nested replacement factories. | `_redaction_shell.py` and `redaction-commands.ts` at `72523bc9`. |
| Each language has a separate argv rule table that repeats the flag decisions. | `redaction.py` `_ARGV_SHORT_FLAG_RULES` and `ARGV_SHORT_FLAG_RULES`. |
| Each language has its own copy of the tool lists. | The same pattern modules. |
| The mapping-key rules differ. Python keeps a `passed` key and an OpenCode `tokens` usage record; TypeScript masks both. | `redaction.py` and `redaction.ts` at `72523bc9`. |
| The mcp-red extractor has a third copy of the `-p` password tools. It does not list `wfuzz`, and it matches case-sensitively. | `mcp/mcp-red/src/extractor.ts` at `72523bc9`. |
| The Python wheel ships package data under `src/aptl`. | `[tool.hatch.build.targets.wheel]` in `pyproject.toml`; `core/mcp_policy.py` loads `participant_mcp_policy.json` with `importlib.resources`. |
| The npm package ships only `build/`. MCP servers install it through `file:`. | `mcp/aptl-mcp-common/package.json`. |
| The materialized lab and the checkout both contain `src` and `mcp`. | `ASSET_ROOTS` in `src/aptl/_asset_manifest.py`. |
| The seat archive admits generated files under `mcp/<package>/build`. | `_generated_asset` in `src/aptl/utils/mcp_packaging.py`. |
| The installed wheel runs scenario verification, which imports the redactor, without its dependencies. | `tests/techvault/test_scenario_verification_artifacts.py` installs the wheel with `--no-deps`. |

## Architecture

| Component | Responsibility |
| --- | --- |
| `src/aptl/utils/redaction_rules.json` | The one authored rule source. It holds the tool groups, the flag rules, and the positional target scope. |
| `src/aptl/utils/_redaction_rules.py` | Reads the rule file, validates it with the standard library, and compiles the Python patterns. |
| `src/aptl/utils/_redaction_shell.py` | The Python engine. It applies each flag rule to shell text and decides argv flag values. |
| `src/aptl/utils/_redaction_segments.py` | Quote-aware shell segments and the ordered, segment-scoped substitutions. |
| `mcp/aptl-mcp-common/build/redaction_rules.json` | A build copy of the rule source. `npm run build` writes it. |
| `mcp/aptl-mcp-common/src/redaction-rules.ts` | Reads the build copy, validates it, and compiles the TypeScript patterns. |
| `mcp/aptl-mcp-common/src/redaction-commands.ts` | The TypeScript engine, with the same responsibilities as the Python engine. It also answers `isFlagCredentialTool` for other command-line parsers. |
| `src/aptl/utils/redaction.py`, `mcp/aptl-mcp-common/src/redaction.ts` | Classify mapping keys with the key rules. |
| `mcp/mcp-red/src/extractor.ts` | Treats a `-p` value as a password where the `-p` rule scope includes the tool. |

### Rule data

| Field | Meaning |
| --- | --- |
| `tool_groups.<name>.names` | Literal tool names. A match is case-insensitive and allows a path prefix. |
| `tool_groups.<name>.prefixes` | Tool name prefixes. One or more word or hyphen characters follow the prefix. |
| `flag_rules[].flags` | Spellings that take a separate value: `-p value`, `-p=value`, or an argv pair. |
| `flag_rules[].attached_flags` | Spellings that also take a joined value: `-pvalue`. |
| `flag_rules[].scope` | The tool groups that make a shell segment or an argv list a credential context. |
| `flag_rules[].unscoped_flags` | Spellings that are a credential context in every segment. |
| `flag_rules[].keep` | The closed keep condition: `outside_scope`, `port_outside_scope`, or `non_pair_or_outside_scope`. |
| `positional_target_scope` | The tool groups for the `user:password@host` target matcher. |
| `key_rules.sensitive_tokens` | A key is sensitive when its lower-case name contains one of these tokens. |
| `key_rules.safe_names` | Exact lower-case key names that are not sensitive, such as paths. `ssh_key` is not one, because it can hold key material. |
| `key_rules.count_names` | Keys that keep a public count, `null`, or a closed integer declaration. |
| `key_rules.complete_flag_names` | Keys that keep a boolean. |
| `key_rules.usage_record` | Keys that keep a closed usage record of public counts, with its count members and its cache member. |
| `key_rules.label_list_names` | Keys that keep a list of strings; each string still receives inline masking. |

The public TypeScript exports `redactShortPasswordFlag`, `redactNtlmHashFlag`,
`redactLdapPasswordFlag`, and `redactBasicAuthUser` use the rules
`short_password`, `ntlm_hash`, `ntlm_hashes`, `ldap_password`, and
`basic_auth_user`. A rename of one of these rules passes the schema check but
stops MCP import. Change those exports in the same change.

The engines own the value forms: double-quoted, single-quoted, and bare.
Each rule makes the same ordered passes as before: three spaced passes, then
three attached passes when the rule has attached flags.
The rule order is the pass order.

Decisions:

1. **One authored file in the Python package.** The wheel, editable
   installs, and service images that copy `src` read it with
   `importlib.resources`. A file in the npm package cannot reach the Python
   package in an editable install.
2. **A build copy in the npm package.** `npm run build` copies the rule file
   into `build/`. The `files` entry, the `file:` installs, and the seat
   archive already carry `build/`. A runtime checkout lookup or a symlink
   fails in the installed and relocated packages.
3. **Data, not a regex language.** The file names tools and flags. Each
   engine escapes them and builds its own patterns. Python and JavaScript
   regex dialects differ in Unicode matching. Each engine keeps its earlier
   value fragments, so its output does not change.
4. **One decision for shell text and argv.** The argv adapters use the same
   rule and keep condition as the shell passes. The separate argv tables go.
5. **Standard library only in Python.** The redaction import closure must
   import no dependency, because the installed wheel runs it without
   dependencies. The loader validates with `json` and explicit checks, not
   Pydantic. ADR-064 prefers Pydantic at a boundary; this closure cannot
   import it. The TypeScript loader uses zod, a package dependency.
6. **Python is the reference for the key rules.** The TypeScript redactor
   now keeps `passed` and a usage record, as the Python redactor does. This
   changes MCP output for those two keys only.
7. **One `-p` scope for the extractor.** The mcp-red extractor asks
   `isFlagCredentialTool("-p", tool)`. It now consumes the `-p` value of
   `wfuzz` and matches tool names case-insensitively, as the redactor does.
8. **Keep the existing scanners.** The quote-state segment scanner keeps the
   original positions. The positional target matcher stays linear. A
   tokenizer such as `shlex` loses the positions.

Failure behavior:

| Condition | Result |
| --- | --- |
| The rule file is missing or is not valid JSON. | Import stops with `RedactionRulesError` or `Error`, with a fixed message. |
| The file has an unknown or missing field, a duplicate key, an unknown keep condition, or an unknown tool group. | The same. |
| Two rules have the same name or flag, or a rule lists an attached or unscoped flag that is not in `flags`. | The same. |
| The TypeScript build copy is missing. | The same. The message tells the operator to run `npm run build`. |
| The file has no rule with a name that a TypeScript per-family export uses. | MCP import stops with `RedactionRulesError`. |

The rule data holds no secret. A failure reports no file content.

## Systems Security

Assets: the confidentiality of credentials in run artifacts, traces, logs,
and exports, and the availability of the redactor.

| Threat | Boundary | Control | Verification |
| --- | --- | --- | --- |
| A refactor changes what is masked. | Source to redactor output | Each engine builds the earlier patterns in the earlier order. The earlier expected outputs stay unchanged. New tests pin the two TypeScript key changes. | `tests/test_redaction.py`, `redaction.test.ts`, the shared parity corpus, and the fuzz tests. |
| The two languages drift. | Python to TypeScript | Both engines read the same rule file. The TypeScript test compares the build copy with the source. | `redaction.test.ts`; both parity tests. |
| A bad rule edit turns off redaction. | Repository to redactor | Closed schema, closed keep conditions, reference and uniqueness checks. A failure stops import. | Rule validation tests in both languages. |
| A slow regex blocks the redactor. | Hostile text to redactor | The value fragments do not change. #1846 removes the 64 KiB scan windows, because each pass is linear or O(n log n). Tool and flag names are escaped. The depth cap stays 100. | Bounds and fuzz tests. |
| A failure message shows data. | Redactor to log | Fixed messages. No exception chain. | Validation tests check the message. |

Residual risk: a reviewer must catch a rule edit that narrows a scope.
The rule file is reviewed source, like the earlier regexes.

## Data Flow

```mermaid
flowchart LR
    subgraph repo [Repository source]
        rules[(redaction_rules.json)]
    end
    subgraph py [Python process]
        pyload[P1 load and validate]
        pyengine[P2 Python engine]
    end
    subgraph build [npm build]
        copy[P3 copy into build]
        copyfile[(build/redaction_rules.json)]
    end
    subgraph ts [MCP server process]
        tsload[P4 load and validate]
        tsengine[P5 TypeScript engine]
    end
    caller[Redaction caller]
    sink[Caller output: traces, logs, CLI and API output, bound captures]
    rules -->|rule bytes| pyload
    pyload -->|compiled rules| pyengine
    rules -->|rule bytes| copy
    copy -->|rule bytes| copyfile
    copyfile -->|rule bytes| tsload
    tsload -->|compiled rules| tsengine
    caller -->|unredacted values| pyengine
    caller -->|unredacted values| tsengine
    pyengine -->|redacted values| sink
    tsengine -->|redacted values| sink
```

Unredacted values cross into the redactor from a caller that invokes it.
Only redacted values return to that caller's output.
The run store keeps the content that it receives. Evidence capture redacts
only when its capture binding requests it (ADR-029).
The rule file is trusted, reviewed source.

## Redaction Sequence

```mermaid
sequenceDiagram
    participant R as redact
    participant G as generic passes
    participant U as option unquote
    participant F as flag rules
    participant P as positional targets
    R->>G: PEM, authorization, cookie, key-value, bearer, URL
    G->>R: text
    R->>U: the whole string
    U->>F: text
    loop each rule in file order
        F->>F: six or three passes, segment scope rebuilt after a change
    end
    F->>P: text
    P->>R: redacted text
```

## Policy and Architecture as Code

- `[tool.lilrae.architecture] enrolled` adds `aptl.utils.redaction` and its
  internal modules. The ADR-064 check then covers their imports and the Ruff
  rules. The internal modules export public names for this reason.
- No policy check changes. The rule file schema is the policy for flag rules.
  Both loaders enforce it.

## ADR Changes

- ADR-029: the flag-rule section records this decision. The Security Layers
  entry names the rule file.
- ADR-012: the persistence pointer that the preflight added stays.
