/**
 * Load, validate, and compile the shared redaction rules.
 *
 * `src/aptl/utils/redaction_rules.json` is the one rule source for the
 * Python and TypeScript redactors: the command-line flag rules and the
 * mapping-key rules. Each language validates it and builds its
 * own patterns from it. Mirror a change to the schema or the pattern shapes
 * in `src/aptl/utils/_redaction_rules.py`.
 */
import { readFileSync } from 'node:fs';
import { z } from 'zod';

import { ATTACHED_BARE_VALUE, BARE_VALUE, DQ_VALUE, SQ_VALUE } from './redaction-command-patterns.js';

// This module runs from `src/` under Vitest and from `build/` when installed.
// Both resolve this path to the package build directory, where
// `npm run build` copies the rule file.
export const RULES_URL = new URL('../build/redaction_rules.json', import.meta.url);

const INVALID_MESSAGE = 'redaction rule file is invalid';

/** The rule file is missing or invalid; redaction cannot start. */
export class RedactionRulesError extends Error {
  override name = 'RedactionRulesError';
}

export const KEEP_CONDITIONS = ['outside_scope', 'port_outside_scope', 'non_pair_or_outside_scope'] as const;
export type KeepCondition = (typeof KEEP_CONDITIONS)[number];

const ruleName = z.string().regex(/^[a-z][a-z0-9_]*$/);
const toolName = z.string().regex(/^[a-z0-9][a-z0-9._-]*$/);
const flagSpelling = z.string().regex(/^--?[A-Za-z][A-Za-z0-9-]*$/);

const toolGroupSpec = z
  .strictObject({ names: z.array(toolName), prefixes: z.array(toolName) })
  .refine((group) => group.names.length > 0 || group.prefixes.length > 0, 'a tool group needs a name or a prefix');

const flagRuleSpec = z
  .strictObject({
    name: ruleName,
    flags: z.array(flagSpelling).min(1),
    attached_flags: z.array(flagSpelling),
    scope: z.array(ruleName).min(1),
    unscoped_flags: z.array(flagSpelling),
    keep: z.enum(KEEP_CONDITIONS),
  })
  .refine((rule) => new Set(rule.flags).size === rule.flags.length, 'a rule lists a flag twice')
  .refine(
    (rule) => [...rule.attached_flags, ...rule.unscoped_flags].every((flag) => rule.flags.includes(flag)),
    'attached and unscoped flags must be rule flags',
  );

type FlagRuleSpec = z.infer<typeof flagRuleSpec>;

// Lower-case key text: a token, a full key name, or a record member.
const keyText = toolName;

const usageRecordSpec = z
  .strictObject({
    names: z.array(keyText),
    counts: z.array(keyText),
    cache_member: keyText,
    cache_counts: z.array(keyText),
  })
  .refine((record) => !record.counts.includes(record.cache_member), 'the usage cache member is also a count');

const keyRulesSpec = z.strictObject({
  sensitive_tokens: z.array(keyText).min(1),
  safe_names: z.array(keyText),
  count_names: z.array(keyText),
  complete_flag_names: z.array(keyText),
  usage_record: usageRecordSpec,
  label_list_names: z.array(keyText),
});

type KeyRulesSpec = z.infer<typeof keyRulesSpec>;

function hasUnique(values: readonly string[]): boolean {
  return new Set(values).size === values.length;
}

const ruleFileSpec = z
  .strictObject({
    format: z.literal('lilrae.redaction-rules/v1'),
    tool_groups: z.record(ruleName, toolGroupSpec),
    flag_rules: z.array(flagRuleSpec).min(1),
    positional_target_scope: z.array(ruleName).min(1),
    key_rules: keyRulesSpec,
  })
  .refine(
    (spec) =>
      [spec.positional_target_scope, ...spec.flag_rules.map((rule) => rule.scope)].every((scope) =>
        scope.every((group) => Object.hasOwn(spec.tool_groups, group)),
      ),
    'a scope names an unknown tool group',
  )
  .refine(
    (spec) =>
      hasUnique(spec.flag_rules.map((rule) => rule.name)) &&
      hasUnique(spec.flag_rules.flatMap((rule) => rule.flags)),
    'rule names and flags must be unique',
  );

type RuleFileSpec = z.infer<typeof ruleFileSpec>;
type ToolGroupSpec = z.infer<typeof toolGroupSpec>;

/** One substitution of a flag rule, in its value form. */
export interface FlagPass {
  pattern: RegExp;
  attached: boolean;
}

/** A compiled flag rule. */
export interface FlagRule {
  name: string;
  unscopedFlags: ReadonlySet<string>;
  scope: readonly RegExp[];
  keep: KeepCondition;
  passes: readonly FlagPass[];
}

/** A per-call usage record of public counts, kept under its key names. */
export interface UsageRecordRule {
  names: ReadonlySet<string>;
  counts: ReadonlySet<string>;
  cacheMember: string;
  cacheCounts: ReadonlySet<string>;
}

/** Mapping-key classification: which keys hold secrets, and exceptions. */
export interface KeyRules {
  sensitiveTokens: readonly string[];
  safeNames: ReadonlySet<string>;
  countNames: ReadonlySet<string>;
  completeFlagNames: ReadonlySet<string>;
  usageRecord: UsageRecordRule;
  labelListNames: ReadonlySet<string>;
}

