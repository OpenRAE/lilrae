"""Apply the shared command-line flag rules to shell text and argv lists.

The same flag means different things to different tools: ``-p`` is a port to
nmap but a password to hydra; ``-H`` is an HTTP header to curl but an NTLM
hash to crackmapexec; ``-w`` is a wordlist to hydra but an LDAP bind password
to ldapsearch. So each rule is scoped per shell segment: the command splits on
top-level ``&&``/``||``/``;``/``|``/``&`` and newlines, and a flag value is
masked only by the rule decision for the segment that holds it. ``redaction_rules.json``
holds the rules. Keep this engine in parity with ``redaction-commands.ts``.
"""

from __future__ import annotations

import operator
from collections.abc import Callable
from functools import partial

from ._redaction_patterns import (
    IMPACKET_POSITIONAL_BARE,
    IMPACKET_POSITIONAL_DQUOTE,
    IMPACKET_POSITIONAL_SQUOTE,
    PORT_LIKE_RE,
    REDACTED,
    URL_PREFIX_RE,
)
from ._redaction_rules import RULES, FlagRule, KeepCondition
from ._redaction_segments import (
    InSegPredicate,
    MatchLike,
    segment_aware_sub_chain,
    segment_hits,
    unquote_options_in_credential_segments,
)

type ScopeTest = Callable[[], bool]


def strip_quotes(value: str) -> str:
    """Remove a matching pair of surrounding shell quotes."""
    if len(value) >= 2 and value[0] == value[-1] and value[0] in "\"'":
        return value[1:-1]
    return value


def is_port_like(stripped: str) -> bool:
    """Comma- or hyphen-separated digit groups (each ≤ 5 digits) — a port spec."""
    return bool(PORT_LIKE_RE.fullmatch(stripped))


def is_credential_pair(value: str) -> bool:
    """Recognize a Basic ``user:pass`` or Samba ``user%pass`` pair, not a URL."""
    stripped = strip_quotes(value)
    # URLs such as a sqlmap target are not credential pairs.
    if URL_PREFIX_RE.match(stripped):
        return False
    return "%" in stripped or ":" in stripped


def _keep_outside_scope(_value: str, scoped: ScopeTest) -> bool:
    """Keep every value outside the rule scope."""
    return not scoped()


def _keep_port_outside_scope(value: str, scoped: ScopeTest) -> bool:
    """Keep a port spec outside the rule scope; numeric passwords are common."""
    return not scoped() and is_port_like(strip_quotes(value))


def _keep_non_pair_or_outside_scope(value: str, scoped: ScopeTest) -> bool:
    """Keep a bare user name, and every value outside the rule scope."""
    return not is_credential_pair(value) or not scoped()


_KEEP: dict[KeepCondition, Callable[[str, ScopeTest], bool]] = {
    KeepCondition.OUTSIDE_SCOPE: _keep_outside_scope,
    KeepCondition.PORT_OUTSIDE_SCOPE: _keep_port_outside_scope,
    KeepCondition.NON_PAIR_OR_OUTSIDE_SCOPE: _keep_non_pair_or_outside_scope,
}


def _in_rule_scope(rule: FlagRule, flag: str, in_scope: ScopeTest) -> bool:
    """An unscoped flag is in scope everywhere; others need a scoped context."""
    return flag in rule.unscoped_flags or in_scope()


def flag_value_kept(rule: FlagRule, flag: str, value: str, in_scope: ScopeTest) -> bool:
    """Return whether ``rule`` keeps the value of ``flag`` visible.

    ``in_scope`` tells whether the context names a tool of the rule scope.
    It runs only when the keep condition needs it.
    """
    return _KEEP[rule.keep](value, partial(_in_rule_scope, rule, flag, in_scope))


def _mask_flag_value(
    rule: FlagRule, attached: bool, in_seg: InSegPredicate, match: MatchLike
) -> str:
    """Mask the value of a rule flag; keep the lead, the flag, and the separator."""
    lead, flag = match.group(1), match.group(2)
    value = match.group(3 if attached else 4)
    if flag_value_kept(rule, flag, value, partial(in_seg, match.start())):
        return match.group(0)
    separator = " " if attached else match.group(3)
    return f"{lead}{flag}{separator}{REDACTED}"


def apply_flag_rule(rule: FlagRule, command: str, context: str = "") -> str:
    """Run the passes of one flag rule over ``command``."""
    passes = [
        (flag_pass.pattern, partial(_mask_flag_value, rule, flag_pass.attached))
        for flag_pass in rule.passes
    ]
    return segment_aware_sub_chain(command, rule.scope, passes, context)


def _mask_positional_target(in_seg: InSegPredicate, match: MatchLike) -> str:
    """Mask the password of a ``user:password@host`` target; keep user and host."""
    if not in_seg(match.start()):
        return match.group(0)
    return f"{match.group(1)}:{REDACTED}@{match.group(3)}"


_POSITIONAL_PASSES = tuple(
    (pattern, _mask_positional_target)
    for pattern in (
        IMPACKET_POSITIONAL_DQUOTE,
        IMPACKET_POSITIONAL_SQUOTE,
        IMPACKET_POSITIONAL_BARE,
    )
)


def redact_positional_targets(command: str, context: str = "") -> str:
    """Mask positional target passwords in segments of the target tools.

    ``psexec.py corp/alice:pw@dc`` keeps ``corp/alice`` and ``@dc`` for SIEM
    correlation. A ``user:token@host`` outside those segments stays.
    """
    return segment_aware_sub_chain(
        command, RULES.positional_target_scope, _POSITIONAL_PASSES, context
    )


def redact_command_flags(value: str, context: str = "") -> str:
    """Apply the scoped option unquote, each flag rule, then positional targets.

    Runs after the simple key/value patterns so the cheaper shapes have first
    claim on overlapping inputs (matches ``redaction.ts``'s order). The
    unquote turns ``'-X'``/``"-X"`` option tokens into ``-X`` only within
    credential tool segments, so ``hydra '-p' hunter2`` still triggers the
    ``-p`` rule while ``echo '-p' hunter2`` stays verbatim. ``context`` is
    the leading token of the command that ``value`` is an argument of, for
    example the tool of an argv list; it scopes every shell segment.
    """
    out = unquote_options_in_credential_segments(value, RULES.any_tool, context)
    for rule in RULES.flag_rules:
        out = apply_flag_rule(rule, out, context)
    return redact_positional_targets(out, context)


def argv_scope(leading: object) -> frozenset[str]:
    """Return the names of the rules whose scope the argv leading token names."""
    if not isinstance(leading, str) or not leading:
        return frozenset()
    return frozenset(
        rule.name for rule in RULES.flag_rules if segment_hits(leading, rule.scope)
    )


def argv_flag_value_masked(flag: str, value: str, scope: frozenset[str]) -> bool:
    """Return whether the argv element ``value`` after ``flag`` is masked.

    An argv ``[flag, value]`` pair gets the result that ``flag value`` gets in
    a shell segment of the leading tool.
    """
    rule = RULES.rule_by_flag.get(flag)
    return rule is not None and not flag_value_kept(
        rule, flag, value, partial(operator.contains, scope, rule.name)
    )
