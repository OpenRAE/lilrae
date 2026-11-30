/**
 * Apply the shared command-line flag rules to shell text and argv lists.
 *
 * The same flag means different things to different tools: `-p` is a port to
 * nmap but a password to hydra; `-H` is an HTTP header to curl but an NTLM
 * hash to crackmapexec; `-w` is a wordlist to hydra but an LDAP bind password
 * to ldapsearch. So each rule is scoped per shell segment, and a flag value is
 * masked only by the rule decision for the segment that holds it.
 * `redaction_rules.json` holds the rules. Keep this engine in parity with
 * `src/aptl/utils/_redaction_shell.py`.
 */
import {
  REDACTED,
  QUOTED_OPTION_TOKEN_RE,
  URL_PREFIX_RE,
  IMPACKET_POSITIONAL_DQUOTE,
  IMPACKET_POSITIONAL_SQUOTE,
  IMPACKET_POSITIONAL_BARE,
} from './redaction-command-patterns.js';
import { RULES, RedactionRulesError } from './redaction-rules.js';
import type { FlagRule, KeepCondition } from './redaction-rules.js';
import type { ImpacketTargetPattern } from './redaction-targets.js';

/** Whether an offset belongs to a shell segment in the rule scope. */
type InSeg = (offset: number) => boolean;
type ScopeTest = () => boolean;

/** A regex or positional-target match, with its capture groups in order. */
interface ReplaceMatch {
  text: string;
  groups: readonly string[];
  offset: number;
}

/** A replacement receives the segment predicate of the current text and a match. */
type Replacement = (inSeg: InSeg, match: ReplaceMatch) => string;

// `&&` / `||` / `&` / `;` / `|` and newline boundaries split a command line into
// independent shell segments. Per-flag credential-tool detection scans
// the segment containing the flag, so `nmap -p 22 ... && hydra -p X`
// keeps nmap's port visible while masking hydra's password.
interface SegmentScanState {
  inSingle: boolean;
  inDouble: boolean;
  escaped: boolean;
}

/**
 * Update quote/escape state for one character. Returns true if the
 * caller should skip emitting a separator at this position (because we
 * are inside a quoted run, in an escape, or just toggled a quote).
 */
function advanceQuoteState(state: SegmentScanState, ch: string): boolean {
  if (state.escaped) {
    state.escaped = false;
    return true;
  }
  if (ch === '\\') {
    state.escaped = true;
    return true;
  }
  if (!state.inDouble && ch === "'") {
    state.inSingle = !state.inSingle;
    return true;
  }
  if (!state.inSingle && ch === '"') {
    state.inDouble = !state.inDouble;
    return true;
  }
  return state.inSingle || state.inDouble;
}

function ampersandStep(command: string, i: number): number {
  const prev = command[i - 1];
  const next = command[i + 1];
  if (prev === '>' || prev === '<' || next === '>') return 0; // not a separator
  return next === '&' ? 2 : 1;
}

function splitTopLevelSegments(command: string): { start: number; end: number }[] {
  // Multi-character separators (`&&`, `||`) are consumed atomically —
  // the loop skips past the second character so the splitter never
  // emits a zero-width range. The earlier `for` loop revisited the
  // second `&`, which the new segment-reconstructor in
  // `unquoteOptionsInCredentialSegments` would emit as a stray `&`
  // between segments.
  const segments: { start: number; end: number }[] = [];
  let start = 0;
  const state: SegmentScanState = { inSingle: false, inDouble: false, escaped: false };
  let i = 0;
  const n = command.length;
  while (i < n) {
    const ch = command[i];
    if (advanceQuoteState(state, ch)) {
      i++;
      continue;
    }
    // A newline ends a command, as `;` does, unless a quote or a backslash hides it.
    if (ch === '|' || ch === ';' || ch === '\n') {
      segments.push({ start, end: i });
      start = i + 1;
      i++;
      continue;
    }
    if (ch === '&') {
      const advance = ampersandStep(command, i);
      if (advance > 0) {
        segments.push({ start, end: i });
        start = i + advance;
        i += advance;
        continue;
      }
    }
    i++;
  }
  segments.push({ start, end: command.length });
  return segments;
}

