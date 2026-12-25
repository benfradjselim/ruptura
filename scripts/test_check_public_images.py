#!/usr/bin/env python3
"""Tests which images check_public_images.py finds and which may be missing."""
import unittest

import check_public_images as check


class ImagesTest(unittest.TestCase):
    def test_finds_images_in_a_manifest(self):
        text = 'image: "ghcr.io/benfradjselim/ruptura-ui:ui-v8.10.2"\nimage: registry.redhat.io/openshift4/ose-cli:latest\n'
        self.assertEqual(check.images_in("install/ruptura.yaml", text),
                         {"ghcr.io/benfradjselim/ruptura-ui:ui-v8.10.2", "registry.redhat.io/openshift4/ose-cli:latest"})

    def test_ignores_names_without_a_tag_and_mirrors(self):
        text = "`docker.io/selimbf/ruptura` mirror.example.com/selimbf/ruptura:v8.7.8"
        self.assertEqual(check.images_in("site/docs/install.md", text), set())

    def test_reads_base_images_but_not_stages(self):
        text = "FROM --platform=$BUILDPLATFORM golang:1.26-alpine AS build\nFROM build AS test\nFROM scratch\nFROM quay.io/a/b@sha256:" + "a" * 64
        self.assertEqual(check.images_in("workdir/Dockerfile", text),
                         {"docker.io/library/golang:1.26-alpine", "quay.io/a/b@sha256:" + "a" * 64})

    def test_only_our_images_of_this_version_may_be_missing(self):
        self.assertTrue(check.is_coming("ghcr.io/benfradjselim/ruptura-ui:ui-v8.10.2", ["8.10.2"]))
        self.assertFalse(check.is_coming("ghcr.io/benfradjselim/ruptura-ui:ui-v8.10.0", ["8.10.2"]))
        self.assertFalse(check.is_coming("quay.io/other/ui:v8.10.2", ["8.10.2"]))


if __name__ == "__main__":
    unittest.main()
