#!/usr/bin/env python3
# Copyright 2026 Marcelo Cantos
# SPDX-License-Identifier: Apache-2.0
"""pdf-anchor-check.py PDF NAME [HEADING] — check an internal link to #NAME.

A named link must resolve through the name tree. An explicit link must
match the destination in the name tree or, for Prince PDFs without names,
the bookmark with the supplied heading title. This scans the PDF syntax
emitted by those renderers, including compressed object streams."""
from decimal import Decimal
import re
import sys
import zlib

pdf_path, name, *heading = sys.argv[1:]
with open(pdf_path, "rb") as pdf:
    raw = pdf.read()
parts = [raw]
for m in re.finditer(rb"stream\r?\n(.*?)\r?\nendstream", raw, re.S):
    try:
        parts.append(zlib.decompress(m.group(1)))
    except zlib.error:
        pass
objs = b"\n".join(parts).decode("latin-1")

if re.search(r"/URI\s*\([^)]*#" + re.escape(name) + r"\)", objs):
    sys.exit(f"#{name} is an external URI link, not an internal jump")


def dictionaries_with(text, field):
    """Find dictionaries containing field, retaining nested dictionaries."""
    for m in re.finditer(field, text):
        depth, start = 0, -1
        i = m.start() - 1
        while i > 0:
            pair = text[i - 1 : i + 1]
            if pair == ">>":
                depth += 1
                i -= 2
                continue
            if pair == "<<":
                if depth == 0:
                    start = i - 1
                    break
                depth -= 1
                i -= 2
                continue
            i -= 1
        if start < 0:
            continue
        depth = 0
        i = start
        while i + 1 < len(text):
            pair = text[i : i + 2]
            if pair == "<<":
                depth += 1
                i += 2
                continue
            if pair == ">>":
                depth -= 1
                i += 2
                if depth == 0:
                    yield text[start:i]
                    break
                continue
            i += 1


def destination(value):
    """Return the page, view mode and positional operands."""
    ref = re.fullmatch(r"\s*\[\s*(\d+)\s+(\d+)\s+R\s*/(\w+)([^\[\]]*)\]", value)
    if not ref:
        return None
    page, generation, mode, params = ref.groups()
    arity = {
        "XYZ": 3, "Fit": 0, "FitH": 1, "FitV": 1, "FitR": 4,
        "FitB": 0, "FitBH": 1, "FitBV": 1,
    }
    operands = params.split()
    if len(operands) != arity.get(mode):
        return None
    number = r"[+-]?(?:\d+(?:\.\d*)?|\.\d+)"
    if any(s != "null" and not re.fullmatch(number, s) for s in operands):
        return None
    if mode == "XYZ":
        operands.pop()  # Zoom does not identify the heading.
    position = tuple(None if s == "null" else Decimal(s) for s in operands)
    return int(page), int(generation), mode, position


links = list(dictionaries_with(objs, r"/Subtype\s*/Link\b"))
if not links:
    sys.exit("no link annotations in the PDF")

array = r"\[[^\[\]]*\]"
explicit_re = re.compile(r"/Dest\s*(" + array + r")")
key = r"\(" + re.escape(name) + r"\)"
named_re = re.compile(r"/Dest\s*" + key)
entry_re = re.compile(key + r"\s*(" + array + r")")
defined = None
for names in re.finditer(r"/Names\s*\[((?:[^\[\]]|" + array + r")*)\]", objs):
    entry = entry_re.search(names[1])
    if entry:
        defined = destination(entry[1])
        break

if any(named_re.search(d) for d in links):
    if defined is None:
        sys.exit(f"link to named destination {name!r}, which the PDF does not define")
    print(f"#{name}: named destination")
    sys.exit(0)

want = defined
if heading and not re.search(r"/Dests\b", objs) and re.search(r"/Outlines\b", objs):
    # The release fixture supplies the exact title. Prince does not preserve
    # the HTML ID in its bookmark, so inferring it from the title is unsafe.
    title = r"/Title\s*\(" + re.escape(heading[0]) + r"\)"
    bookmarks = [
        d for d in dictionaries_with(objs, title)
        if re.search(r"/Parent\s+\d+\s+\d+\s+R\b", d)
    ]
    if len(bookmarks) == 1:
        bookmark = explicit_re.search(bookmarks[0])
        if bookmark:
            want = destination(bookmark[1])

for d in links:
    got = explicit_re.search(d)
    if want is not None and got and destination(got[1]) == want:
        print(f"#{name}: explicit destination")
        sys.exit(0)
sys.exit(f"no internal destination for #{name}")
