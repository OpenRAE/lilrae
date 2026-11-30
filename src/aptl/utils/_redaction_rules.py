"""Load, validate, and compile the shared redaction rules.

``redaction_rules.json`` is the one rule source for the Python and TypeScript
redactors: the command-line flag rules and the mapping-key rules. Each language validates it and builds its own patterns from it.
Mirror a change to the schema or the pattern shapes in ``redaction-rules.ts``.

The redaction import closure uses only the standard library: the installed
wheel runs scenario verification, and so redaction, without its dependencies.
So this module validates the rule file with ``json`` and explicit checks.
"""

from __future__ import annotations

import json
import re
from collections.abc import Iterable, Mapping
from dataclasses import dataclass
from enum import StrEnum
from importlib.resources import files

from ._redaction_patterns import ATTACHED_BARE_VALUE, BARE_VALUE, DQ_VALUE, SQ_VALUE

RULES_PACKAGE = "aptl.utils"
RULES_RESOURCE = "redaction_rules.json"
RULES_FORMAT = "lilrae.redaction-rules/v1"

_NAME = re.compile(r"[a-z][a-z0-9_]*")
_TOOL_NAME = re.compile(r"[a-z0-9][a-z0-9._-]*")
# Lower-case key text: a token, a full key name, or a record member.
_KEY_TEXT = _TOOL_NAME
_FLAG = re.compile(r"--?[A-Za-z][A-Za-z0-9-]*")
_FILE_KEYS = frozenset(
    {"format", "tool_groups", "flag_rules", "positional_target_scope", "key_rules"}
)
_KEY_RULE_KEYS = frozenset(
    {
        "sensitive_tokens",
        "safe_names",
        "count_names",
        "complete_flag_names",
        "usage_record",
        "label_list_names",
    }
)
_USAGE_KEYS = frozenset({"names", "counts", "cache_member", "cache_counts"})
_GROUP_KEYS = frozenset({"names", "prefixes"})
_RULE_KEYS = frozenset({"name", "flags", "attached_flags", "scope", "unscoped_flags", "keep"})


class RedactionRulesError(RuntimeError):
    """The rule file is missing or invalid; redaction cannot start."""


class KeepCondition(StrEnum):
    """When a flag rule keeps a value visible."""

    OUTSIDE_SCOPE = "outside_scope"
    PORT_OUTSIDE_SCOPE = "port_outside_scope"
    NON_PAIR_OR_OUTSIDE_SCOPE = "non_pair_or_outside_scope"


@dataclass(frozen=True)
class ToolGroupSpec:
    """Tool names and name prefixes that one tool group matches."""

    names: tuple[str, ...]
    prefixes: tuple[str, ...]


@dataclass(frozen=True)
class FlagRuleSpec:
    """One flag rule: spellings, tool scope, and keep condition."""

    name: str
    flags: tuple[str, ...]
    attached_flags: tuple[str, ...]
    scope: tuple[str, ...]
    unscoped_flags: tuple[str, ...]
    keep: KeepCondition


@dataclass(frozen=True)
class UsageRecordRule:
    """A per-call usage record of public counts, kept under its key names."""

    names: frozenset[str]
    counts: frozenset[str]
    cache_member: str
    cache_counts: frozenset[str]


@dataclass(frozen=True)
class KeyRules:
    """Mapping-key classification: which keys hold secrets, and exceptions."""

    sensitive_tokens: tuple[str, ...]
    safe_names: frozenset[str]
    count_names: frozenset[str]
    complete_flag_names: frozenset[str]
    usage_record: UsageRecordRule
    label_list_names: frozenset[str]


@dataclass(frozen=True)
class RuleFileSpec:
    """The validated rule file document."""

    tool_groups: Mapping[str, ToolGroupSpec]
    flag_rules: tuple[FlagRuleSpec, ...]
    positional_target_scope: tuple[str, ...]
    key_rules: KeyRules


def _closed_object(pairs: list[tuple[str, object]]) -> dict[str, object]:
    """Build one JSON object; reject a repeated member name."""
    result = dict(pairs)
    if len(result) != len(pairs):
        raise ValueError("a JSON object repeats a member")
    return result


def _members(value: object, keys: frozenset[str]) -> dict[str, object]:
    """Return a JSON object that has exactly ``keys``."""
    if not isinstance(value, dict) or set(value) != keys:
        raise ValueError("an object has missing or unknown members")
    return value


