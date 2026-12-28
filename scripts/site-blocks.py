#!/usr/bin/env python3
"""Prints the code block of a web page that contains a text, as a visitor copies it.

    curl -s https://getruptura.dev/ | scripts/site-blocks.py "helm install"
"""
import sys
from html.parser import HTMLParser


class CodeBlocks(HTMLParser):
    def __init__(self):
        super().__init__()
        self.blocks = []
        self.inside = False

    def handle_starttag(self, tag, attrs):
        if tag == "pre":
            self.inside = True
            self.blocks = [*self.blocks, ""]

    def handle_endtag(self, tag):
        if tag == "pre":
            self.inside = False

    def handle_data(self, data):
        if self.inside:
            self.blocks = [*self.blocks[:-1], self.blocks[-1] + data]


def main():
    parser = CodeBlocks()
    parser.feed(sys.stdin.read())
    found = [block for block in parser.blocks if sys.argv[1] in block]
    if len(found) != 1:
        sys.exit(f'error: {len(found)} code blocks contain "{sys.argv[1]}", want 1')
    print(found[0])


if __name__ == "__main__":
    main()
