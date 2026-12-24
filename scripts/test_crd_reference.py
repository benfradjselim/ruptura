#!/usr/bin/env python3
"""Tests that crd_reference.py sees every field and refuses a stale status file."""
import unittest

import crd_reference as reference

WORKS = {"status": "works", "note": "Fine."}
SCHEMA = {"properties": {
    "scope": {"type": "string", "enum": ["pod", "node"]},
    "tls": {"properties": {"ca": {"properties": {"secretKeyRef": {"properties": {"name": {}}}, "configMapKeyRef": {}}}}},
    "channels": {"type": "array", "items": {"properties": {"name": {"type": "string"}}}},
}}
STATUS = {"spec.scope": {"pod": WORKS, "node": WORKS}, "spec.tls": WORKS, "spec.channels": WORKS}


class ReferenceTest(unittest.TestCase):
    def setUp(self):
        self.rows = reference.fields(SCHEMA, "spec")

    def test_lists_leaves_and_keeps_references_whole(self):
        self.assertEqual([path for path, _ in self.rows], ["spec.scope", "spec.tls.ca", "spec.channels[].name"])

    def test_accepts_a_complete_status_file(self):
        self.assertEqual(reference.problems(self.rows, STATUS), [])

    def test_a_new_value_needs_a_status(self):
        status = {**STATUS, "spec.scope": {"pod": WORKS}}
        self.assertEqual(reference.problems(self.rows, status), ["spec.scope: no status for node"])

    def test_a_new_field_needs_a_status(self):
        status = {key: value for key, value in STATUS.items() if key != "spec.tls"}
        self.assertEqual(reference.problems(self.rows, status), ["spec.tls.ca: no status"])

    def test_a_removed_value_or_field_is_found(self):
        status = {**STATUS, "spec.scope": {"pod": WORKS, "node": WORKS, "old": WORKS}, "spec.gone": WORKS}
        self.assertEqual(reference.problems(self.rows, status), ["spec.scope: old is not in the schema", "spec.gone: not in the schema"])

    def test_an_enum_needs_one_status_per_value(self):
        status = {**STATUS, "spec.scope": WORKS}
        self.assertEqual(reference.problems(self.rows, status), ["spec.scope: one status per value is needed"])


if __name__ == "__main__":
    unittest.main()
