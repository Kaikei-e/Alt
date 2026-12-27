#!/usr/bin/env python3
"""The nightly clean of the Pact Broker keeps what its selectors say, and nothing else.

The broker drops the keys that it does not know. A selector left without a key
matches every version, so one wrong name turns the clean into a no-op.
"""

from __future__ import annotations

import json
import pathlib
import unittest

import yaml

COMPOSE = pathlib.Path(__file__).resolve().parents[2] / "compose" / "pact.yaml"
# PactBroker::DB::Clean::Selector::ATTRIBUTES in pact_broker 2.119.0, and the two aliases of from_hash.
KNOWN_KEYS = {
    "pacticipant_name",
    "pacticipant",
    "latest",
    "tag",
    "branch",
    "environment_name",
    "environment",
    "max_age",
    "deployed",
    "released",
    "main_branch",
}


def unknown_keys(selectors: list[dict[str, object]]) -> set[str]:
    return {key for selector in selectors for key in selector} - KNOWN_KEYS


class PactBrokerCleanupTest(unittest.TestCase):
    def setUp(self) -> None:
        broker = yaml.safe_load(COMPOSE.read_text(encoding="utf-8"))["services"]["pact-broker"]
        self.selectors = json.loads(
            broker["environment"]["PACT_BROKER_DATABASE_CLEAN_KEEP_VERSION_SELECTORS"]
        )

    def test_the_broker_knows_every_key(self) -> None:
        self.assertEqual(unknown_keys(self.selectors), set())

    def test_no_selector_keeps_every_version(self) -> None:
        self.assertNotIn({}, self.selectors)

    def test_what_a_deploy_needs_is_kept(self) -> None:
        for selector in ({"branch": "main"}, {"deployed": True}, {"released": True}):
            self.assertIn(selector, self.selectors)

    def test_a_misspelled_key_is_reported(self) -> None:
        self.assertEqual(unknown_keys([{"branch": "main"}, {"max_days": 30}]), {"max_days"})


if __name__ == "__main__":
    unittest.main()