// The characters that quote removal can drop.
const QUOTE_SYNTAX_PATTERN = /[\\'"]/g;
const HAS_QUOTE_SYNTAX = /[\\'"]/;

/**
 * Return `text` without its shell quotes and escape backslashes. The quote
 * model is the model of `splitTopLevelSegments`: a backslash escapes the
 * next character, also inside quotes, and a quote toggles unless the other
 * quote is open. The result serves only tool classification, because a
 * shell runs `"nxc"` and `h"yd"ra` as the tools they name. The scan visits
 * only quotes and backslashes. Mirrors `_shell_unquoted` in Python.
 */
function shellUnquoted(text: string): string {
  const parts: string[] = [];
  let inSingle = false;
  let inDouble = false;
  let cursor = 0;
  let nextFree = 0;
  for (const match of text.matchAll(QUOTE_SYNTAX_PATTERN)) {
    const i = match.index;
    if (i < nextFree) continue;
    const ch = text[i];
    const toggles = (ch === "'" && !inDouble) || (ch === '"' && !inSingle);
    if (ch === '\\') {
      nextFree = i + 2;
    } else if (!toggles) {
      continue;
    } else if (ch === "'") {
      inSingle = !inSingle;
    } else {
      inDouble = !inDouble;
    }
    parts.push(text.slice(cursor, i));
    cursor = i + 1;
  }
  parts.push(text.slice(cursor));
  return parts.join('');
}

/**
 * Whether any tool-group pattern of `scope` names a tool in `text` or in its
 * text after quote removal, so a quoted program name selects its group too.
 * Mirrors Python `segment_hits`.
 */
function segmentHits(text: string, scope: readonly RegExp[]): boolean {
  if (scope.some((re) => re.test(text))) return true;
  if (!HAS_QUOTE_SYNTAX.test(text)) return false;
  const unquoted = shellUnquoted(text);
  return scope.some((re) => re.test(unquoted));
}

/**
 * Strip surrounding quotes from `'-X'` / `"-X"` option tokens — but only
 * inside segments that name a credential tool. A global strip would change
 * arbitrary data: `echo '-p' hunter2` would become `echo -p hunter2`, and the
 * `-p` rule would then mask the trailing word. With the strip scoped to
 * credential tool segments, `hydra '-p' hunter2` still triggers the rule and
 * other text stays intact. `context` has the meaning that
 * `buildSegmentPredicate` gives it.
 */
export function unquoteOptionsInCredentialSegments(command: string, context = ''): string {
  if (!command.includes("'") && !command.includes('"')) return command;
  const segments = splitTopLevelSegments(command);
  const contextHit = context !== '' && segmentHits(context, RULES.anyTool);
  const parts: string[] = [];
  let lastEnd = 0;
  for (const { start, end } of segments) {
    if (start > lastEnd) parts.push(command.slice(lastEnd, start));
    let seg = command.slice(start, end);
    if (contextHit || segmentHits(seg, RULES.anyTool)) {
      seg = seg.replace(QUOTED_OPTION_TOKEN_RE, '$2');
    }
    parts.push(seg);
    lastEnd = end;
  }
  if (lastEnd < command.length) parts.push(command.slice(lastEnd));
  return parts.join('');
}

function isPortLikeValue(stripped: string): boolean {
  // Comma- or hyphen-separated digits (with each segment ≤ 5 digits).
  return /^\d{1,5}(?:[,-]\d{1,5})*$/.test(stripped);
}

function stripQuotes(value: string): string {
  if (
    (value.startsWith('"') && value.endsWith('"')) ||
    (value.startsWith("'") && value.endsWith("'"))
  ) {
    return value.slice(1, -1);
  }
  return value;
}

/** Recognize a Basic `user:pass` or Samba `user%pass` pair, not a URL. */
function isCredentialPair(value: string): boolean {
  const stripped = stripQuotes(value);
  // URLs such as a sqlmap target are not credential pairs.
  if (URL_PREFIX_RE.test(stripped)) return false;
  return stripped.includes('%') || stripped.includes(':');
}

/**
 * Build an offset-to-bool predicate from the *current* command string.
 * A replacement can change the text length, so `segmentAwareReplace` builds
 * it again after each pass that changed the text. `context` is the leading
 * token of the command that `command` is an argument of, for example the
 * tool of an argv list. When it names a tool of the scope, every segment
 * matches.
 */
function buildSegmentPredicate(command: string, scope: readonly RegExp[], context: string): InSeg {
  const segments = splitTopLevelSegments(command);
  const contextHit = context !== '' && segmentHits(context, scope);
  const flags = segments.map((s) => contextHit || segmentHits(command.slice(s.start, s.end), scope));
  return (offset) => {
    // Binary search: the segments are ordered and do not overlap.
    let lo = 0;
    let hi = segments.length - 1;
    while (lo <= hi) {
      const mid = (lo + hi) >> 1;
      if (offset < segments[mid].start) hi = mid - 1;
      else if (offset >= segments[mid].end) lo = mid + 1;
      else return flags[mid];
    }
    return false;
  };
}

/** Return `buildSegmentPredicate` built at its first call: most text has no flag match. */
function lazySegmentPredicate(command: string, scope: readonly RegExp[], context: string): InSeg {
  let built: InSeg | undefined;
  return (offset) => {
    built ??= buildSegmentPredicate(command, scope, context);
    return built(offset);
  };
}

/** Replace each match of `pattern`, giving `replace` its groups and offset. */
function replaceMatches(
  text: string,
  pattern: RegExp | ImpacketTargetPattern,
  replace: (match: ReplaceMatch) => string,
): string {
  if (pattern instanceof RegExp) {
    // The patterns have no named groups, so the last two arguments are the
    // offset and the whole text.
    return text.replace(pattern, (...args: unknown[]) =>
      replace({ text: args[0] as string, groups: args.slice(1, -2) as string[], offset: args.at(-2) as number }),
    );
  }
  return pattern.replace(text, (t) => replace({ text: t.match, groups: [t.user, t.value, t.host], offset: t.offset }));
}

/**
 * Run a sequence of segment-aware replacements safely.
 *
 * Each pass builds the segment predicate from the *current* text. A
 * replacement can change the text length, so offsets from an earlier text
 * could put a later match in the wrong segment. `.replace()`'s own offsets
 * are consistent within a single call, so this is sufficient.
 */
function segmentAwareReplace(
  command: string,
  scope: readonly RegExp[],
  passes: ReadonlyArray<readonly [RegExp | ImpacketTargetPattern, Replacement]>,
  context: string,
): string {
  let out = command;
  let scanned: string | undefined;
  let inSeg = lazySegmentPredicate(out, scope, context);
  for (const [pattern, replacement] of passes) {
    // The predicate is a function of the text alone: build it again only
    // after a pass changed the text.
    if (out !== scanned) {
      inSeg = lazySegmentPredicate(out, scope, context);
      scanned = out;
    }
    const current = inSeg;
    out = replaceMatches(out, pattern, (match) => replacement(current, match));
  }
  return out;
}

const KEEP: Record<KeepCondition, (value: string, scoped: ScopeTest) => boolean> = {
  // Keep every value outside the rule scope.
  outside_scope: (_value, scoped) => !scoped(),
  // Keep a port spec outside the rule scope; numeric passwords are common.
  port_outside_scope: (value, scoped) => !scoped() && isPortLikeValue(stripQuotes(value)),
  // Keep a bare user name, and every value outside the rule scope.
  non_pair_or_outside_scope: (value, scoped) => !isCredentialPair(value) || !scoped(),
};

/**
 * Return whether `rule` keeps the value of `flag` visible. `inScope` tells
 * whether the context names a tool of the rule scope; it runs only when the
 * keep condition needs it. An unscoped flag is in scope everywhere.
 */
export function flagValueKept(rule: FlagRule, flag: string, value: string, inScope: ScopeTest): boolean {
  return KEEP[rule.keep](value, () => rule.unscopedFlags.has(flag) || inScope());
}

/** Mask the value of a rule flag; keep the lead, the flag, and the separator. */
function maskFlagValue(rule: FlagRule, attached: boolean, inSeg: InSeg, match: ReplaceMatch): string {
  const [lead, flag, separatorOrValue] = match.groups;
  const value = attached ? separatorOrValue : match.groups[3];
  if (flagValueKept(rule, flag, value, () => inSeg(match.offset))) return match.text;
  return `${lead}${flag}${attached ? ' ' : separatorOrValue}${REDACTED}`;
}

/** Run the passes of one flag rule over `command`. */
export function applyFlagRule(rule: FlagRule, command: string, context = ''): string {
  const passes = rule.passes.map(
    ({ pattern, attached }) =>
      [pattern, (inSeg: InSeg, match: ReplaceMatch) => maskFlagValue(rule, attached, inSeg, match)] as const,
  );
  return segmentAwareReplace(command, rule.scope, passes, context);
}

function ruleNamed(name: string): FlagRule {
  const rule = RULES.flagRules.find((candidate) => candidate.name === name);
  if (rule === undefined) throw new RedactionRulesError(`redaction rule file has no ${name} rule`);
  return rule;
}

// The public per-family helpers below name these rules. A rename in the
// rule file passes its schema check but stops import here, so change both.
const SHORT_PASSWORD_RULE = ruleNamed('short_password');
const NTLM_HASH_RULE = ruleNamed('ntlm_hash');
const NTLM_HASHES_RULE = ruleNamed('ntlm_hashes');
const LDAP_PASSWORD_RULE = ruleNamed('ldap_password');
const BASIC_AUTH_USER_RULE = ruleNamed('basic_auth_user');

/**
 * Mask short `-p <value>` credential flags inline in `command`. Port specs
 * (`nmap -p 22`, `-p 22,80`, `-p 1-1024`) stay visible outside a credential
 * tool segment; inside one, every value is masked. Recognises spaced,
 * equals, and attached shell forms.
 */
export function redactShortPasswordFlag(command: string, context = ''): string {
  return applyFlagRule(SHORT_PASSWORD_RULE, command, context);
}

/** Mask `-H` and `-hashes`/`--hashes` NTLM hashes in hash tool segments. */
export function redactNtlmHashFlag(command: string, context = ''): string {
  return applyFlagRule(NTLM_HASHES_RULE, applyFlagRule(NTLM_HASH_RULE, command, context), context);
}

/** Mask `-w` LDAP bind passwords in `ldap*` tool segments. */
export function redactLdapPasswordFlag(command: string, context = ''): string {
  return applyFlagRule(LDAP_PASSWORD_RULE, command, context);
}

/**
 * Mask `--user`/`-u`/`-U` credential pairs. Long `--user` is content-only;
 * short `-u`/`-U` also need a tool segment that uses them for auth, so
 * `date -u +%Y:%m` stays.
 */
export function redactBasicAuthUser(command: string, context = ''): string {
  return applyFlagRule(BASIC_AUTH_USER_RULE, command, context);
}

function maskPositionalTarget(inSeg: InSeg, match: ReplaceMatch): string {
  const [user, , host] = match.groups;
  return inSeg(match.offset) ? `${user}:${REDACTED}@${host}` : match.text;
}

const POSITIONAL_PASSES = [IMPACKET_POSITIONAL_DQUOTE, IMPACKET_POSITIONAL_SQUOTE, IMPACKET_POSITIONAL_BARE].map(
  (pattern) => [pattern, maskPositionalTarget] as const,
);

/**
 * Mask the password of a positional `user:password@host` target in a segment
 * of the target tools. User and host stay for SIEM correlation.
 */
export function redactImpacketPositionalAuth(command: string, context = ''): string {
  return segmentAwareReplace(command, RULES.positionalTargetScope, POSITIONAL_PASSES, context);
}

/**
 * Return whether `tool` is in the tool scope of the rule for `flag`, so the
 * redactor masks that flag's value in a segment of the tool. Other parsers of
 * command lines use it to treat the value as a secret in the same places.
 */
export function isFlagCredentialTool(flag: string, tool: string): boolean {
  const rule = RULES.ruleByFlag.get(flag);
  return rule !== undefined && tool !== '' && segmentHits(tool, rule.scope);
}

/** Return the names of the rules whose scope the argv leading token names. */
export function argvScope(leading: string): ReadonlySet<string> {
  if (!leading) return new Set();
  return new Set(RULES.flagRules.filter((rule) => segmentHits(leading, rule.scope)).map((rule) => rule.name));
}

/**
 * Return the indices of argv values that a rule flag masks. An argv
 * `[flag, value]` pair gets the result that `flag value` gets in a shell
 * segment of the leading tool.
 */
export function argvFlagValueIndices(items: ReadonlyArray<unknown>, scope: ReadonlySet<string>): Set<number> {
  const masked = new Set<number>();
  for (let i = 0; i + 1 < items.length; i++) {
    const flag = items[i];
    const value = items[i + 1];
    if (typeof flag !== 'string' || typeof value !== 'string') continue;
    const rule = RULES.ruleByFlag.get(flag);
    if (rule !== undefined && !flagValueKept(rule, flag, value, () => scope.has(rule.name))) masked.add(i + 1);
  }
  return masked;
}

/**
 * Apply the scoped option unquote, each flag rule, then positional targets.
 * `context` is the leading token of the command that `value` is an argument
 * of, for example the tool of an argv list; it scopes every shell segment.
 */
export function redactCommandFlags(value: string, context = ''): string {
  let out = unquoteOptionsInCredentialSegments(value, context);
  for (const rule of RULES.flagRules) out = applyFlagRule(rule, out, context);
  return redactImpacketPositionalAuth(out, context);
}
