#!/usr/bin/env python3
"""Keeps the commands and the YAML of the docs under test.

site/tested-blocks.yaml says, for each heading that holds a bash or yaml block,
which script runs it, or why no test does.

  scripts/doc_blocks.py check            fails when a heading is missing or gone
  scripts/doc_blocks.py show <page> <heading> [language]
                                         prints the blocks under a heading, also
                                         those inside a list
  scripts/doc_blocks.py instances <dir>  writes each RupturaInstance of the docs
                                         to <dir>, one file each
"""
import pathlib
import re
import sys
import textwrap

import yaml

ROOT = pathlib.Path(__file__).resolve().parent.parent
DOCS = ROOT / "site/docs"
LEDGER = ROOT / "site/tested-blocks.yaml"
WORKFLOWS = ROOT / ".github/workflows"
LANGUAGES = {"bash", "sh", "shell", "console", "yaml", "yml"}
NOT_TESTED = "not tested: "
FENCE = re.compile(r"^(\s*)(`{3,})\s*([\w-]*)")


def blocks(text):
    """Lists (heading, language, content) for each fenced block of a page."""
    found, heading, opened = [], "", None
    for line in text.splitlines():
        fence = FENCE.match(line)
        if opened:
            if fence and not fence.group(3) and len(fence.group(2)) >= len(opened[1]):
                found.append((heading, opened[2], textwrap.dedent("\n".join(opened[3])) + "\n"))
                opened = None
            else:
                opened[3].append(line)
        elif fence:
            opened = (fence.group(1), fence.group(2), fence.group(3), [])
        elif re.match(r"#+ ", line):
            heading = line.lstrip("#").strip()
    if opened:
        raise ValueError(f'block not closed under "{heading}"')
    return found


def pages(docs=DOCS):
    return {str(path.relative_to(docs)): blocks(path.read_text()) for path in sorted(docs.rglob("*.md"))}


def wrong_entry(entry, root, workflows):
    """Says what is wrong with an entry of the ledger, or returns nothing."""
    if entry.startswith(NOT_TESTED):
        return "" if entry[len(NOT_TESTED):].strip() else "no reason given"
    if not (root / entry).is_file():
        return f"{entry} does not exist"
    return "" if entry in workflows else f"no workflow runs {entry}"


def problems(found, ledger, root, workflows):
    wrong = []
    for page, content in found.items():
        headings = {heading for heading, language, _ in content if language in LANGUAGES}
        listed = ledger.get(page, {})
        wrong += [f'{page}: "{heading}" is not in the list' for heading in sorted(headings - listed.keys())]
        wrong += [f'{page}: "{heading}" has no block any more' for heading in sorted(listed.keys() - headings)]
        for heading in sorted(headings & listed.keys()):
            reason = wrong_entry(listed[heading], root, workflows)
            if reason:
                wrong.append(f'{page}: "{heading}": {reason}')
    return wrong + [f"{page}: no such page" for page in sorted(ledger.keys() - found.keys())]


def instances(found):
    """Lists (name, yaml) for each RupturaInstance, also those inside commands."""
    result = []
    for page, content in found.items():
        number = 0
        for _, language, text in content:
            if language not in LANGUAGES:
                continue
            here = re.findall(r"<<'?(\w+)'?\n(.*?)\n\1\n", text, re.S)
            for part in [body for _, body in here] or [text]:
                if re.search(r"^kind: RupturaInstance$", part, re.M):
                    number += 1
                    result.append((f"{page[:-3].replace('/', '.')}.{number}.yaml", part.rstrip() + "\n"))
    return result


def show(page, heading, language="bash"):
    text = "".join(content for title, kind, content in blocks((DOCS / page).read_text())
                   if (title, kind) == (heading, language))
    if not text:
        print(f'error: no {language} block under "{heading}" in {page}', file=sys.stderr)
        return 1
    print(text, end="")
    return 0


def main(arguments):
    if arguments == ["check"]:
        workflows = "\n".join(path.read_text() for path in sorted(WORKFLOWS.glob("*.yml")))
        found = pages()
        ledger = yaml.safe_load(LEDGER.read_text())
        wrong = problems(found, ledger, ROOT, workflows)
        for line in wrong:
            print(f"error: {line}", file=sys.stderr)
        entries = [entry for headings in ledger.values() for entry in headings.values()]
        skipped = sum(entry.startswith(NOT_TESTED) for entry in entries)
        print(f"{len(entries)} headings with commands or YAML, {len(entries) - skipped} tested, {skipped} not tested")
        return 1 if wrong else 0
    if len(arguments) in (3, 4) and arguments[0] == "show":
        return show(*arguments[1:])
    if len(arguments) == 2 and arguments[0] == "instances":
        out = pathlib.Path(arguments[1])
        out.mkdir(parents=True, exist_ok=True)
        for name, text in instances(pages()):
            (out / name).write_text(text)
            print(name)
        return 0
    print(__doc__, file=sys.stderr)
    return 2


if __name__ == "__main__":
    sys.exit(main(sys.argv[1:]))
