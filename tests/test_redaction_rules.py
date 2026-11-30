"""Validation of the shared command-line flag rule file (issue #1512).

The redaction suites define what the rules mask. These tests pin the rule
file contract: an invalid file stops import with a fixed message.
"""

import copy
import json
from importlib.resources import files

import pytest

from aptl.utils._redaction_rules import RedactionRulesError, parse_rules

_SOURCE = files("aptl.utils").joinpath("redaction_rules.json").read_bytes()
_DOCUMENT = json.loads(_SOURCE)


def _encode(document: dict) -> bytes:
    return json.dumps(document).encode()


def _mutated(change) -> bytes:
    document = copy.deepcopy(_DOCUMENT)
    change(document)
    return _encode(document)


def test_packaged_key_rules_hold_the_classification_tables():
    keys = parse_rules(_SOURCE).key_rules
    assert "passed" in keys.safe_names
    assert "key" in keys.sensitive_tokens
    assert keys.usage_record.names == frozenset({"tokens"})
    assert keys.usage_record.cache_member not in keys.usage_record.counts


def test_packaged_rule_file_compiles_every_rule():
    rules = parse_rules(_SOURCE)
    assert [rule.name for rule in rules.flag_rules] == [
        "short_password",
        "ntlm_hash",
        "ntlm_hashes",
        "ldap_password",
        "basic_auth_user",
    ]
    assert set(rules.rule_by_flag) == {"-p", "-H", "-hashes", "--hashes", "-w", "--user", "-u", "-U"}


def test_rule_file_is_canonical_json_without_duplicate_keys():
    def reject_duplicates(pairs):
        keys = [key for key, _ in pairs]
        assert len(keys) == len(set(keys))
        return dict(pairs)

    json.loads(_SOURCE, object_pairs_hook=reject_duplicates)


@pytest.mark.parametrize(
    "change",
    [
        pytest.param(lambda d: d.pop("format"), id="missing-format"),
        pytest.param(lambda d: d.update(format="lilrae.redaction-rules/v2"), id="unknown-format"),
        pytest.param(lambda d: d.update(extra=True), id="unknown-field"),
        pytest.param(lambda d: d["flag_rules"][0].update(keep="never"), id="unknown-keep"),
        pytest.param(lambda d: d["flag_rules"][0].update(scope=["nope"]), id="unknown-scope-group"),
        pytest.param(lambda d: d.update(positional_target_scope=["nope"]), id="unknown-positional-group"),
        pytest.param(lambda d: d["flag_rules"][1].update(flags=["-p"], attached_flags=[]), id="flag-in-two-rules"),
        pytest.param(lambda d: d["flag_rules"][1].update(name="short_password"), id="duplicate-rule-name"),
        pytest.param(lambda d: d["flag_rules"][0].update(attached_flags=["-x"]), id="attached-not-a-flag"),
        pytest.param(lambda d: d["flag_rules"][0].update(unscoped_flags=["-x"]), id="unscoped-not-a-flag"),
        pytest.param(lambda d: d["flag_rules"][0].update(flags=["-p", "-p"]), id="flag-listed-twice"),
        pytest.param(lambda d: d["flag_rules"][0].update(flags=[]), id="no-flags"),
        pytest.param(lambda d: d["flag_rules"][0].update(flags=["p"]), id="flag-without-dash"),
        pytest.param(lambda d: d["tool_groups"]["ldap"].update(names=[]), id="empty-tool-group"),
        pytest.param(lambda d: d["tool_groups"]["ldap"].update(names=["LDAPSEARCH"]), id="tool-name-case"),
        pytest.param(lambda d: d["flag_rules"][0].update(keep=1), id="keep-not-a-string"),
        pytest.param(lambda d: d.update(tool_groups=[]), id="tool-groups-not-an-object"),
        pytest.param(lambda d: d.update(flag_rules=[]), id="no-flag-rules"),
        pytest.param(lambda d: d.pop("key_rules"), id="missing-key-rules"),
        pytest.param(lambda d: d["key_rules"].update(sensitive_tokens=[]), id="no-sensitive-tokens"),
        pytest.param(lambda d: d["key_rules"].update(safe_names=["Key_Path"]), id="key-name-case"),
        pytest.param(
            lambda d: d["key_rules"]["usage_record"].update(cache_member="input"),
            id="usage-cache-member-is-a-count",
        ),
        pytest.param(lambda d: d["key_rules"]["usage_record"].pop("names"), id="usage-missing-names"),
    ],
)
def test_invalid_rule_file_fails_with_fixed_message(change):
    payload = _mutated(change)
    with pytest.raises(RedactionRulesError, match=r"^redaction rule file is invalid$") as raised:
        parse_rules(payload)
    assert raised.value.__cause__ is None
    assert raised.value.__suppress_context__


@pytest.mark.parametrize(
    "payload",
    [
        pytest.param(b"", id="empty"),
        pytest.param(b"{", id="truncated"),
    ],
)
def test_malformed_rule_file_fails_with_fixed_message(payload):
    with pytest.raises(RedactionRulesError, match=r"^redaction rule file is invalid$"):
        parse_rules(payload)


def test_repeated_member_fails_although_the_last_value_is_valid():
    # A decoder that keeps the last member would accept this document.
    repeated = b'{"format": "lilrae.redaction-rules/v0",' + _SOURCE.lstrip()[1:]
    with pytest.raises(RedactionRulesError, match=r"^redaction rule file is invalid$"):
        parse_rules(repeated)
