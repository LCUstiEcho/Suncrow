#!/usr/bin/env python3
"""Convert ScopeSentry's YAML fingerprint export into Suncrow's bundled pack.

Usage:
    python scripts/import-scopesentry-fingerprints.py \
        /path/to/ScopeSentry/internal/constants/assets/fingerprint \
        db/fingerprints/scopesentry_fingerprints.json.gz \
        --commit <upstream-commit>

The upstream data is AGPL-3.0 with ScopeSentry's additional commercial-use
terms. See db/fingerprints/SOURCES.md before redistributing the generated file.
"""

from __future__ import annotations

import argparse
import gzip
import hashlib
import json
import sys
from pathlib import Path
from typing import Any

import yaml

SOURCE = "scopesentry-bundled"
SOURCE_URL = "https://github.com/Autumn-27/ScopeSentry"
LICENSE = "AGPL-3.0"
PACKAGE = "scopesentry-fingerprints"
# Bump when the conversion/filter rules change without an upstream commit change.
PACK_REVISION = "2"
MAX_PATTERN_BYTES = 512
MAX_DEPTH = 12

# Single-condition rules built only from these strings match almost every site.
# They are upstream leftovers rather than useful product indicators.
GENERIC_PATTERNS = {
    "server",
    "server:",
    "<a",
    "href=",
    "src=",
    "html",
    "<html",
    "<!doctype",
    "http",
    "location",
    "powered by",
    "content-type: text/plain",
    "index",
    "login",
    "admin",
    "vpn",
    "router",
    "switch",
    "jsp",
    "ssh",
    "oa",
    "id=",
    "(",
    "$(",
    "text/html",
    "utf-8",
    "ok",
    "error",
    "404",
    "302",
    "200",
}


def normalized_leaf(node: dict[str, Any]) -> dict[str, str] | None:
    location = str(node.get("location") or "").strip().lower()
    match_type = str(node.get("match_type") or "").strip().lower()
    pattern = str(node.get("pattern") or "").strip()
    if location not in {"header", "body", "title"}:
        return None
    if match_type not in {"contains", "not_contains"}:
        return None
    if not pattern or len(pattern.encode("utf-8")) > MAX_PATTERN_BYTES:
        return None
    if match_type == "contains":
        lowered = pattern.lower()
        if lowered in GENERIC_PATTERNS:
            return None
        # Two-letter lowercase fragments such as "oa" or "id" are not product
        # indicators. Non-ASCII titles are usually Chinese product names and stay
        # even when short. ASCII needs four characters, or three with a brand-like
        # capital/digit (H3C, ZTE).
        ascii_pattern = pattern.isascii()
        if ascii_pattern and len(pattern) < 3:
            return None
        if ascii_pattern and len(pattern) == 3 and pattern.islower():
            return None
        if ascii_pattern and len(pattern) < 4 and not any(ch.isupper() or ch.isdigit() for ch in pattern):
            return None
    return {"location": location, "match_type": match_type, "pattern": pattern}


def normalized_node(node: Any, depth: int = 0) -> dict[str, Any] | None:
    if depth > MAX_DEPTH or not isinstance(node, dict):
        return None
    raw_conditions = node.get("conditions")
    if isinstance(raw_conditions, list):
        logic = str(node.get("logic") or "AND").strip().upper()
        if logic not in {"AND", "OR"}:
            return None
        conditions = []
        for child in raw_conditions:
            cleaned = normalized_node(child, depth + 1)
            if cleaned is not None:
                conditions.append(cleaned)
        if not conditions:
            return None
        return {"logic": logic, "conditions": conditions}
    return normalized_leaf(node)


def has_positive(node: dict[str, Any]) -> bool:
    if "conditions" in node:
        return any(has_positive(child) for child in node["conditions"])
    return node.get("match_type") == "contains"


def canonical(node: dict[str, Any]) -> str:
    return json.dumps(node, ensure_ascii=False, sort_keys=True, separators=(",", ":"))


def convert(upstream: list[dict[str, Any]], commit: str) -> dict[str, Any]:
    rules = []
    skipped = 0
    for item in upstream:
        try:
            document = yaml.safe_load(item["rule"])
        except Exception:
            skipped += 1
            continue
        if not isinstance(document, dict):
            skipped += 1
            continue
        roots = []
        seen = set()
        for raw_root in document.get("rules") or []:
            root = normalized_node(raw_root)
            if root is None or not has_positive(root):
                continue
            key = canonical(root)
            if key in seen:
                continue
            seen.add(key)
            roots.append(root)
        if not roots:
            skipped += 1
            continue
        fingerprint_id = str(item.get("fingerprint_id") or "").strip()
        name = str(item.get("name") or "").strip()
        if not fingerprint_id or not name:
            skipped += 1
            continue
        rules.append(
            {
                "fingerprint_id": fingerprint_id,
                "name": name[:120],
                "technology": name[:128],
                "category": str(item.get("category") or "")[:128],
                "parent_category": str(item.get("parent_category") or "")[:128],
                "company": str(item.get("company") or "")[:160],
                "expression": {"roots": roots},
            }
        )
    rules.sort(key=lambda rule: rule["fingerprint_id"])
    return {
        "source": SOURCE,
        "source_url": SOURCE_URL,
        "license": LICENSE,
        "license_note": (
            "ScopeSentry is AGPL-3.0 with additional terms: commercial use requires "
            "a separate license; companies and for-profit entities must obtain one "
            "before use, distribution or modification. See SOURCES.md."
        ),
        "package": PACKAGE,
        "version": f"{commit[:12]}-r{PACK_REVISION}",
        "upstream_commit": commit,
        "rule_count": len(rules),
        "rules": rules,
    }


def main() -> int:
    parser = argparse.ArgumentParser()
    parser.add_argument("input", type=Path)
    parser.add_argument("output", type=Path)
    parser.add_argument("--commit", required=True)
    args = parser.parse_args()

    raw = args.input.read_bytes()
    upstream = json.loads(raw)
    payload = convert(upstream, args.commit)
    encoded = json.dumps(payload, ensure_ascii=False, sort_keys=True, separators=(",", ":")).encode()
    args.output.parent.mkdir(parents=True, exist_ok=True)
    with args.output.open("wb") as raw_out:
        with gzip.GzipFile(filename="", mode="wb", fileobj=raw_out, mtime=0, compresslevel=9) as fh:
            fh.write(encoded)
    digest = hashlib.sha256(encoded).hexdigest()
    print(
        f"upstream={len(upstream)} kept={payload['rule_count']} "
        f"skipped={len(upstream) - payload['rule_count']} "
        f"raw_json_sha256={hashlib.sha256(raw).hexdigest()} "
        f"payload_sha256={digest} output={args.output}",
        file=sys.stderr,
    )
    return 0


if __name__ == "__main__":
    raise SystemExit(main())
