"""Linear matcher for impacket positional ``user:password@host`` targets.

It finds the matches of these patterns, in the order that ``re.sub`` finds
them::

    (?<![\\w\\\\/.:@-])([\\w\\\\/.-]+):"([^"\\\\]*(?:\\\\.[^"\\\\]*)*)"@([\\w.-]+)(?=\\s|$|[;|&])
    (?<![\\w\\\\/.:@-])([\\w\\\\/.-]+):'([^'\\\\]*(?:\\\\.[^'\\\\]*)*)'@([\\w.-]+)(?=\\s|$|[;|&])
    (?<![\\w\\\\/.:@-])([\\w\\\\/.-]+):((?:\\\\.|[^\\\\@\\s])+)@([\\w.-]+)(?=\\s|$|[;|&])

The regex engine scanned the value again from each candidate start, which is
quadratic on text such as ``u:x!u:x!...``. Each part of a target here has one
possible extent, so the scan reuses its last value scan and the host result of
each ``@``, and stays linear. Mirror any change in ``redaction-targets.ts``.
"""

from __future__ import annotations

from collections.abc import Callable
import re

# A whole run of user characters, then a colon. The lookbehind keeps each run
# to one attempt, so the scan is linear.
_USER_RUN_RE = re.compile(r"(?<![\w\\/.-])[\w\\/.-]+:")


def _is_word(ch: str) -> bool:
    """Python ``\\w`` for a str pattern."""
    return ch.isalnum() or ch == "_"


def _is_host(ch: str) -> bool:
    """A character of the host part, ``[\\w.-]``."""
    return _is_word(ch) or ch in ".-"


def _host_end(text: str, at: int) -> int | None:
    """Return the end of the host after ``@`` at ``at``, if a boundary follows it."""
    end = at + 1
    while end < len(text) and _is_host(text[end]):
        end += 1
    return end if end > at + 1 and _ends_target(text, end) else None


def _ends_target(text: str, index: int) -> bool:
    """The lookahead ``(?=\\s|$|[;|&])`` after the host."""
    return index == len(text) or text[index].isspace() or text[index] in ";|&"


class _TargetMatch:
    """The parts of ``re.Match`` that the redaction replacers read."""

    def __init__(self, text: str, spans: tuple[tuple[int, int], ...]) -> None:
        self._text = text
        self._spans = spans

    def start(self) -> int:
        """Index of the first character of the match."""
        return self._spans[0][0]

    def end(self) -> int:
        """Index after the last character of the match."""
        return self._spans[0][1]

    def group(self, index: int = 0) -> str:
        """Text of the match (0), the user (1), the value (2), or the host (3)."""
        start, end = self._spans[index]
        return self._text[start:end]


class _ValueScan:
    """The extent of the last value scan of one matcher pass.

    A value starts after a colon or an opening quote, never after a
    backslash. Thus a scan that covered a later value start landed on it, and
    the value from that start has the same end. One record keeps the memory
    constant on a long value.
    """

    def __init__(self) -> None:
        self.start = -1
        self.reach = -2
        self.end = -1


class ImpacketTargetPattern:
    """One value form of an impacket positional target: ``"``, ``'``, or bare."""

    def __init__(self, quote: str) -> None:
        self._quote = quote
        # A quoted value with no closing quote fails; a bare value just stops.
        self._no_unit = -1 if quote else 0

    def sub(self, repl: Callable[[_TargetMatch], str], text: str) -> str:
        """Replace each match as ``re.Pattern.sub`` with a callable does."""
        parts: list[str] = []
        cursor = 0
        for match in self._matches(text):
            parts.append(text[cursor : match.start()])
            parts.append(repl(match))
            cursor = match.end()
        parts.append(text[cursor:])
        return "".join(parts)

    def _matches(self, text: str) -> list[_TargetMatch]:
        """Return the matches that do not overlap, from left to right."""
        matches: list[_TargetMatch] = []
        scan = _ValueScan()
        hosts: dict[int, int | None] = {}
        cursor = 0
        # A target starts where a run of user characters starts, and a colon
        # ends the run. The lookbehind of the former regex also rejects a
        # start after ``:`` or ``@``.
        for candidate in _USER_RUN_RE.finditer(text):
            start = candidate.start()
            if start < cursor or (start and text[start - 1] in ":@"):
                continue
            match = self._match_at(text, start, candidate.end() - 1, scan, hosts)
            if match is not None:
                matches.append(match)
                cursor = match.end()
        return matches

    def _match_at(
        self,
        text: str,
        start: int,
        user_end: int,
        scan: _ValueScan,
        hosts: dict[int, int | None],
    ) -> _TargetMatch | None:
        """Return the target that starts at ``start``, if one does.

        ``hosts`` keeps the host result of each ``@``, also a rejection, so
        that many candidates that reach the same ``@`` scan its host once.
        """
        value = self._value_span(text, user_end, scan)
        host_end = None
        if value is not None:
            at = value[2]
            if at not in hosts:
                hosts[at] = _host_end(text, at)
            host_end = hosts[at]
        if value is None or host_end is None:
            return None
        spans = ((start, host_end), (start, user_end), value[:2], (value[2] + 1, host_end))
        return _TargetMatch(text, spans)

    def _value_span(
        self, text: str, user_end: int, scan: _ValueScan
    ) -> tuple[int, int, int] | None:
        """Return the value start, the value end, and the index of ``@``."""
        opening = text[user_end + 1 : user_end + 1 + len(self._quote)]
        if text[user_end : user_end + 1] != ":" or opening != self._quote:
            return None
        value_start = user_end + 1 + len(self._quote)
        value_end = self._value_end(text, value_start, scan)
        at = value_end + len(self._quote)
        empty_bare = not self._quote and value_end == value_start
        if value_end < 0 or empty_bare or text[at : at + 1] != "@":
            return None
        return value_start, value_end, at

    def _value_end(self, text: str, start: int, scan: _ValueScan) -> int:
        """Return where the value that starts at ``start`` stops.

        A quoted value stops at its closing quote, or at -1 when it has none.
        A bare value stops before ``@``, white space, or a backslash with no
        escaped character. A start that the last scan covered reuses its end,
        so a later candidate does not scan the same characters again.
        """
        if scan.start <= start <= scan.reach:
            return scan.end
        index = start
        step = self._step(text, index)
        while step > 0:
            index += step
            step = self._step(text, index)
        scan.start, scan.reach = start, index
        scan.end = index if step == 0 else -1
        return scan.end

    def _step(self, text: str, index: int) -> int:
        """Characters that one value unit at ``index`` holds; 0 stops, -1 fails."""
        if index >= len(text):
            return self._no_unit
        ch = text[index]
        if ch == "\\":
            escaped = index + 1 < len(text) and text[index + 1] != "\n"
            return 2 if escaped else self._no_unit
        stops = ch == (self._quote or "@") or (not self._quote and ch.isspace())
        return 0 if stops else 1
