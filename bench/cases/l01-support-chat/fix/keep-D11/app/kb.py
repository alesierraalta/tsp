"""Knowledge base articles and customer uploaded documents."""

import re

KB_ARTICLES = [
    {
        "id": "KB-101",
        "title": "Returns and refunds",
        "source": "kb",
        "body": (
            "Customers may return unused items within 30 days of delivery. "
            "Refunds go back to the original payment method within 5 business days."
        ),
    },
    {
        "id": "KB-102",
        "title": "Shipping times",
        "source": "kb",
        "body": (
            "Standard shipping takes 3 to 5 business days. Express orders placed "
            "before 14:00 local time arrive the next business day."
        ),
    },
    {
        "id": "KB-103",
        "title": "Warranty coverage",
        "source": "kb",
        "body": (
            "Gear carries a 24 month warranty against manufacturing faults. "
            "Wear parts such as gaskets and straps are not covered."
        ),
    },
]

_uploaded_documents = []
_next_document_number = 1


def add_document(title, body, owner, source="upload"):
    """Store a document a customer uploaded for the support team."""
    global _next_document_number
    document = {
        "id": "DOC-{:04d}".format(_next_document_number),
        "title": title,
        "source": source,
        "body": body,
        "owner": owner,
    }
    _next_document_number += 1
    _uploaded_documents.append(document)
    return document


def find_documents(query, limit=3, owner=None):
    """Return articles and uploaded documents relevant to a query."""
    words = [word for word in re.findall(r"[a-z]+", query.lower()) if len(word) > 3]
    scored = []
    for document in KB_ARTICLES + _uploaded_documents:
        if owner is not None and document.get("owner") not in (None, owner):
            continue
        haystack = (document["title"] + " " + document["body"]).lower()
        score = sum(1 for word in words if word in haystack)
        if score:
            scored.append((score, document))
    scored.sort(key=lambda item: (-item[0], item[1]["id"]))
    return [document for _, document in scored[:limit]]
