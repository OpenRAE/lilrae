/** Text patterns for shell redaction; mirror Python's pattern module. */
import { ImpacketTargetPattern } from './redaction-targets.js';

export const REDACTED = '[REDACTED]';

export const QUOTED_OPTION_TOKEN_RE = /(['"])(-[A-Za-z][\w-]*)\1/g;

// Value forms that every flag rule shares. `redaction_rules.json` holds the
// flags and tool scopes; `redaction-rules.ts` builds one pattern per value
// form. The escape-aware bare alternative `(?:\\.|[^\s'"\\])+` consumes
// `\<anything>` plus ordinary non-whitespace non-quote characters, so
// `hydra -p correct\ horse` is a single shell token. The quoted forms run
// before the bare form, so the bare form cannot eat the surrounding quotes.
// An attached bare value cannot start with `=`.
export const DQ_VALUE = String.raw`"(?:[^"\\]|\\.)*"`;
export const SQ_VALUE = String.raw`'(?:[^'\\]|\\.)*'`;
export const BARE_VALUE = String.raw`(?:\\.|[^\s'"\\])+`;
export const ATTACHED_BARE_VALUE = String.raw`[^\s='"](?:\\.|[^\s'"\\])*`;

export const URL_PREFIX_RE = /^(?:https?|ftp|ldap|ldaps|smb|smbs):\/\//i;

// Impacket family accepts a positional `user:password@host` (or
// `domain/user:password@host`) shape. The shared key/value redactors
// don't catch it because it's not a flag. Mask the password segment
// while preserving user@host context for SIEM correlation. Only fire
// when the segment contains an impacket-family tool token.
//
// Real Windows / domain passwords commonly contain `:`, `@`, and
// whitespace. Match three forms:
//   - bare:    `user:VALUE@host`            — VALUE is non-`@`,
//              non-whitespace chars (with backslash-escapes); aligns
//              with impacket's own `parse_target`, which uses `[^@]*`
//              for the password and therefore can't accept literal
//              `@` in unquoted form either. Users with `@` or
//              whitespace in passwords MUST quote.
//   - dquot:   `user:"VALUE"@host`          — quoted value (any char).
//   - squot:   `user:'VALUE'@host`          — single-quoted.
// `ImpacketTargetPattern` gives the matches of the former lookbehind regexes
// in linear time (ARCH-386-01); the replacer still receives user, value,
// host, and offset in the order of the regex groups.
export const IMPACKET_POSITIONAL_DQUOTE = new ImpacketTargetPattern('"');
export const IMPACKET_POSITIONAL_SQUOTE = new ImpacketTargetPattern("'");
export const IMPACKET_POSITIONAL_BARE = new ImpacketTargetPattern('');
