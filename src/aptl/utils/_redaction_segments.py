"""Quote-aware shell segmentation and ordered credential substitutions."""

from __future__ import annotations

import bisect
import re
from collections.abc import Callable, Sequence
from functools import partial

from ._redaction_patterns import QUOTED_OPTION_TOKEN_RE
from ._redaction_targets import ImpacketTargetPattern, TargetMatch

type InSegPredicate = Callable[[int], bool]
type MatchLike = re.Match[str] | TargetMatch
# A replacement receives the segment predicate of the current text and a match.
type Replacement = Callable[[InSegPredicate, MatchLike], str]
type SubPattern = re.Pattern[str] | ImpacketTargetPattern
type SegmentTest = tuple[re.Pattern[str], ...]

# The characters that change the quote, escape, or segment state. A newline
# ends a command, as ``;`` does, unless a quote or a backslash hides it.
_SEGMENT_SPECIAL_RE = re.compile(r"[\\'\"|;&\n]")
# The characters that quote removal can drop.
_QUOTE_SYNTAX_RE = re.compile(r"[\\'\"]")


def _ampersand_step(command: str, i: int) -> int:
    """How far past an ``&`` to advance the segment start (0 = not a separator).

    ``2>&1``, ``&>file``, ``<&3`` are redirections, not separators.
    ``&&`` advances by 2, a lone ``&`` (background) by 1.
    """
    prev = command[i - 1] if i > 0 else ""
    nxt = command[i + 1] if i + 1 < len(command) else ""
    if prev in (">", "<") or nxt == ">":
        return 0
    return 2 if nxt == "&" else 1


def _split_top_level_segments(command: str) -> list[tuple[int, int]]:
    """Return ``(start, end)`` half-open ranges for each top-level shell segment.

    Quote- and escape-aware. Multi-character separators (``&&``, ``||``)
    are consumed atomically — the loop skips past the second character
    so the splitter never emits a zero-width range. Any subsequent
    reconstruction (``_unquote_options_in_credential_segments``) can
    re-join the slices with the original separator characters intact;
    the previous ``for ... enumerate`` loop revisited the second ``&``,
    which the reconstructor would emit as a stray ``&`` between segments.

    The scan visits only the characters that can change the state: a
    backslash escapes the next character, also inside quotes, and quotes
    toggle as in the shell. Thus the cost is linear and small on long text.
    """
    segments: list[tuple[int, int]] = []
    start = 0
    quotes = _ShellQuotes()
    next_free = 0
    for match in _SEGMENT_SPECIAL_RE.finditer(command):
        i = match.start()
        if i < next_free:
            continue
        if command[i] == "\\":
            next_free = i + 2
            continue
        if quotes.consumes(command[i]):
            continue
        advance = _separator_advance(command, i)
        if advance:
            segments.append((start, i))
            start = next_free = i + advance
    segments.append((start, len(command)))
    return segments


class _ShellQuotes:
    """Single- and double-quote state of a shell command."""

    def __init__(self) -> None:
        self.single = False
        self.double = False

    def toggles(self, ch: str) -> bool:
        """Toggle on a quote that is shell syntax; whether ``ch`` toggled."""
        if ch == "'" and not self.double:
            self.single = not self.single
            return True
        if ch == '"' and not self.single:
            self.double = not self.double
            return True
        return False

    def consumes(self, ch: str) -> bool:
        """Toggle on a quote; whether ``ch`` is a quote or quoted text."""
        return self.toggles(ch) or self.single or self.double


def _separator_advance(command: str, i: int) -> int:
    """How far a top-level separator at ``i`` moves the segment start (0 = none)."""
    if command[i] in "|;\n":
        return 1
    return _ampersand_step(command, i)


def _shell_unquoted(text: str) -> str:
    """Return ``text`` without its shell quotes and escape backslashes.

    The quote model is the model of :func:`_split_top_level_segments`: a
    backslash escapes the next character, also inside quotes, and a quote
    toggles unless the other quote is open. The result serves only tool
    classification, because a shell runs ``"nxc"`` and ``h"yd"ra`` as the
    tools they name. The scan visits only quotes and backslashes.
    """
    parts: list[str] = []
    quotes = _ShellQuotes()
    cursor = 0
    next_free = 0
    for match in _QUOTE_SYNTAX_RE.finditer(text):
        i = match.start()
        if i < next_free:
            continue
        if text[i] == "\\":
            parts.append(text[cursor:i])
            cursor = i + 1
            next_free = i + 2
        elif quotes.toggles(text[i]):
            parts.append(text[cursor:i])
            cursor = i + 1
    parts.append(text[cursor:])
    return "".join(parts)


