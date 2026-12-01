"""Text patterns shared by recursive and shell redaction.

``redaction_rules.json`` holds the command-line flag rules. Keep these
patterns in parity with the TypeScript redaction modules.
"""

from __future__ import annotations

import re

from ._redaction_targets import ImpacketTargetPattern

REDACTED = "[REDACTED]"

# Inline-secret patterns for plain-text strings (command lines, headers,
# query strings, etc.). Mirrors the TypeScript helper so artifacts emitted
# from either language match shape.
_SENSITIVE_KEY_PATTERN = (
    r"(?:pass(?:word|wd|phrase)?|secret|token|credential|"
    r"api[_-]?key|apikey|jwt|bearer|session(?:_id)?|cookie|"
    r"com\.docker\.compose\.config-hash)"
)
# `\S+` would greedily consume trailing quotes/punctuation around the
# secret value (e.g. eat the closing `'` of a curl `-H 'Authorization: ...'`
# header, corrupting downstream diagnostic structure). Stop at quotes
# and whitespace instead.
_VALUE_PATTERN = r"[^\s'\"]+"
AUTHORIZATION_RE = re.compile(
    # `re.IGNORECASE` handles both cases — listing `A-Z` alongside `a-z`
    # is redundant under case-insensitive matching (Sonar S5869).
    rf"(authorization\s*[:=]\s*)(?:([a-z][\w-]*)\s+)?{_VALUE_PATTERN}",
    re.IGNORECASE,
)
# `\b` word-boundaries break on compound names because `_` is a word
# character — `access_token=...` matches neither `\btoken\b` nor
# `\baccess_token\b`. Use alphanumeric-only boundaries so `_`, `-`, and
# punctuation all count as separators.
# Left boundary.
_KEY_LB = r"(?<![a-zA-Z0-9])"
# Right boundary.
_KEY_RB = r"(?![a-zA-Z0-9])"
# A quote can close the key, so a quoted key in text that is not valid JSON
# (truncated JSON, a log prefix, Python dict text) is matched too. A quoted
# value is masked up to its closing quote, also when it holds white space or a
# delimiter; a backslash escapes the next character in it. Another value
# stops at a quote, white space, or a delimiter, so URL query strings and
# shell pairs mask only the value. The replacement keeps the quotes. The
# quoted loops are possessive, as the flag value forms below explain.
SENSITIVE_KV_RE = re.compile(
    rf"({_KEY_LB}{_SENSITIVE_KEY_PATTERN}{_KEY_RB}['\"]?\s*[=:]\s*)"
    r"(?:\"((?:\\.|[^\"\\])++)\"|'((?:\\.|[^'\\])++)'|(['\"]?)([^'\"&\s,;|]+)(['\"]?))",
    re.IGNORECASE,
)


def redact_key_value(match: re.Match[str]) -> str:
    """Mask the value of a sensitive key while keeping its quotes."""
    if match.group(2) is not None:
        return f'{match.group(1)}"{REDACTED}"'
    if match.group(3) is not None:
        return f"{match.group(1)}'{REDACTED}'"
    return f"{match.group(1)}{match.group(4)}{REDACTED}{match.group(6)}"


BARE_BEARER_RE = re.compile(rf"({_KEY_LB}bearer\s+){_VALUE_PATTERN}", re.IGNORECASE)
# `--password value` / `--client-secret value` / `--access-token value`
# style (long CLI flags). The `[\w-]*` prefixes allow compound flag
# names like `--client-secret`; regex backtracking finds the embedded
# sensitive token.
# A match starts only where a run of `[\w-]` characters starts, and group 1
# keeps the run text before its first `--`. A start at a later `--` of the
# same run cannot match when the first `--` does not, so the output is the
# same as for `--[\w-]*...` alone. Without this anchor the regex re-scanned
# the run from every `--` in it, which is quadratic on long dash runs.
# The prefix loop is possessive: it stops at the first `--` and has nothing to
# give back, so CPython keeps no state for each character of a long run (#1846).
CLI_FLAG_RE = re.compile(
    rf"((?<![\w-])(?:\w|-(?!-))*+--[\w-]*{_SENSITIVE_KEY_PATTERN}{_KEY_RB}\s+)"
    rf"{_VALUE_PATTERN}",
    re.IGNORECASE,
)
# Cookie / Set-Cookie header: redact the entire body so multi-segment
# cookies like `Cookie: lang=en; connect.sid=SECRET` are masked in one
# pass instead of leaving later segments intact. Capture the leading and
# trailing quotes (when present) as separate groups so the replacement
# can put them back — otherwise a wrapping `'...'` loses its closing
# quote.
COOKIE_HEADER_RE = re.compile(
    r"((?:set-cookie|cookie)\s*[:=]\s*['\"]?)([^'\"\r\n]+)(['\"]?)",
    re.IGNORECASE,
)
# URL userinfo: `scheme://user:password@host/path`. Preserve user (often
# useful for diagnostics) and mask the password segment.
URL_USERINFO_RE = re.compile(r"(://[^/:@\s]+:)[^@\s]+(@)")
# Match only the delimiters; scanning between them avoids buffering or
# backtracking over arbitrary key data, including an unfinished final block.
_PEM_BEGIN_RE = re.compile(r"-----BEGIN[^-]*-----")
_PEM_END_RE = re.compile(r"-----END[^-]*-----")


