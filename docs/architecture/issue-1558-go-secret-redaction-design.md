---
design: 1
issue: 1558
packages:
  - path: internal/redaction
    component: secret-redaction
    imports:
      - github.com/OpenRAE/lilrae/internal/canonical
    test_imports:
      - github.com/google/go-cmp
model_changes:
  - component:secret-redaction
---

# Issue #1558: Go secret redaction design

This design implements the [redaction preflight](issue-1558-go-secret-redaction-preflight.md).
ADR-065, ADR-029, and the [foundation design](issue-1557-go-foundation-design.md) apply.
The contract is the Python redactor on `dev` after #1741 and #1759:
`utils/redaction.py`, its `_redaction_*` modules, and `core/mcp_results.py`.
#1741 and #1759 closed the leaks that the port review found, in Python and TypeScript.
Thus Go copies one fixed contract, and the TypeScript differences that remain leak no credential.

## Component

The model adds `secret-redaction` in the core layer.
It holds `internal/redaction`, uses `canonical-forms`, and has no effects.
It reads no file, environment variable, clock, or network.
It writes no log.
Each port issue calls it at its own boundary.

| Function | Python owner | Contract |
| --- | --- | --- |
| `Redact(v any) any` | `redact` | A detached redacted copy. |
| `IsSensitiveKey(name string) bool` | `is_sensitive_key` | The key classification of `Redact`. |
| `IsSecretShaped(v any) bool` | `is_secret_shaped_value` | `Redact` changes the value. |
| `RedactGranted(v any, grants []string) any` | `redact_granted_secrets` | Erase the exact grants, then `Redact`. |
| `RedactMCPResult(result any, server, tool string) any` | `redact_mcp_result` | Keep the validated terminal handles of the red MCP session tools. |
| `Marker` | `REDACTED` | The text `[REDACTED]`. |