def _strings(value: object, pattern: re.Pattern[str], min_length: int = 0) -> tuple[str, ...]:
    """Return a JSON array of strings that each match ``pattern``."""
    if (
        not isinstance(value, list)
        or len(value) < min_length
        or not all(isinstance(item, str) and pattern.fullmatch(item) for item in value)
    ):
        raise ValueError("an array has a missing or invalid item")
    return tuple(value)


def _text(value: object, pattern: re.Pattern[str]) -> str:
    """Return a JSON string that matches ``pattern``."""
    if not isinstance(value, str) or not pattern.fullmatch(value):
        raise ValueError("a string is missing or invalid")
    return value


def _tool_group(value: object) -> ToolGroupSpec:
    """Validate one tool group; it must match at least one tool."""
    members = _members(value, _GROUP_KEYS)
    group = ToolGroupSpec(
        names=_strings(members["names"], _TOOL_NAME),
        prefixes=_strings(members["prefixes"], _TOOL_NAME),
    )
    if not group.names and not group.prefixes:
        raise ValueError("a tool group needs a name or a prefix")
    return group


def _flag_rule(value: object) -> FlagRuleSpec:
    """Validate one flag rule; attached and unscoped flags come from ``flags``."""
    members = _members(value, _RULE_KEYS)
    keep = members["keep"]
    if not isinstance(keep, str):
        raise ValueError("a rule has an invalid keep condition")
    rule = FlagRuleSpec(
        name=_text(members["name"], _NAME),
        flags=_strings(members["flags"], _FLAG, min_length=1),
        attached_flags=_strings(members["attached_flags"], _FLAG),
        scope=_strings(members["scope"], _NAME, min_length=1),
        unscoped_flags=_strings(members["unscoped_flags"], _FLAG),
        keep=KeepCondition(keep),
    )
    flags = set(rule.flags)
    if len(flags) != len(rule.flags):
        raise ValueError("a rule lists a flag twice")
    if not flags.issuperset((*rule.attached_flags, *rule.unscoped_flags)):
        raise ValueError("attached and unscoped flags must be rule flags")
    return rule


def _usage_record(value: object) -> UsageRecordRule:
    """Validate the usage record rule; the cache member is not a count."""
    members = _members(value, _USAGE_KEYS)
    cache_member = _text(members["cache_member"], _KEY_TEXT)
    record = UsageRecordRule(
        names=frozenset(_strings(members["names"], _KEY_TEXT)),
        counts=frozenset(_strings(members["counts"], _KEY_TEXT)),
        cache_member=cache_member,
        cache_counts=frozenset(_strings(members["cache_counts"], _KEY_TEXT)),
    )
    if cache_member in record.counts:
        raise ValueError("the usage cache member is also a count")
    return record


def _key_rules(value: object) -> KeyRules:
    """Validate the mapping-key classification rules."""
    members = _members(value, _KEY_RULE_KEYS)
    return KeyRules(
        sensitive_tokens=_strings(members["sensitive_tokens"], _KEY_TEXT, min_length=1),
        safe_names=frozenset(_strings(members["safe_names"], _KEY_TEXT)),
        count_names=frozenset(_strings(members["count_names"], _KEY_TEXT)),
        complete_flag_names=frozenset(_strings(members["complete_flag_names"], _KEY_TEXT)),
        usage_record=_usage_record(members["usage_record"]),
        label_list_names=frozenset(_strings(members["label_list_names"], _KEY_TEXT)),
    )


def _rule_file(value: object) -> RuleFileSpec:
    """Validate the document; scopes name known groups, names and flags are unique."""
    members = _members(value, _FILE_KEYS)
    groups = members["tool_groups"]
    if members["format"] != RULES_FORMAT or not isinstance(groups, dict):
        raise ValueError("unsupported rule file format")
    spec = RuleFileSpec(
        tool_groups={_text(name, _NAME): _tool_group(group) for name, group in groups.items()},
        flag_rules=tuple(_flag_rule(rule) for rule in _list(members["flag_rules"])),
        positional_target_scope=_strings(members["positional_target_scope"], _NAME, min_length=1),
        key_rules=_key_rules(members["key_rules"]),
    )
    scopes = (spec.positional_target_scope, *(rule.scope for rule in spec.flag_rules))
    if any(group not in spec.tool_groups for scope in scopes for group in scope):
        raise ValueError("a scope names an unknown tool group")
    names = [rule.name for rule in spec.flag_rules]
    flags = [flag for rule in spec.flag_rules for flag in rule.flags]
    if len(set(names)) != len(names) or len(set(flags)) != len(flags):
        raise ValueError("rule names and flags must be unique")
    return spec