def segment_hits(text: str, segment_test: SegmentTest) -> bool:
    """Whether any tool-group pattern of ``segment_test`` names a tool in ``text``.

    The patterns test the source text and its text after quote removal, so
    a quoted program name selects its group too.
    """
    if any(test.search(text) for test in segment_test):
        return True
    if not _QUOTE_SYNTAX_RE.search(text):
        return False
    unquoted = _shell_unquoted(text)
    return any(test.search(unquoted) for test in segment_test)


def _segment_predicate(
    command: str, segment_test: SegmentTest, context: str = ""
) -> InSegPredicate:
    """Build an ``offset -> bool`` predicate over precomputed segments.

    ``segment_test`` holds one pattern for each tool group of a scope; a
    segment matches when any of them matches. ``context`` is the leading
    token of the command that ``command`` is an argument of, for example the
    tool of an argv list. When it names a tool of the scope, every segment
    matches.
    """
    segments = _split_top_level_segments(command)
    context_hit = bool(context) and segment_hits(context, segment_test)
    flags = [
        context_hit or segment_hits(command[s:e], segment_test)
        for s, e in segments
    ]

    starts = [s for s, _ in segments]

    def in_flagged_segment(offset: int) -> bool:
        """Whether the offset belongs to a credential-bearing segment."""
        idx = bisect.bisect_right(starts, offset) - 1
        return idx >= 0 and offset < segments[idx][1] and flags[idx]

    return in_flagged_segment


def unquote_options_in_credential_segments(
    command: str, segment_test: SegmentTest, context: str = ""
) -> str:
    """Strip surrounding quotes from ``'-X'`` / ``"-X"`` option tokens —
    but only inside segments that ``segment_test`` matches.

    A global strip would change arbitrary data: ``echo '-p' hunter2`` would
    become ``echo -p hunter2``, and the ``-p`` rule would then mask the
    trailing word. With the strip scoped to credential tool segments,
    ``hydra '-p' hunter2`` still triggers the rule and other text stays
    intact. ``context`` has the meaning that :func:`_segment_predicate`
    gives it.
    """
    if "'" not in command and '"' not in command:
        # Cheap fast path; most commands have no quotes.
        return command
    segments = _split_top_level_segments(command)
    context_hit = bool(context) and segment_hits(context, segment_test)
    out_parts: list[str] = []
    last_end = 0
    for s, e in segments:
        if s > last_end:
            # Preserve the separator characters (``&&``/``||``/``;``/``|``/``&``/newline).
            out_parts.append(command[last_end:s])
        seg = command[s:e]
        if context_hit or segment_hits(seg, segment_test):
            seg = QUOTED_OPTION_TOKEN_RE.sub(r"\2", seg)
        out_parts.append(seg)
        last_end = e
    if last_end < len(command):
        out_parts.append(command[last_end:])
    return "".join(out_parts)


def segment_aware_sub_chain(
    command: str,
    segment_test: SegmentTest,
    passes: Sequence[tuple[SubPattern, Replacement]],
    context: str = "",
) -> str:
    """Run a sequence of segment-aware substitutions safely.

    Each pass builds the segment predicate from the *current* text. A
    replacement can change the text length, so offsets from an earlier text
    could put a later match in the wrong segment. ``sub``'s own callback
    offsets are consistent within a single call, so this is sufficient.

    ``passes`` is a list of ``(pattern, replacement)``; ``sub`` calls
    ``replacement(in_seg, match)`` for each match. ``context`` has the
    meaning that :func:`_segment_predicate` gives it.
    """
    out = command
    scanned: str | None = None
    in_seg: InSegPredicate = _lazy_segment_predicate("", segment_test, context)
    for pattern, replacement in passes:
        # The predicate is a function of the text alone: build it again only
        # after a pass changed the text.
        if out is not scanned:
            in_seg = _lazy_segment_predicate(out, segment_test, context)
            scanned = out
        out = pattern.sub(partial(replacement, in_seg), out)
    return out


def _lazy_segment_predicate(
    command: str, segment_test: SegmentTest, context: str
) -> InSegPredicate:
    """Return :func:`_segment_predicate` built at its first call.

    Most text has no flag match, so no segment scan is necessary.
    """
    built: list[InSegPredicate] = []

    def in_seg(offset: int) -> bool:
        """Whether the offset belongs to a credential-bearing segment."""
        if not built:
            built.append(_segment_predicate(command, segment_test, context))
        return built[0](offset)

    return in_seg
