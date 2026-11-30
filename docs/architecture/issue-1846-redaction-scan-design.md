# Issue #1846: Redaction scan and quoted program names design

This design fixes four gaps that the Python and TypeScript redactors share.
The Go port (#1558) copies the result.
[ADR-029](../adrs/adr-029-control-plane-secret-handling.md) and the [CI verification design](ci-verification.md) apply.

## Components

| Component | Python | TypeScript | Change |
| --- | --- | --- | --- |
| Segments and tool groups | `utils/_redaction_segments.py` (`segment_hits`) | `redaction-commands.ts` (`segmentHits`) | A newline ends a segment. Classification also tests the text after quote removal. |
| Command scan | `utils/redaction.py` | `redaction.ts` | Scans the whole string once. The 64 KiB windows go. |
| Impacket targets | `utils/_redaction_targets.py` | `redaction-targets.ts` | Keeps the last value scan and the host result of each `@`. |
| Grant erasure | `utils/_redaction_grants.py` | none | Decodes bytes, then erases the grants. |

The public entry points, the shared rule file `redaction_rules.json` (#1849), and the pass order do not change.

## Quoted program names

A shell runs `"nxc"`, `'hydra'`, and `h"yd"ra` as the tool that the text names.
The family patterns match only unquoted text.
Thus a segment with a quoted program name gets no tool-scoped rule.

Classification now tests two texts of each segment: the source text, and the text after quote removal.
Quote removal drops each quote that the segment scanner reads as shell syntax, and each escape backslash.
It keeps every other character.
The source text stays in the output without change.
A family that either text names applies to the segment.
Thus no segment loses a family that it has today.

The argument-list path classifies its leading element with the same helper.
The unquoting of quoted option tokens and `isFlagCredentialTool` use the same helper too.

A quoted mention in data can now select a family, for example `echo "nxc"`.
An unquoted mention, for example `echo nxc`, already selects it.
The cost is extra masking in that segment, and no leak.

## Command scan

Issue #1741 split a string longer than 65,536 code points into windows.
The windows replaced a skip of the command passes.
The same change made the two quadratic patterns linear: the long flag and the impacket targets.
No command pass needs a window now.

A window edge had three effects:

- A flag and its value on the two sides of an edge matched in no window.
- A window after the first had no program name of its segment, so its tool-scoped rules did not apply.
- A hard cut made a token start or end that the source does not have.

The command passes now run once on the whole string.
Each source character appears once in the output, and each match is replaced once.

A shell ends a command at a newline that no quote or backslash hides.
The segment splitter now does the same, so a tool on one line does not scope the flags of another line.
A backslash before a newline continues the command, so the segment continues too.

Each pass costs at most O(n log n) for a string of n characters.
A binary search finds the segment of each match; the other work is linear:

| Pass | Bound |
| --- | --- |
| Segment split and quote removal | One scan of the text. |
| Family patterns | A start follows white space or a separator; the token scan stops at the next one. |
| Long flag | It starts only at the start of a run of word characters (#1741). |
| Flag values | A quoted value stops at the next quote. A bare value and the separator have one extent. |
| Impacket targets | A value scan starts after the reach of the last scan, and each host result is computed once for each pass. The scan memory is constant. |

The windows also limited memory.
CPython keeps backtracking state for each iteration of a greedy group loop, about 120 bytes for each character of a long value.
In Python, the long-flag prefix and the value loops of the flag and key-value patterns are now possessive.
A backslash is consumed only as an escape, and every other character only by its class, so each loop has one parse.
Thus the possessive loops find the same matches and keep no state for each character.
V8 keeps no such state, so the TypeScript patterns do not change.

## Impacket host results

Many candidate users can reach the same `@`.
Each candidate scanned the host after it again.
A rejected host was scanned once for each candidate.

The target scanner keeps the host end of each `@` for one pass, or a rejection.
A later candidate reads the kept result.

The scanner also kept the end of each character of a value, so a long value held one entry for each character.
A value starts after a colon or an opening quote, never after a backslash.
Thus a scan that covered a later value start landed on it, and that value has the same end.
The scanner now keeps only the start, reach, and end of its last value scan.
The output does not change.

## Granted secrets in bytes

`redact_granted_secrets` erased grants from strings, member names, and lists, but not from `bytes`.
The redactor then decoded the bytes, so a grant that no rule matches stayed visible.

Grant erasure now decodes `bytes` and `bytearray` as the redactor does: UTF-8 with replacement.
It then erases the grants from the decoded text, also from JSON in that text.
The redactor gives a decoded string the same result as the bytes.

## Data flows and security

```text
caller value --> grant erasure (Python) --> redact --> serializer --> sink
                                             |
                    JSON in a string, key rules, text rules
                                             |
                    command passes on the whole string
                    (segments, families, flags, targets)
```

The redactor has no store, no network, and no trust boundary inside it.
The caller boundary is the trust boundary: the redactor returns a copy before the caller serializes it.

| Asset | Threat | Control | Verification |
| --- | --- | --- | --- |
| Credentials in commands | A quoted program name hides the tool family. | Classification after quote removal. | A corpus case for each family. |
| Credentials in long text | A window edge splits a pair or hides the tool. | One scan of the whole string. | Corpus cases before, at, and after the old edge, and with a distant program name. |
| Grants in bytes | Bytes skip grant erasure. | Decode, then erase. | A focused Python test. |
| Redactor availability | Hostile input makes the work or memory super-linear. | Passes of O(n log n) work, the host cache, the constant scan memory, and possessive value loops in Python. | Time-bound tests on hostile input of 256 KiB, four times the former window, and a peak-memory test on a long value. |

Residual risk: quote removal follows the segment scanner, not the full shell grammar.
For example, it does not expand variables or `$'...'` strings.

## Verification

- The shared parity corpus gets cases for items 1 and 2. The Python and TypeScript parity tests read it.
- Focused tests cover the bytes grant, the host cache, and bounded work on hostile input.
- A failure names the case only. The corpus holds fixture secrets.
