/**
 * Linear matcher for impacket positional `user:password@host` targets.
 *
 * It finds the matches of these patterns, in the order that `String.replace`
 * with a global regex finds them:
 *
 *   (?<![\w\\/.:@-])([\w\\/.-]+):"([^"\\]*(?:\\.[^"\\]*)*)"@([\w.-]+)(?=\s|$|[;|&])
 *   (?<![\w\\/.:@-])([\w\\/.-]+):'([^'\\]*(?:\\.[^'\\]*)*)'@([\w.-]+)(?=\s|$|[;|&])
 *   (?<![\w\\/.:@-])([\w\\/.-]+):((?:\\.|[^\\@\s])+)@([\w.-]+)(?=\s|$|[;|&])
 *
 * The regex engine scanned the value again from each candidate start, which
 * is quadratic on text such as `u:x!u:x!...`. Each part of a target here has
 * one possible extent, so the scan reuses its last value scan and the host
 * result of each `@`, and stays linear. Mirrors `_redaction_targets.py`.
 */

/**
 * The extent of the last value scan of one matcher pass. A value starts after
 * a colon or an opening quote, never after a backslash. Thus a scan that
 * covered a later value start landed on it, and the value from that start has
 * the same end. One record keeps the memory constant on a long value.
 */
interface ValueScan {
  start: number;
  reach: number;
  end: number;
}

/** The groups of one target, as a regex match gives them to a replacer. */
export interface TargetMatch {
  match: string;
  user: string;
  value: string;
  host: string;
  offset: number;
}

// JavaScript `\w` without the `u` flag is ASCII, as in the former regexes.
const WORD = /\w/;
const SPACE = /\s/;
const LINE_TERMINATORS = '\n\r\u2028\u2029';

function isUser(ch: string): boolean {
  return WORD.test(ch) || String.raw`\/.-`.includes(ch);
}

function isHost(ch: string): boolean {
  return WORD.test(ch) || '.-'.includes(ch);
}

/** The lookahead `(?=\s|$|[;|&])` after the host. */
/** Return the end of the host after the `@` at `at`, or null when no host that ends a target follows. */
function hostEndAt(text: string, at: number): number | null {
  let end = at + 1;
  while (end < text.length && isHost(text[end])) end += 1;
  return end === at + 1 || !endsTarget(text, end) ? null : end;
}

function endsTarget(text: string, index: number): boolean {
  return index === text.length || SPACE.test(text[index]) || ';|&'.includes(text[index]);
}

/** One value form of an impacket positional target: `"`, `'`, or bare (``). */
export class ImpacketTargetPattern {
  constructor(private readonly quote: string) {}

  /** Replace each match as `String.replace` with a global regex does. */
  replace(text: string, replacer: (target: TargetMatch) => string): string {
    const parts: string[] = [];
    let cursor = 0;
    for (const target of this.matches(text)) {
      parts.push(text.slice(cursor, target.offset), replacer(target));
      cursor = target.offset + target.match.length;
    }
    parts.push(text.slice(cursor));
    return parts.join('');
  }

  private matches(text: string): TargetMatch[] {
    const found: TargetMatch[] = [];
    const scan: ValueScan = { start: -1, reach: -2, end: -1 };
    const hosts = new Map<number, number | null>();
    let index = 0;
    while (index < text.length) {
      // The lookbehind rejects a start after a user character, so only the
      // first character of a run of user characters can start.
      const previous = index > 0 ? text[index - 1] : '';
      if (!isUser(text[index]) || (previous !== '' && (isUser(previous) || ':@'.includes(previous)))) {
        index += 1;
        continue;
      }
      let userEnd = index;
      while (userEnd < text.length && isUser(text[userEnd])) userEnd += 1;
      const target = this.matchAt(text, index, userEnd, scan, hosts);
      if (target === null) {
        index = userEnd;
      } else {
        found.push(target);
        index = target.offset + target.match.length;
      }
    }
    return found;
  }

  /**
   * Return the target that starts at `start`, if one does. `hosts` keeps the
   * host result of each `@`, also a rejection, so that many candidates that
   * reach the same `@` scan its host once.
   */
  private matchAt(
    text: string,
    start: number,
    userEnd: number,
    scan: ValueScan,
    hosts: Map<number, number | null>,
  ): TargetMatch | null {
    if (text[userEnd] !== ':') return null;
    let valueStart: number;
    let valueEnd: number;
    let at: number;
    if (this.quote === '') {
      valueStart = userEnd + 1;
      valueEnd = this.valueEnd(text, valueStart, scan);
      if (valueEnd === valueStart) return null;
      at = valueEnd;
    } else {
      valueStart = userEnd + 2;
      if (text[userEnd + 1] !== this.quote) return null;
      valueEnd = this.valueEnd(text, valueStart, scan);
      if (valueEnd < 0) return null;
      at = valueEnd + 1;
    }
    if (text[at] !== '@') return null;
    if (!hosts.has(at)) hosts.set(at, hostEndAt(text, at));
    const hostEnd = hosts.get(at);
    if (hostEnd === null || hostEnd === undefined) return null;
    return {
      match: text.slice(start, hostEnd),
      user: text.slice(start, userEnd),
      value: text.slice(valueStart, valueEnd),
      host: text.slice(at + 1, hostEnd),
      offset: start,
    };
  }

  /**
   * Return where the value that starts at `start` stops. A quoted value stops
   * at its closing quote, or at -1 when it has none. A bare value stops before
   * `@`, white space, or a backslash with no escaped character. A start that
   * the last scan covered reuses its end, so a later candidate does not scan
   * the same characters again.
   */
  private valueEnd(text: string, start: number, scan: ValueScan): number {
    if (scan.start <= start && start <= scan.reach) return scan.end;
    let index = start;
    let step = this.step(text, index);
    while (step > 0) {
      index += step;
      step = this.step(text, index);
    }
    scan.start = start;
    scan.reach = index;
    scan.end = step === 0 ? index : -1;
    return scan.end;
  }
  private step(text: string, index: number): number {
    if (index >= text.length) return this.quote === '' ? 0 : -1;
    const ch = text[index];
    if (ch === '\\') {
      // `.` matches no line terminator: \n, \r, U+2028, or U+2029.
      if (index + 1 < text.length && !LINE_TERMINATORS.includes(text[index + 1])) return 2;
      return this.quote === '' ? 0 : -1;
    }
    if (this.quote !== '') return ch === this.quote ? 0 : 1;
    return ch === '@' || SPACE.test(ch) ? 0 : 1;
  }
}
