"""Load, validate, and compile the shared command-line flag rules.

``redaction_rules.json`` is the one rule source for the Python and TypeScript
redactors. Each language validates it and builds its own patterns from it.
Mirror a change to the schema or the pattern shapes in ``redaction-rules.ts``.
"""

from __future__ import annotations

import re
from collections.abc import Iterable, Mapping
from dataclasses import dataclass
from enum import StrEnum
from importlib.resources import files
from typing import Annotated, Literal, Self

from pydantic import BaseModel, ConfigDict, Field, StringConstraints, model_validator

from ._redaction_patterns import ATTACHED_BARE_VALUE, BARE_VALUE, DQ_VALUE, SQ_VALUE
from .strict_json import model_validate_json_strict

RULES_PACKAGE = "aptl.utils"
RULES_RESOURCE = "redaction_rules.json"

type _Name = Annotated[str, StringConstraints(pattern=r"^[a-z][a-z0-9_]*$")]
type _ToolName = Annotated[str, StringConstraints(pattern=r"^[a-z0-9][a-z0-9._-]*$")]
type _Flag = Annotated[str, StringConstraints(pattern=r"^--?[A-Za-z][A-Za-z0-9-]*$")]


class RedactionRulesError(RuntimeError):
    """The flag rule file is missing or invalid; redaction cannot start."""


class KeepCondition(StrEnum):
    """When a flag rule keeps a value visible."""

    OUTSIDE_SCOPE = "outside_scope"
    PORT_OUTSIDE_SCOPE = "port_outside_scope"
    NON_PAIR_OR_OUTSIDE_SCOPE = "non_pair_or_outside_scope"


class _RuleModel(BaseModel):
    model_config = ConfigDict(extra="forbid", frozen=True, strict=True)


class ToolGroupSpec(_RuleModel):
    """Tool names and name prefixes that one tool group matches."""

    names: tuple[_ToolName, ...]
    prefixes: tuple[_ToolName, ...]

    @model_validator(mode="after")
    def _has_tools(self) -> Self:
        """Reject a group that can match no tool."""
        if not self.names and not self.prefixes:
            raise ValueError("a tool group needs a name or a prefix")
        return self


class FlagRuleSpec(_RuleModel):
    """One flag rule: spellings, tool scope, and keep condition."""

    name: _Name
    flags: tuple[_Flag, ...] = Field(min_length=1)
    attached_flags: tuple[_Flag, ...]
    scope: tuple[_Name, ...] = Field(min_length=1)
    unscoped_flags: tuple[_Flag, ...]
    keep: KeepCondition

    @model_validator(mode="after")
    def _flag_subsets(self) -> Self:
        """Require unique flags and attached or unscoped flags from ``flags``."""
        flags = set(self.flags)
        if len(flags) != len(self.flags):
            raise ValueError("a rule lists a flag twice")
        if not flags.issuperset((*self.attached_flags, *self.unscoped_flags)):
            raise ValueError("attached and unscoped flags must be rule flags")
        return self


class RuleFileSpec(_RuleModel):
    """The rule file document."""

    format: Literal["lilrae.redaction-rules/v1"]
    tool_groups: dict[_Name, ToolGroupSpec]
    flag_rules: tuple[FlagRuleSpec, ...] = Field(min_length=1)
    positional_target_scope: tuple[_Name, ...] = Field(min_length=1)

    @model_validator(mode="after")
    def _references(self) -> Self:
        """Require known tool groups, unique rule names, and unique flags."""
        scopes = (self.positional_target_scope, *(rule.scope for rule in self.flag_rules))
        if any(group not in self.tool_groups for scope in scopes for group in scope):
            raise ValueError("a scope names an unknown tool group")
        names = [rule.name for rule in self.flag_rules]
        flags = [flag for rule in self.flag_rules for flag in rule.flags]
        if len(set(names)) != len(names) or len(set(flags)) != len(flags):
            raise ValueError("rule names and flags must be unique")
        return self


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
    )


def parse_rules(payload: bytes) -> RedactionRules:
    """Validate and compile rule file bytes; fail with a fixed message."""
    try:
        spec = model_validate_json_strict(RuleFileSpec, payload)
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
