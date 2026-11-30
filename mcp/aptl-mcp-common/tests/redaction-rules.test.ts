/**
 * Validation of the shared command-line flag rule file (issue #1512).
 *
 * The redaction suites define what the rules mask. These tests pin the rule
 * file contract: the build copy matches the source, and an invalid file
 * stops import with a fixed message.
 */
import { describe, it, expect } from 'vitest';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { dirname, join } from 'node:path';

import { RULES, RULES_URL, RedactionRulesError, loadRules, parseRules } from '../src/redaction-rules.js';

const here = dirname(fileURLToPath(import.meta.url));
// tests/ -> aptl-mcp-common/ -> mcp/ -> repo root.
const sourcePath = join(here, '..', '..', '..', 'src', 'aptl', 'utils', 'redaction_rules.json');
const source = readFileSync(sourcePath, 'utf-8');

interface FlagRuleDocument {
  name: string;
  flags: string[];
  attached_flags: string[];
  scope: string[];
  unscoped_flags: string[];
  keep: string;
}

interface UsageRecordDocument {
  names: string[];
  counts: string[];
  cache_member: string;
  cache_counts: string[];
}

interface RuleDocument {
  format?: string;
  extra?: boolean;
  tool_groups: Record<string, { names: string[]; prefixes: string[] }>;
  flag_rules: FlagRuleDocument[];
  positional_target_scope: string[];
  key_rules: {
    sensitive_tokens: string[];
    safe_names: string[];
    usage_record: UsageRecordDocument;
  };
}

function mutated(change: (document: RuleDocument) => void): string {
  const document = JSON.parse(source) as RuleDocument;
  change(document);
  return JSON.stringify(document);
}

describe('redaction rule file (issue #1512)', () => {
  it('build copy has the bytes of the source rule file', () => {
    expect(readFileSync(RULES_URL, 'utf-8')).toBe(source);
  });

  it('compiles every rule in file order', () => {
    expect(RULES.flagRules.map((rule) => rule.name)).toEqual([
      'short_password',
      'ntlm_hash',
      'ntlm_hashes',
      'ldap_password',
      'basic_auth_user',
    ]);
    expect([...RULES.ruleByFlag.keys()].sort()).toEqual(
      ['--hashes', '--user', '-H', '-U', '-hashes', '-p', '-u', '-w'].sort(),
    );
  });

  const invalid: [string, (document: RuleDocument) => void][] = [
    ['missing format', (d) => delete d.format],
    ['unknown format', (d) => (d.format = 'lilrae.redaction-rules/v2')],
    ['unknown field', (d) => (d.extra = true)],
    ['unknown keep', (d) => (d.flag_rules[0].keep = 'never')],
    ['unknown scope group', (d) => (d.flag_rules[0].scope = ['nope'])],
    ['unknown positional group', (d) => (d.positional_target_scope = ['nope'])],
    ['flag in two rules', (d) => Object.assign(d.flag_rules[1], { flags: ['-p'], attached_flags: [] })],
    ['duplicate rule name', (d) => (d.flag_rules[1].name = 'short_password')],
    ['attached not a flag', (d) => (d.flag_rules[0].attached_flags = ['-x'])],
    ['unscoped not a flag', (d) => (d.flag_rules[0].unscoped_flags = ['-x'])],
    ['flag listed twice', (d) => (d.flag_rules[0].flags = ['-p', '-p'])],
    ['no flags', (d) => (d.flag_rules[0].flags = [])],
    ['flag without dash', (d) => (d.flag_rules[0].flags = ['p'])],
    ['empty tool group', (d) => (d.tool_groups.ldap.names = [])],
    ['tool name case', (d) => (d.tool_groups.ldap.names = ['LDAPSEARCH'])],
    ['keep not a string', (d) => Object.assign(d.flag_rules[0], { keep: 1 })],
    ['tool groups not an object', (d) => Object.assign(d, { tool_groups: [] })],
    ['no flag rules', (d) => (d.flag_rules = [])],
    ['missing key rules', (d) => delete (d as Partial<RuleDocument>).key_rules],
    ['no sensitive tokens', (d) => (d.key_rules.sensitive_tokens = [])],
    ['key name case', (d) => (d.key_rules.safe_names = ['Key_Path'])],
    ['usage cache member is a count', (d) => (d.key_rules.usage_record.cache_member = 'input')],
    ['usage missing names', (d) => delete (d.key_rules.usage_record as Partial<UsageRecordDocument>).names],
  ];

  for (const [name, change] of invalid) {
    it(`rejects ${name} with a fixed message`, () => {
      expect(() => parseRules(mutated(change))).toThrow(new RedactionRulesError('redaction rule file is invalid'));
    });
  }

  it('rejects malformed JSON with a fixed message', () => {
    expect(() => parseRules('{')).toThrow(new RedactionRulesError('redaction rule file is invalid'));
  });

  it('rejects a repeated member although the last value is valid', () => {
    // `JSON.parse` keeps the last member, so it alone would accept this document.
    const repeated = `{"format": "lilrae.redaction-rules/v0",${source.trimStart().slice(1)}`;
    expect(() => parseRules(repeated)).toThrow(new RedactionRulesError('redaction rule file is invalid'));
  });

  it('reports a missing build copy with a fixed message', () => {
    const missing = new URL('./no-such-rules.json', RULES_URL);
    expect(() => loadRules(missing)).toThrow(
      new RedactionRulesError('redaction rule file is missing; run npm run build'),
    );
  });
});