The functions take the JSON value model of `internal/canonical`, plus `[]byte`.
A value of another type becomes `Marker`.
Python returns such a value unchanged, but Go has no safe default for an unknown type.
A Go map has no order, and redaction of a map does not depend on order.
`APTL_EXPERIMENT_NO_REDACT` stays with the local capture sink of the MCP port (#1565), because the engine reads no environment.

## Rules as data

Each table is immutable package data.
The engine reads the tables, and a new spelling or tool is one table entry.

| Table | Entries |
| --- | --- |
| Key classification | The sensitive tokens, the exact safe names, the public model-count names, and `authorization_scope`. |
| Text rules | PEM blocks, `Authorization`, cookies, sensitive key and value pairs, bare bearer tokens, and URL user information, in this order. |
| Long flags | One rule for `--<word><sensitive word> value`. |
| Tool families | The tool names of each family: credential, hash, `-hashes`, LDAP, impacket, and short basic authentication. |
| Command flags | One entry for each credential form: `-p`, `-H`, `-hashes`, `-w`, and the basic authentication flags. An entry gives its flag spellings, its family, its value forms, its keep test, and its replacement shape. |
| Argument lists | One entry for each flag and value pair. |

The engine makes the six value forms of an entry from that entry: double-quoted, single-quoted, and bare, each spaced or attached.
It runs the passes in the order of the Python release.
Each pass reads the shell segments of the current text again, because a replacement moves later offsets.
An argument-list element after the first is scanned as an argument of the leading tool.

## Python text semantics

Go `regexp` uses RE2. RE2 has no lookaround and no backreferences.
Its `\s`, `\w`, and `\d` are ASCII.
The engine gives the Python meaning explicitly:

- `\s` is the 29 code points of `str.isspace()`.
- `\w` is `[\p{L}\p{Nd}\p{Nl}\p{No}_]`. This set equals Python `\w` for all of Unicode 16.0.
- A case-insensitive ASCII letter class adds `İ`, `ı`, `ſ`, and `K`, as the Python documentation states.
  A case-insensitive `i` adds `İ` and `ı`, because RE2 folds only `ſ` and `K`.
- `str.lower()` maps `İ` to `i` and U+0307. Go maps it to `i` alone.
- A left boundary is a test of the code point before a candidate start, followed by a match anchored at that start.
  A start that fails its test costs one code point, so the scan stays linear.
- The long-flag rule starts at the first `--` of a run of `[\w-]` characters, as the Python pattern does after #1741.
- A trailing boundary is a test of the code point after the match.
- `$` in an argument-list flag token also matches before a final newline.

Go has Unicode 17.0 and Python 3.14 has Unicode 16.0.
A code point that only Unicode 17.0 assigns can classify differently.
The vectors do not use such code points.

The 64 KiB scan limit counts code points, not bytes.
A longer string is scanned in windows, as in #1741.
RE2 is linear, but the windows change the output, so Go keeps them.

`[]byte` input is decoded as Python `bytes.decode("utf-8", "replace")` decodes it: one U+FFFD for each maximal subpart (Unicode 3.9.6).
Go `utf8.DecodeRune` gives one U+FFFD for each byte, so the package has its own decoder.
A Go string that is not valid UTF-8 gets the same decoding.

## JSON inside a string

A string whose first non-space character is `{` or `[` can hold JSON.
Python parses it with `json.loads`, redacts the result one level deeper, and writes it with `json.dumps(v, separators=(",", ":"))`.
The package has an unexported reader and writer for this path.

The reader accepts what `json.loads` accepts: duplicate names (the last value at the first position), `NaN`, `Infinity`, `-Infinity`, lone surrogate escapes, and integers up to 4,300 digits.
It rejects control characters in strings, a byte order mark, and other whitespace than space, tab, line feed, and carriage return.
It keeps the member order.
A lone surrogate is held as WTF-8 bytes until the writer escapes it again.

This reader is not first-party input under ADR-065.
It sanitizes text that any producer wrote.
If Go rejects JSON that Python accepts, the text rules see `"password":"x"`, and the quote before the colon stops the key and value rule, so the value leaks.
`canonical.DecodeStrict` rejects duplicates and `NaN` and loses order, so it cannot serve this path.
The reader is unexported, so no ingress code can use it.

The writer emits containers in member order with Python separators.
It gives each scalar to `canonical.SortedCompactJSON`, which writes the escapes and number forms of Python with `ensure_ascii`.
`RedactMCPResult` uses the default separators `", "` and `": "`.

Python raises `RecursionError` near 100,000 nesting levels.
The reader stops at the 10,000 levels of `internal/canonical`, and the string becomes `Marker`.
Below that bound, the depth limit of 100 replaces the deeper values with `Marker`, as in Python.

## Failure behavior

Redaction returns a value and no error.
Each bound fails closed:

| Condition | Result |
| --- | --- |
| Nesting reaches 100 levels | The subtree becomes `Marker`. |
| Embedded JSON nests past 10,000 levels | The string becomes `Marker`. |
| A value has an unknown type | The value becomes `Marker`. |
| A string is longer than 64 KiB | The command passes run on each window. |

## Data flows and security

```text
[caller boundary: CLI, web, MCP, transcript, telemetry]
value -> Redact -> key rules -> detached value -> caller serializer -> sink
         Redact -> string -> JSON reader -> Redact (depth + 1) -> JSON writer
         Redact -> string -> text rules -> windows -> command rules
grants -> RedactGranted -> exact erase -> Redact
MCP result, server, tool -> RedactMCPResult -> Redact -> handle projection
```

The package holds no store and crosses no trust boundary.
The input is untrusted data at the boundary of the caller.
The output is safe to serialize.

| Asset and threat | Control and verification |
| --- | --- |
| A credential reaches a log, a result, a transcript, or telemetry. | The Python rule set, the parity corpus, and the vectors. Each vector runs on Python first. |
| Go and Python classify a value differently. | One table for each rule kind. The Python text semantics above, with vectors for `İ`, `ı`, `ſ`, `K`, the Unicode spaces, and the windows. |
| Embedded JSON falls through to the text rules. | A Python-compatible reader, with vectors for duplicates, `NaN`, surrogates, and long integers. |
| Hostile input exhausts CPU or memory. | RE2, linear boundary scans, the windows, and the depth bounds. Fuzz tests check bounded time on large input. |
| A test failure prints a fixture secret. | Tests report the case name and the field, never the value. |
| The redactor changes its input. | The functions return detached copies. Fuzz tests compare the input before and after. |

Redaction does not authorize input, and it does not make an executable secret safe.
Callers still check identities and experiment bindings with `IsSensitiveKey` and `IsSecretShaped` before they hash or run them.
A secret that crosses two output frames is a caller concern: this package redacts complete values.

## Verification

- The Go tests read `tests/fixtures/redaction_parity_corpus.json` with no change.
- New vectors under `conformance/testdata/vectors/` cover the other contracts: key and value classification, grants, MCP results, bytes, embedded JSON, Unicode, and windows.
  `tests/test_serialization_vectors.py` runs them on the Python release first.
  `docs/reference/serialization-schemes.md` lists each file.
- Fuzz tests cover partial matches, invalid bytes, embedded JSON, deep values, and large input.
  They assert no panic, bounded time, valid UTF-8 output, and an unchanged input.
- CI runs the fuzz tests and the 100% mutation gate on the changed lines.

## References and design coverage

| Source | Version and section | Use |
| --- | --- | --- |
| [regexp/syntax](https://pkg.go.dev/regexp/syntax) | Go 1.27, Syntax | ASCII `\s`, `\w`, `\d`; no lookaround; `^` and `$` without `m`. |
| [RE2 syntax](https://github.com/google/re2/wiki/Syntax) | RE2 wiki, Syntax | Lookaround and backreferences are not supported. |
| [Python re](https://docs.python.org/3.14/library/re.html) | 3.14, Regular Expression Syntax and Flags | Unicode `\s` and `\w`, `$` before a final newline, and the four extra letters of `IGNORECASE`. |
| [Python json](https://docs.python.org/3.14/library/json.html) | 3.14, Basic Usage, Repeated Names, Character Encodings | `ensure_ascii`, separators, `NaN`, duplicate names, lone surrogates, strict control characters. |
| [Unicode core specification](https://www.unicode.org/versions/Unicode16.0.0/core-spec/chapter-3/) | 16.0, 3.9.6 | One U+FFFD for each maximal subpart. |
| [OWASP Logging Cheat Sheet](https://cheatsheetseries.owasp.org/cheatsheets/Logging_Cheat_Sheet.html) | Data to exclude | Remove or mask passwords, session values, tokens, and keys before an event is recorded. |
| [ASD-STE100](https://www.asd-ste100.org/assets/files/ASD-STE100_ISSUE9.pdf) | Issue 9, sections 1, 5, 6 | Short sentences, one subject in each sentence, approved words. |

The model change and the generated diagram describe the package dependency.
The data flow and the threat table describe the redaction boundary.
No ADR changes: core holds policies under ADR-065, and its rule on input that an external system owns covers the embedded-JSON reader.
No deployment diagram changes, because the package makes no service.
The architecture model and the existing CI gates are the policy checks.
