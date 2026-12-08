import sys

sys.stdout.reconfigure(encoding="utf-8")

import docx
from docx.table import Table
from docx.text.paragraph import Paragraph
from docx.oxml.ns import qn

d = docx.Document(r'C:\Users\Евгений\Downloads\ТЗ screener_spec_v0.1.docx')
out = []


def iter_block_items(parent):
    body = parent.element.body
    for child in body.iterchildren():
        if child.tag == qn('w:p'):
            yield Paragraph(child, parent)
        elif child.tag == qn('w:tbl'):
            yield Table(child, parent)


for b in iter_block_items(d):
    if isinstance(b, Paragraph):
        t = b.text.strip()
        if t:
            out.append(f"[{b.style.name}] {t}")
    else:
        out.append("[TABLE]")
        for row in b.rows:
            out.append(" | ".join(c.text.strip().replace("\n", " / ") for c in row.cells))

print("\n".join(out))