def redact_pem_blocks(value: str) -> str:
    """Mask each PEM body through its closing delimiter or the end of input."""
    parts = []
    cursor = 0
    while begin := _PEM_BEGIN_RE.search(value, cursor):
        parts.extend((value[cursor : begin.end()], REDACTED))
        end = _PEM_END_RE.search(value, begin.end())
        if end is None:
            cursor = len(value)
            break
        parts.append(end.group())
        cursor = end.end()
    parts.append(value[cursor:])
    return "".join(parts)


# Recognizes `--<sensitive>` (or compound `--client-secret`,
# `--access-token`) as a standalone token used by array-pair detection
# so adjacent positional values get redacted.
CLI_FLAG_TOKEN_RE = re.compile(
    rf"^--[\w-]*{_SENSITIVE_KEY_PATTERN}{_KEY_RB}$",
    re.IGNORECASE,
)
# Quote-stripped standalone option tokens — `'-p'` → `-p`, `"-U"` → `-U`.
# Runs before the flag rules so a quoted option token still triggers them.
QUOTED_OPTION_TOKEN_RE = re.compile(r"""(['"])(-[A-Za-z][\w-]*)\1""")


def redact_authorization(match: re.Match[str]) -> str:
    """Mask an authorization value while preserving its optional scheme."""
    prefix, scheme = match.group(1), match.group(2)
    if scheme:
        return f"{prefix}{scheme} {REDACTED}"
    return f"{prefix}{REDACTED}"


# Value forms that every flag rule shares. Quoted forms use the unrolled-loop
# pattern `"[^"\\]*(?:\\.[^"\\]*)*"` (not the alternation form
# `(?:[^"\\]|\\.)*`), so the regex engine has no ambiguous backtracking path
# (Sonar S5852). The bare forms are escape-aware: `(?:\\.|[^\s'"\\])+`
# consumes `\<anything>` plus ordinary characters, so `hydra -p correct\ horse`
# is one shell token. An attached bare value cannot start with `=`.
#
# Each loop is possessive. A backslash is consumed only by `\\.` and every
# other character only by the class, so the loops have one parse and the
# possessive form finds the same matches. CPython keeps backtracking state for
# each iteration of a greedy group, about 120 bytes for each character of a
# long value; a possessive loop keeps none (#1846). TypeScript has no
# possessive loops and needs none: V8 keeps no such state.
DQ_VALUE = r'"[^"\\]*+(?:\\.[^"\\]*+)*+"'
SQ_VALUE = r"'[^'\\]*+(?:\\.[^'\\]*+)*+'"
BARE_VALUE = r"(?:\\.|[^\s'\"\\])++"
ATTACHED_BARE_VALUE = r"[^\s='\"](?:\\.|[^\s'\"\\])*+"

# Impacket positional `user:password@host` / `domain/user:password@host`.
# Mirrors impacket's own `parse_target` (`[^@]*` for the password), so the
# bare form can't contain a literal `@`; users with `@`/whitespace in the
# password MUST quote. A token boundary must follow the host so we don't eat
# into the rest of the command line, and a match cannot start in the middle
# of a target token. ``ImpacketTargetPattern`` gives the matches of the
# former regexes in linear time (ARCH-386-01); groups 1/2/3 stay
# user/value/host.
IMPACKET_POSITIONAL_DQUOTE = ImpacketTargetPattern('"')
IMPACKET_POSITIONAL_SQUOTE = ImpacketTargetPattern("'")
IMPACKET_POSITIONAL_BARE = ImpacketTargetPattern("")

URL_PREFIX_RE = re.compile(r"^(?:https?|ftp|ldap|ldaps|smb|smbs)://", re.IGNORECASE)
# ASCII digits only: a port is never written in other scripts, so a value in
# other digits is a password and is masked.
PORT_LIKE_RE = re.compile(r"^\d{1,5}(?:[,-]\d{1,5})*$", re.ASCII)