/** The compiled rule file. */
export interface RedactionRules {
  flagRules: readonly FlagRule[];
  ruleByFlag: ReadonlyMap<string, FlagRule>;
  positionalTargetScope: readonly RegExp[];
  anyTool: readonly RegExp[];
  keyRules: KeyRules;
}

function keyRules(spec: KeyRulesSpec): KeyRules {
  return {
    sensitiveTokens: spec.sensitive_tokens,
    safeNames: new Set(spec.safe_names),
    countNames: new Set(spec.count_names),
    completeFlagNames: new Set(spec.complete_flag_names),
    usageRecord: {
      names: new Set(spec.usage_record.names),
      counts: new Set(spec.usage_record.counts),
      cacheMember: spec.usage_record.cache_member,
      cacheCounts: new Set(spec.usage_record.cache_counts),
    },
    labelListNames: new Set(spec.label_list_names),
  };
}

/** Node 22 has no `RegExp.escape`; escape every regex syntax character. */
function escapeRegex(literal: string): string {
  return literal.replaceAll(/[.*+?^${}()|[\]\\]/g, String.raw`\$&`);
}

function alternation(literals: readonly string[]): string {
  return literals.map(escapeRegex).join('|');
}

/** Match a shell segment that runs a tool of `group`, with any path prefix. */
function toolPattern(group: ToolGroupSpec): RegExp {
  const prefixes = group.prefixes.map((prefix) => String.raw`${escapeRegex(prefix)}[\w-]+`);
  const tools = [alternation(group.names), ...prefixes].filter((part) => part !== '').join('|');
  return new RegExp(String.raw`(^|[\s|;&])(?:[\w./-]+/)?(?:${tools})(?:\s|$)`, 'i');
}

/** Build the spaced passes, then the attached passes, in their fixed order. */
function flagPasses(spec: FlagRuleSpec): FlagPass[] {
  const spaced = alternation(spec.flags);
  const passes = [DQ_VALUE, SQ_VALUE, BARE_VALUE].map((value) => ({
    pattern: new RegExp(String.raw`(^|\s|\|)(${spaced})(\s+|=)(${value})`, 'g'),
    attached: false,
  }));
  if (spec.attached_flags.length > 0) {
    const attached = alternation(spec.attached_flags);
    for (const value of [DQ_VALUE, SQ_VALUE, ATTACHED_BARE_VALUE]) {
      passes.push({ pattern: new RegExp(String.raw`(^|\s|\|)(${attached})(${value})`, 'g'), attached: true });
    }
  }
  return passes;
}

/** Compile validated rule data into patterns. */
export function compileRules(spec: RuleFileSpec): RedactionRules {
  const groups = new Map(Object.entries(spec.tool_groups).map(([name, group]) => [name, toolPattern(group)]));
  const scopeOf = (names: readonly string[]): RegExp[] => names.map((name) => groups.get(name) as RegExp);
  const flagRules = spec.flag_rules.map((rule) => ({
    name: rule.name,
    unscopedFlags: new Set(rule.unscoped_flags),
    scope: scopeOf(rule.scope),
    keep: rule.keep,
    passes: flagPasses(rule),
  }));
  const ruleByFlag = new Map(
    spec.flag_rules.flatMap((rule, index) => rule.flags.map((flag) => [flag, flagRules[index]] as const)),
  );
  return {
    flagRules,
    ruleByFlag,
    positionalTargetScope: scopeOf(spec.positional_target_scope),
    anyTool: [...groups.values()],
    keyRules: keyRules(spec.key_rules),
  };
}

// A JSON string or a structural character of valid JSON text.
const JSON_TOKEN = /"(?:[^"\\]|\\.)*"|[{}[\]:]/g;

/**
 * Return whether an object in valid JSON `text` repeats a member name.
 * `JSON.parse` keeps the last duplicate; Python's strict decoder rejects it.
 */
function hasDuplicateMember(text: string): boolean {
  // One entry for each open container: the member names of an object, or
  // null for an array.
  const open: (Set<string> | null)[] = [];
  const tokens = [...text.matchAll(JSON_TOKEN)].map((match) => match[0]);
  for (const [index, token] of tokens.entries()) {
    if (token === '{') open.push(new Set());
    else if (token === '[') open.push(null);
    else if (token === '}' || token === ']') open.pop();
    else if (token.startsWith('"') && tokens[index + 1] === ':') {
      const members = open.at(-1) as Set<string>;
      const name = JSON.parse(token) as string;
      if (members.has(name)) return true;
      members.add(name);
    }
  }
  return false;
}

/** Validate and compile rule file text; fail with a fixed message. */
export function parseRules(text: string): RedactionRules {
  let data: unknown;
  try {
    data = JSON.parse(text);
  } catch {
    throw new RedactionRulesError(INVALID_MESSAGE);
  }
  if (hasDuplicateMember(text)) throw new RedactionRulesError(INVALID_MESSAGE);
  const result = ruleFileSpec.safeParse(data);
  // The message names no rule content; the rule file is reviewed source.
  if (!result.success) throw new RedactionRulesError(INVALID_MESSAGE);
  return compileRules(result.data);
}

/** Read the rule file from the package build directory. */
export function loadRules(url: URL = RULES_URL): RedactionRules {
  let text: string;
  try {
    text = readFileSync(url, 'utf-8');
  } catch {
    throw new RedactionRulesError('redaction rule file is missing; run npm run build');
  }
  return parseRules(text);
}

export const RULES = loadRules();