def _list(value: object) -> list[object]:
    """Return a non-empty JSON array."""
    if not isinstance(value, list) or not value:
        raise ValueError("an array is missing or empty")
    return value


@dataclass(frozen=True)
class FlagPass:
    """One substitution of a flag rule, in its value form."""

    pattern: re.Pattern[str]
    attached: bool


@dataclass(frozen=True)
class FlagRule:
    """A compiled flag rule."""

    name: str
    unscoped_flags: frozenset[str]
    scope: tuple[re.Pattern[str], ...]
    keep: KeepCondition
    passes: tuple[FlagPass, ...]


@dataclass(frozen=True)
class RedactionRules:
    """The compiled rule file."""

    flag_rules: tuple[FlagRule, ...]
    rule_by_flag: Mapping[str, FlagRule]
    positional_target_scope: tuple[re.Pattern[str], ...]
    any_tool: tuple[re.Pattern[str], ...]
    key_rules: KeyRules


def _alternation(literals: Iterable[str]) -> str:
    """Return a regex alternation that matches each literal exactly."""
    return "|".join(re.escape(literal) for literal in literals)


def _tool_pattern(group: ToolGroupSpec) -> re.Pattern[str]:
    """Match a shell segment that runs a tool of ``group``, with any path prefix."""
    prefixes = [rf"{re.escape(prefix)}[\w-]+" for prefix in group.prefixes]
    tools = "|".join(filter(None, (_alternation(group.names), *prefixes)))
    return re.compile(rf"(^|[\s|;&])(?:[\w./-]+/)?(?:{tools})(?:\s|$)", re.IGNORECASE)


def _flag_passes(spec: FlagRuleSpec) -> tuple[FlagPass, ...]:
    """Build the spaced passes, then the attached passes, in their fixed order."""
    spaced = _alternation(spec.flags)
    passes = [
        FlagPass(re.compile(rf"(^|\s|\|)({spaced})(\s+|=)({value})"), attached=False)
        for value in (DQ_VALUE, SQ_VALUE, BARE_VALUE)
    ]
    if spec.attached_flags:
        attached = _alternation(spec.attached_flags)
        passes.extend(
            FlagPass(re.compile(rf"(^|\s|\|)({attached})({value})"), attached=True)
            for value in (DQ_VALUE, SQ_VALUE, ATTACHED_BARE_VALUE)
        )
    return tuple(passes)


def compile_rules(spec: RuleFileSpec) -> RedactionRules:
    """Compile validated rule data into patterns."""
    groups = {name: _tool_pattern(group) for name, group in spec.tool_groups.items()}
    rules = tuple(
        FlagRule(
            name=rule.name,
            unscoped_flags=frozenset(rule.unscoped_flags),
            scope=tuple(groups[group] for group in rule.scope),
            keep=rule.keep,
            passes=_flag_passes(rule),
        )
        for rule in spec.flag_rules
    )
    return RedactionRules(
        flag_rules=rules,
        rule_by_flag={
            flag: rule
            for rule, rule_spec in zip(rules, spec.flag_rules, strict=True)
            for flag in rule_spec.flags
        },
        positional_target_scope=tuple(groups[group] for group in spec.positional_target_scope),
        any_tool=tuple(groups.values()),
        key_rules=spec.key_rules,
    )


def parse_rules(payload: bytes) -> RedactionRules:
    """Validate and compile rule file bytes; fail with a fixed message."""
    try:
        spec = _rule_file(json.loads(payload, object_pairs_hook=_closed_object))
    except ValueError:
        # The message names no rule content; the rule file is reviewed source.
        raise RedactionRulesError("redaction rule file is invalid") from None
    return compile_rules(spec)


def load_rules() -> RedactionRules:
    """Read the packaged rule file."""
    try:
        payload = files(RULES_PACKAGE).joinpath(RULES_RESOURCE).read_bytes()
    except OSError:
        raise RedactionRulesError("redaction rule file is missing") from None
    return parse_rules(payload)


RULES = load_rules()
