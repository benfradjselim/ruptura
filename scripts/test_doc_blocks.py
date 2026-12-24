#!/usr/bin/env python3
"""Tests that doc_blocks.py sees every block and refuses a stale list, and that
the options described as without effect still are."""
import pathlib
import re
import tempfile
import unittest

import doc_blocks

PAGE = """# Title
## Install
```bash
kubectl apply -f - <<'YAML'
kind: RupturaInstance
YAML
echo done
```
- item

    ```yaml
    kind: RupturaInstance
    spec: {}
    ```
## Result
```json
# not a heading
{}
```
"""
FOUND = {"a/page.md": doc_blocks.blocks(PAGE)}
WORKDIR = doc_blocks.ROOT / "workdir"


class DocBlocksTest(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = pathlib.Path(folder.name)
        (self.root / "test.sh").touch()

    def check(self, ledger, workflows="run: test.sh"):
        return doc_blocks.problems(FOUND, ledger, self.root, workflows)

    def test_reads_indented_blocks_and_keeps_their_heading(self):
        self.assertEqual([(heading, language) for heading, language, _ in FOUND["a/page.md"]],
                         [("Install", "bash"), ("Install", "yaml"), ("Result", "json")])

    def test_extracts_instances_from_commands_and_yaml(self):
        self.assertEqual(doc_blocks.instances(FOUND), [
            ("a.page.1.yaml", "kind: RupturaInstance\n"), ("a.page.2.yaml", "kind: RupturaInstance\nspec: {}\n")])

    def test_accepts_a_tested_block_and_a_reason(self):
        self.assertEqual(self.check({"a/page.md": {"Install": "test.sh"}}), [])
        self.assertEqual(self.check({"a/page.md": {"Install": "not tested: OpenShift only"}}), [])

    def test_refuses_a_missing_heading_and_a_removed_one(self):
        self.assertEqual(self.check({"a/page.md": {"Old": "test.sh"}, "gone.md": {}}), [
            'a/page.md: "Install" is not in the list', 'a/page.md: "Old" has no block any more', "gone.md: no such page"])

    def test_refuses_a_test_that_no_workflow_runs(self):
        self.assertEqual(self.check({"a/page.md": {"Install": "test.sh"}}, workflows=""),
                         ['a/page.md: "Install": no workflow runs test.sh'])
        self.assertEqual(self.check({"a/page.md": {"Install": "gone.sh"}}), ['a/page.md: "Install": gone.sh does not exist'])


class SameCommandsTest(unittest.TestCase):
    def test_the_blog_gives_the_tested_commands_of_the_install_page(self):
        found = doc_blocks.pages()

        def commands(page, heading):
            return [text.replace(" && ", "\n") for title, language, text in found[page] if (title, language) == (heading, "bash")]

        self.assertEqual(commands("blog/predict-an-oom-before-it-happens.md", "Try it in two minutes"),
                         commands("install.md", "Locally"))


class NoEffectTest(unittest.TestCase):
    """The docs say that two settings do nothing: fail when that changes."""

    def sources(self):
        for path in WORKDIR.rglob("*.go"):
            if not path.name.endswith("_test.go") and "operator" not in path.relative_to(WORKDIR).parts[:1]:
                yield path, path.read_text()

    def test_the_engine_does_not_read_the_sensitivity(self):
        self.assertEqual([str(path) for path, text in self.sources() if "RUPTURA_SENSITIVITY" in text], [])

    def test_the_engine_writes_no_debug_message(self):
        callers = [str(path) for path, text in self.sources() if re.search(r"\.Debug(Ctx)?\(", text)]
        self.assertEqual(callers, [])


if __name__ == "__main__":
    unittest.main()
