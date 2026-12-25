#!/usr/bin/env python3
"""Tests of the volume of the chart: scripts/test_chart_volume.py

Renders the chart with helm. Helm reads the annotation helm.sh/resource-policy
in the manifest of the release when it uninstalls it.
"""

import pathlib
import subprocess
import unittest

import yaml

CHART = pathlib.Path(__file__).resolve().parent.parent / "helm"


def claims(*settings):
    flags = [flag for setting in settings for flag in ("--set", setting)]
    out = subprocess.run(["helm", "template", "ruptura", str(CHART), "-n", "ruptura-system", *flags],
                         check=True, capture_output=True, text=True).stdout
    return [d for d in yaml.safe_load_all(out) if d and d["kind"] == "PersistentVolumeClaim"]


def policy(claim):
    return (claim["metadata"].get("annotations") or {}).get("helm.sh/resource-policy")


class ChartVolume(unittest.TestCase):
    def test_helm_uninstall_keeps_the_volume(self):
        [claim] = claims()
        self.assertEqual(policy(claim), "keep")

    def test_the_values_of_an_older_release_keep_it_too(self):
        """helm upgrade --reuse-values knows no value the old chart had not."""
        [claim] = claims("persistence.deleteOnUninstall=null")
        self.assertEqual(policy(claim), "keep")

    def test_an_option_deletes_the_volume_with_the_release(self):
        [claim] = claims("persistence.deleteOnUninstall=true")
        self.assertIsNone(policy(claim))

    def test_the_claim_of_the_user_is_not_in_the_release(self):
        self.assertEqual(claims("persistence.existingClaim=mine"), [])


if __name__ == "__main__":
    unittest.main()
