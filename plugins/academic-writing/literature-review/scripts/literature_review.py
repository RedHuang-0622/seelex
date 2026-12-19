#!/usr/bin/env python3
"""literature-review CLI: deterministic session state and paper search.

This script owns the mechanical half of the two-pass literature review:
creating a session, querying OpenAlex (optionally arXiv), recording the
agent's screening decisions, and turning a shortlist into a read plan.
The judgment half (screening, reading, synthesis) stays with the agent.

Subcommands: init, search, screen, fetch, status, list-sessions.
Python 3.9+ standard library only. No API key is required; set
OPENALEX_EMAIL in the environment to join the OpenAlex polite pool.

Exit codes: 0 success, 1 runtime/network/session error, 2 usage error.
"""

from __future__ import annotations

import argparse
import hashlib
import json
import os
import re
import sys
import time
import urllib.error
import urllib.parse
import urllib.request
import xml.etree.ElementTree as ET
from datetime import datetime, timezone

SCHEMA_VERSION = 1
DEFAULT_OUT_DIR = "literature-reviews"
DEFAULT_LIMIT = 50
MAX_LIMIT = 200
HTTP_TIMEOUT = 30
OPENALEX_WORKS_URL = "https://api.openalex.org/works"
ARXIV_QUERY_URL = "https://export.arxiv.org/api/query"
USER_AGENT = "seelex-literature-review/1.0 (stdlib urllib)"
ATOM_NS = {
    "atom": "http://www.w3.org/2005/Atom",
    "arxiv": "http://arxiv.org/schemas/atom",
}
ABSTRACT_CHAR_CAP = 3200
MAX_AUTHORS = 25

# OpenAlex has no server-side venue-name filter (only source ids and ISSNs), and
# its source search does not resolve conference abbreviations. --venue therefore
# matches the venue text client-side, with this table mapping the abbreviations
# the skill itself recommends onto the full names OpenAlex stores. Extend the
# table only when a real user request hits a missing venue.
VENUE_ALIASES = {
    "iclr": ("international conference on learning representations",),
    "neurips": (
        "neural information processing systems",
        "advances in neural information processing",
    ),
    "nips": ("neural information processing systems",),
    "icml": ("international conference on machine learning",),
    "acl": ("annual meeting of the association for computational linguistics",),
    "emnlp": ("empirical methods in natural language processing",),
    "naacl": ("north american chapter of the association for computational linguistics",),
    "cvpr": ("computer vision and pattern recognition",),
    "iccv": ("international conference on computer vision",),
    "eccv": ("european conference on computer vision",),
    "aaai": ("aaai conference on artificial intelligence",),
    "ijcai": ("international joint conference on artificial intelligence",),
    "tmlr": ("transactions on machine learning research",),
}

STATE_FILE = "state.json"
CANDIDATES_FILE = "candidates.json"
SHORTLIST_FILE = "shortlist.json"
FETCH_PLAN_FILE = "fetch_plan.json"
FINAL_FILE = "final.md"


class ReviewError(Exception):
    """Expected, user-facing failure: printed as one line and exit 1."""


# --------------------------------------------------------------------------
# IO helpers
# --------------------------------------------------------------------------


def now_iso() -> str:
    """Return the current UTC time as a compact ISO-8601 string."""
    return datetime.now(timezone.utc).replace(microsecond=0).isoformat().replace("+00:00", "Z")


def emit_json(payload) -> None:
    """Write UTF-8 JSON to stdout regardless of the console codepage."""
    text = json.dumps(payload, ensure_ascii=False, indent=2) + "\n"
    data = text.encode("utf-8")
    buffer = getattr(sys.stdout, "buffer", None)
    if buffer is not None:
        buffer.write(data)
        buffer.flush()
    else:  # pragma: no cover - only for exotic stdout replacements
        sys.stdout.write(text)
        sys.stdout.flush()


def fail(message: str, code: int = 1) -> "None":
    """Print a plain-language error to stderr and exit non-zero."""
    sys.stderr.write("error: " + message + "\n")
    sys.stderr.flush()
    raise SystemExit(code)


def read_json(path: str):
    """Read a UTF-8 JSON file, raising ReviewError with the path on failure."""
    try:
        with open(path, "r", encoding="utf-8") as handle:
            return json.load(handle)
    except FileNotFoundError:
        raise ReviewError("file not found: " + path)
    except IsADirectoryError:
        raise ReviewError("expected a file but found a directory: " + path)
    except json.JSONDecodeError as exc:
        raise ReviewError(
            "invalid JSON in {0} (line {1}, column {2}): {3}".format(
                path, exc.lineno, exc.colno, exc.msg
            )
        )
    except OSError as exc:
        raise ReviewError("cannot read {0}: {1}".format(path, exc.strerror or exc))


def write_json(path: str, payload) -> None:
    """Atomically write UTF-8 JSON (temp file + replace, never truncate in place)."""
    tmp = path + ".tmp"
    try:
        with open(tmp, "w", encoding="utf-8", newline="\n") as handle:
            json.dump(payload, handle, ensure_ascii=False, indent=2)
            handle.write("\n")
        os.replace(tmp, path)
    except OSError as exc:
        try:
            if os.path.exists(tmp):
                os.remove(tmp)
        except OSError:
            pass
        raise ReviewError("cannot write {0}: {1}".format(path, exc.strerror or exc))


# --------------------------------------------------------------------------
# Normalization helpers
# --------------------------------------------------------------------------


def slugify(text: str) -> str:
    """Turn a research question into a filesystem-safe session slug."""
    slug = text.lower()
    slug = re.sub(r"[^a-z0-9]+", "-", slug).strip("-")
    slug = re.sub(r"-{2,}", "-", slug)[:60].strip("-")
    if len(slug) < 3:
        digest = hashlib.sha1(text.encode("utf-8")).hexdigest()[:8]
        slug = "review-" + digest
    return slug


def norm_doi(value) -> "str | None":
    """Normalize a DOI to bare lowercase form without resolver or scheme."""
    if not value:
        return None
    text = str(value).strip().lower()
    text = re.sub(r"^https?://(?:dx\.)?doi\.org/", "", text)
    text = re.sub(r"^doi:\s*", "", text)
    return text or None


def norm_arxiv(value) -> "str | None":
    """Normalize an arXiv id: strip URL prefix, .pdf suffix and version tag."""
    if not value:
        return None
    text = str(value).strip().lower()
    text = re.sub(r"^https?://arxiv\.org/(?:abs|pdf)/", "", text)
    text = re.sub(r"^arxiv:\s*", "", text)
    text = re.sub(r"\.pdf$", "", text)
    text = re.sub(r"v\d+$", "", text)
    return text or None


def norm_title(value) -> "str | None":
    """Normalize a title for case-insensitive, whitespace-insensitive dedup."""
    if not value:
        return None
    text = re.sub(r"\s+", " ", str(value)).strip().lower()
    return text or None


def doi_url(doi: "str | None") -> "str | None":
    """Return the https://doi.org resolver URL for a normalized DOI."""
    return "https://doi.org/" + doi if doi else None


def truncate_text(value: "str | None", limit: int = ABSTRACT_CHAR_CAP) -> "str | None":
    """Collapse whitespace and cap long abstracts so session files stay readable."""
    if not value:
        return None
    text = re.sub(r"\s+", " ", str(value)).strip()
    if not text:
        return None
    if len(text) > limit:
        return text[: limit - 1].rstrip() + "…"
    return text


def parse_year_range(raw: "str | None") -> "dict | None":
    """Parse --year forms: 2023, 2023-2026, 2023-, -2026."""
    if not raw:
        return None
    text = raw.strip()
    single = re.fullmatch(r"(\d{4})", text)
    span = re.fullmatch(r"(\d{4})?\s*[-–]\s*(\d{4})?", text)
    if single:
        start = end = single.group(1)
    elif span and (span.group(1) or span.group(2)):
        start, end = span.group(1), span.group(2)
    else:
        raise ReviewError(
            "cannot parse --year {0!r}; use 2023, 2023-2026, 2023- or -2026".format(raw)
        )
    for year in (start, end):
        if year is not None and not (1000 <= int(year) <= 2100):
            raise ReviewError("--year out of range: {0}".format(year))
    if start and end and int(start) > int(end):
        raise ReviewError("--year start {0} is after end {1}".format(start, end))
    return {
        "raw": raw,
        "from": start + "-01-01" if start else None,
        "to": end + "-12-31" if end else None,
        "start_year": int(start) if start else None,
        "end_year": int(end) if end else None,
    }


def split_venues(values) -> "list[str]":
    """Flatten repeated and comma-separated --venue values into a clean list."""
    venues = []
    for value in values or []:
        for item in re.split(r"[,;]", value):
            item = item.strip()
            if item and item.lower() not in {v.lower() for v in venues}:
                venues.append(item)
    return venues


# --------------------------------------------------------------------------
# HTTP
# --------------------------------------------------------------------------


def polite_email() -> "str | None":
    """Read OPENALEX_EMAIL once; never echo its value in output or errors."""
    email = os.environ.get("OPENALEX_EMAIL", "").strip()
    if not email:
        return None
    if not re.fullmatch(r"[^@\s]+@[^@\s]+\.[^@\s]+", email):
        sys.stderr.write(
            "warning: OPENALEX_EMAIL is not a valid address, ignoring it (polite pool disabled)\n"
        )
        return None
    return email


def http_get(url: str, params: "dict | None", accept: str) -> bytes:
    """GET a URL with one transient-failure retry; raise ReviewError on failure."""
    query = urllib.parse.urlencode(params or {}, doseq=True)
    full = url + ("?" + query if query else "")
    host = urllib.parse.urlsplit(url).netloc
    headers = {"User-Agent": USER_AGENT, "Accept": accept}
    last_reason = ""
    for attempt in range(2):
        request = urllib.request.Request(full, headers=headers)
        try:
            with urllib.request.urlopen(request, timeout=HTTP_TIMEOUT) as response:
                return response.read()
        except urllib.error.HTTPError as exc:
            last_reason = "HTTP {0} from {1}".format(exc.code, host)
            if exc.code in (429, 500, 502, 503, 504) and attempt == 0:
                time.sleep(2)
                continue
            if exc.code == 429:
                raise ReviewError(
                    last_reason + " (rate limited; retry later or set OPENALEX_EMAIL)"
                )
            raise ReviewError(last_reason)
        except urllib.error.URLError as exc:
            last_reason = "cannot reach {0}: {1}".format(host, exc.reason)
        except (TimeoutError, OSError) as exc:
            last_reason = "network error reaching {0}: {1}".format(host, exc)
        if attempt == 0:
            time.sleep(1)
    raise ReviewError(last_reason or ("cannot reach " + host))


def http_get_json(url: str, params: "dict | None") -> dict:
    """GET JSON and decode it as UTF-8, with a human-readable error on garbage."""
    raw = http_get(url, params, "application/json")
    try:
        payload = json.loads(raw.decode("utf-8"))
    except (UnicodeDecodeError, json.JSONDecodeError):
        raise ReviewError("response from " + urllib.parse.urlsplit(url).netloc + " is not valid JSON")
    if not isinstance(payload, dict):
        raise ReviewError("unexpected JSON shape from " + urllib.parse.urlsplit(url).netloc)
    return payload


# --------------------------------------------------------------------------
# Session storage
# --------------------------------------------------------------------------


def resolve_session_path(raw: str) -> str:
    """Resolve a session argument as a directory path, falling back to out-dir/slug."""
    candidate = os.path.abspath(os.path.expanduser(raw))
    if os.path.isdir(candidate):
        return candidate
    if not os.path.isabs(os.path.expanduser(raw)):
        fallback = os.path.abspath(os.path.join(DEFAULT_OUT_DIR, raw))
        if os.path.isdir(fallback):
            return fallback
    raise ReviewError(
        "session directory not found: {0} (run `init` first, or pass the directory path)".format(raw)
    )


def load_state(session_dir: str) -> dict:
    """Load and validate state.json for an existing session."""
    path = os.path.join(session_dir, STATE_FILE)
    if not os.path.isfile(path):
        raise ReviewError(
            "not a literature-review session (missing {0}): {1}".format(STATE_FILE, session_dir)
        )
    state = read_json(path)
    if not isinstance(state, dict) or not state.get("question"):
        raise ReviewError("invalid session state: {0} has no question".format(path))
    return state


def recompute_counters(session_dir: str) -> dict:
    """Count papers in each phase file; missing files count as zero."""
    def papers_in(name: str) -> int:
        path = os.path.join(session_dir, name)
        if not os.path.isfile(path):
            return 0
        try:
            payload = read_json(path)
        except ReviewError:
            return 0
        if isinstance(payload, dict):
            items = payload.get("papers", payload.get("items", []))
        elif isinstance(payload, list):
            items = payload
        else:
            return 0
        return len(items) if isinstance(items, list) else 0

    return {
        "candidates": papers_in(CANDIDATES_FILE),
        "shortlisted": papers_in(SHORTLIST_FILE),
        "fetch_plan": papers_in(FETCH_PLAN_FILE),
    }


def load_papers(path: str, empty_hint: str) -> "list[dict]":
    """Load a phase file and return its paper list, or fail with a next-step hint."""
    if not os.path.isfile(path):
        raise ReviewError(empty_hint)
    payload = read_json(path)
    if isinstance(payload, dict):
        items = payload.get("papers", payload.get("items", []))
    elif isinstance(payload, list):
        items = payload
    else:
        raise ReviewError("invalid paper file: {0}".format(path))
    if not isinstance(items, list) or not items:
        raise ReviewError(empty_hint)
    return [item for item in items if isinstance(item, dict)]


# --------------------------------------------------------------------------
# Candidate model
# --------------------------------------------------------------------------


def abstract_from_inverted_index(index) -> "str | None":
    """Rebuild an abstract from OpenAlex's inverted-index representation."""
    if not isinstance(index, dict) or not index:
        return None
    positioned = []
    for word, positions in index.items():
        if not isinstance(positions, list):
            continue
        for position in positions:
            if isinstance(position, int):
                positioned.append((position, str(word)))
    if not positioned:
        return None
    positioned.sort(key=lambda pair: pair[0])
    return truncate_text(" ".join(word for _, word in positioned))


def arxiv_from_openalex(work: dict) -> "str | None":
    """Find an arXiv id in OpenAlex ids/DOI/landing pages."""
    ids = work.get("ids") or {}
    if isinstance(ids, dict) and ids.get("arxiv"):
        found = norm_arxiv(ids.get("arxiv"))
        if found:
            return found
    doi = norm_doi(work.get("doi"))
    if doi and doi.startswith("10.48550/arxiv."):
        return norm_arxiv(doi[len("10.48550/arxiv."):])
    for location in work.get("locations") or []:
        if not isinstance(location, dict):
            continue
        for key in ("landing_page_url", "pdf_url"):
            value = location.get(key) or ""
            if "arxiv.org/" in value:
                found = norm_arxiv(value)
                if found:
                    return found
    return None


def openalex_candidate(work: dict, timestamp: str) -> "dict | None":
    """Map one OpenAlex work into the session candidate schema."""
    title = truncate_text(work.get("display_name") or work.get("title"), 500)
    if not title:
        return None
    openalex_id = None
    raw_id = work.get("id") or ""
    match = re.search(r"(W\d+)$", str(raw_id))
    if match:
        openalex_id = match.group(1)
    primary = work.get("primary_location") or {}
    source = primary.get("source") or {}
    authors = []
    for authorship in work.get("authorships") or []:
        if not isinstance(authorship, dict):
            continue
        author = (authorship.get("author") or {}).get("display_name")
        if author:
            authors.append(str(author))
        if len(authors) >= MAX_AUTHORS:
            break
    best_oa = work.get("best_oa_location") or {}
    pdf_url = best_oa.get("pdf_url") or primary.get("pdf_url")
    landing = primary.get("landing_page_url") or (best_oa.get("landing_page_url"))
    doi = norm_doi(work.get("doi"))
    arxiv_id = arxiv_from_openalex(work)
    cited = work.get("cited_by_count")
    return {
        "id": "openalex:" + openalex_id if openalex_id else "openalex:" + hashlib.sha1(
            title.encode("utf-8")
        ).hexdigest()[:12],
        "title": title,
        "authors": authors,
        "year": work.get("publication_year"),
        "venue": truncate_text(source.get("display_name"), 200),
        "doi": doi,
        "arxiv_id": arxiv_id,
        "openalex_id": openalex_id,
        "cited_by_count": cited if isinstance(cited, int) else None,
        "abstract": abstract_from_inverted_index(work.get("abstract_inverted_index")),
        "url": doi_url(doi) or truncate_text(landing, 500),
        "pdf_url": truncate_text(pdf_url, 500),
        "source": "openalex",
        "retrieved_at": timestamp,
    }


def arxiv_candidate(entry, timestamp: str) -> "dict | None":
    """Map one arXiv Atom entry into the session candidate schema."""
    title = truncate_text(entry.findtext("atom:title", default="", namespaces=ATOM_NS), 500)
    if not title:
        return None
    raw_id = entry.findtext("atom:id", default="", namespaces=ATOM_NS)
    arxiv_id = norm_arxiv(raw_id)
    if not arxiv_id:
        return None
    authors = []
    for author in entry.findall("atom:author", ATOM_NS):
        name = author.findtext("atom:name", default="", namespaces=ATOM_NS)
        if name:
            authors.append(name.strip())
        if len(authors) >= MAX_AUTHORS:
            break
    published = entry.findtext("atom:published", default="", namespaces=ATOM_NS)
    year = int(published[:4]) if published[:4].isdigit() else None
    pdf_url = None
    for link in entry.findall("atom:link", ATOM_NS):
        if link.get("title") == "pdf" or link.get("type") == "application/pdf":
            pdf_url = link.get("href")
            break
    journal_ref = entry.findtext("arxiv:journal_ref", default="", namespaces=ATOM_NS)
    return {
        "id": "arxiv:" + arxiv_id,
        "title": title,
        "authors": authors,
        "year": year,
        "venue": truncate_text(journal_ref, 200) or "arXiv",
        "doi": norm_doi(entry.findtext("arxiv:doi", default="", namespaces=ATOM_NS)),
        "arxiv_id": arxiv_id,
        "openalex_id": None,
        "cited_by_count": None,
        "abstract": truncate_text(entry.findtext("atom:summary", default="", namespaces=ATOM_NS)),
        "url": "https://arxiv.org/abs/" + arxiv_id,
        "pdf_url": pdf_url or ("https://arxiv.org/pdf/" + arxiv_id),
        "source": "arxiv",
        "retrieved_at": timestamp,
    }


def candidate_keys(paper: dict) -> "set[str]":
    """Return every normalized identity key a candidate can be matched by."""
    keys = set()
    if paper.get("id"):
        keys.add(str(paper["id"]).strip().lower())
    if paper.get("openalex_id"):
        keys.add(str(paper["openalex_id"]).strip().lower())
        keys.add("openalex:" + str(paper["openalex_id"]).strip().lower())
    doi = norm_doi(paper.get("doi"))
    if doi:
        keys.add(doi)
    arxiv_id = norm_arxiv(paper.get("arxiv_id"))
    if arxiv_id:
        keys.add(arxiv_id)
        keys.add("arxiv:" + arxiv_id)
    title = norm_title(paper.get("title"))
    if title:
        keys.add(title)
    return keys


def merge_candidate(target: dict, extra: dict) -> None:
    """Fill gaps in a kept candidate from a duplicate (never overwrite good data)."""
    for field in ("doi", "arxiv_id", "openalex_id", "venue", "url", "pdf_url", "abstract"):
        if not target.get(field) and extra.get(field):
            target[field] = extra[field]
    if not target.get("year") and extra.get("year"):
        target["year"] = extra["year"]
    target_cited = target.get("cited_by_count")
    extra_cited = extra.get("cited_by_count")
    if isinstance(extra_cited, int) and (not isinstance(target_cited, int) or extra_cited > target_cited):
        target["cited_by_count"] = extra_cited
    if len(extra.get("authors") or []) > len(target.get("authors") or []):
        target["authors"] = list(extra["authors"])
    if not target.get("abstract") and extra.get("abstract"):
        target["abstract"] = extra["abstract"]


def dedupe_candidates(papers: "list[dict]") -> "tuple[list[dict], int]":
    """Dedup by DOI, arXiv id and lowercased title; return (papers, merged_count)."""
    index: "dict[str, int]" = {}
    output: "list[dict]" = []
    merged = 0
    for paper in papers:
        keys = candidate_keys(paper)
        hit = None
        for key in keys:
            if key in index:
                hit = index[key]
                break
        if hit is None:
            output.append(dict(paper))
            position = len(output) - 1
            for key in keys:
                index.setdefault(key, position)
            continue
        merge_candidate(output[hit], paper)
        merged += 1
        for key in candidate_keys(output[hit]):
            index.setdefault(key, hit)
    return output, merged


# --------------------------------------------------------------------------
# Commands
# --------------------------------------------------------------------------


def cmd_init(args) -> int:
    """Create a new session directory; never overwrite an existing one."""
    question = " ".join(args.question).strip()
    if not question:
        raise ReviewError("init needs a non-empty research question")
    if len(question) > 500:
        raise ReviewError("research question is too long (max 500 characters)")
    base = os.path.abspath(os.path.expanduser(args.out_dir or DEFAULT_OUT_DIR))
    slug = slugify(question)
    session_dir = os.path.join(base, slug)
    suffix = 2
    while os.path.exists(session_dir):
        session_dir = os.path.join(base, "{0}-{1}".format(slug, suffix))
        suffix += 1
        if suffix > 999:
            raise ReviewError("too many sessions named like " + slug)
    final_slug = os.path.basename(session_dir)
    try:
        os.makedirs(session_dir)
    except OSError as exc:
        raise ReviewError("cannot create session directory {0}: {1}".format(session_dir, exc))
    timestamp = now_iso()
    state = {
        "schema_version": SCHEMA_VERSION,
        "slug": final_slug,
        "question": question,
        "out_dir": base,
        "created_at": timestamp,
        "updated_at": timestamp,
        "phase": "initialized",
        "counters": {"candidates": 0, "shortlisted": 0, "fetch_plan": 0},
        "last_search": None,
    }
    write_json(os.path.join(session_dir, STATE_FILE), state)
    write_json(
        os.path.join(session_dir, CANDIDATES_FILE),
        {"query": None, "retrieved_at": None, "total_results": 0, "count": 0, "papers": []},
    )
    write_json(
        os.path.join(session_dir, SHORTLIST_FILE),
        {"screened_at": None, "count": 0, "papers": []},
    )
    write_json(
        os.path.join(session_dir, FETCH_PLAN_FILE),
        {"planned_at": None, "count": 0, "items": []},
    )
    emit_json(
        {
            "session": session_dir,
            "slug": final_slug,
            "question": question,
            "phase": "initialized",
            "next_action": "run `search` with --limit/--year as needed",
        }
    )
    return 0


def openalex_search(
    question: str,
    limit: int,
    year_range: "dict | None",
    min_citations: int,
    venues: "list[str]",
    email: "str | None",
    timestamp: str,
) -> "tuple[list[dict], dict]":
    """Query OpenAlex and return candidates plus request metadata."""
    filters = []
    if year_range:
        if year_range["from"]:
            filters.append("from_publication_date:" + year_range["from"])
        if year_range["to"]:
            filters.append("to_publication_date:" + year_range["to"])
    if min_citations > 0:
        # OpenAlex has no >= operator, so ask for > n-1 and re-check locally.
        filters.append("cited_by_count:>" + str(min_citations - 1))
    source_ids = [v for v in venues if re.fullmatch(r"S\d+", v)]
    if source_ids:
        filters.append("locations.source.id:" + "|".join(source_ids))

    per_page = MAX_LIMIT if venues else min(limit, MAX_LIMIT)
    params = {
        "search": question,
        "per-page": per_page,
        "page": 1,
        "filter": ",".join(filters) if filters else None,
        "select": ",".join(
            [
                "id",
                "doi",
                "display_name",
                "publication_year",
                "cited_by_count",
                "authorships",
                "primary_location",
                "best_oa_location",
                "locations",
                "ids",
                "abstract_inverted_index",
            ]
        ),
    }
    params = {key: value for key, value in params.items() if value not in (None, "")}
    if email:
        params["mailto"] = email

    payload = http_get_json(OPENALEX_WORKS_URL, params)
    works = payload.get("results")
    if not isinstance(works, list):
        raise ReviewError("unexpected OpenAlex response: no `results` array")
    candidates = []
    for work in works:
        if not isinstance(work, dict):
            continue
        candidate = openalex_candidate(work, timestamp)
        if candidate:
            candidates.append(candidate)
    meta = {
        "api": "openalex",
        "endpoint": OPENALEX_WORKS_URL,
        "filters": filters,
        "per_page": per_page,
        "total_results": (payload.get("meta") or {}).get("count"),
        "returned": len(candidates),
        "polite_pool": bool(email),
    }
    return candidates, meta


def arxiv_search(question: str, limit: int, timestamp: str) -> "list[dict]":
    """Query the arXiv Atom API; callers decide whether failure is fatal."""
    params = {
        "search_query": "all:" + question,
        "start": 0,
        "max_results": max(10, min(limit, 50)),
        "sortBy": "relevance",
        "sortOrder": "descending",
    }
    raw = http_get(ARXIV_QUERY_URL, params, "application/atom+xml")
    try:
        root = ET.fromstring(raw)
    except ET.ParseError:
        raise ReviewError("arXiv returned malformed XML; rerun without --include-arxiv")
    candidates = []
    for entry in root.findall("atom:entry", ATOM_NS):
        candidate = arxiv_candidate(entry, timestamp)
        if candidate:
            candidates.append(candidate)
    return candidates


def cmd_search(args) -> int:
    """Cast the wide net: query OpenAlex (plus optional arXiv), dedup and store."""
    session_dir = resolve_session_path(args.session)
    state = load_state(session_dir)
    if args.limit < 1 or args.limit > MAX_LIMIT:
        raise ReviewError("--limit must be between 1 and {0}".format(MAX_LIMIT))
    if args.min_citations < 0:
        raise ReviewError("--min-citations must be >= 0")
    year_range = parse_year_range(args.year)
    venues = split_venues(args.venue)
    email = polite_email()
    timestamp = now_iso()

    openalex_papers, openalex_meta = openalex_search(
        state["question"], args.limit, year_range, args.min_citations, venues, email, timestamp
    )
    warnings = []
    sources = {"openalex": len(openalex_papers)}
    arxiv_papers = []
    if args.include_arxiv:
        try:
            arxiv_papers = arxiv_search(state["question"], args.limit, timestamp)
            sources["arxiv"] = len(arxiv_papers)
        except ReviewError as exc:
            # arXiv is an optional enhancement: degrade with a visible warning.
            warnings.append("arXiv skipped (optional): " + str(exc))
            sources["arxiv"] = None
            sys.stderr.write("warning: " + warnings[-1] + "\n")

    combined = openalex_papers + arxiv_papers
    if venues:
        wanted = [venue.lower() for venue in venues]
        filtered = []
        for paper in combined:
            venue_text = " ".join(
                str(part or "").lower() for part in (paper.get("venue"),)
            )
            if any(token in venue_text for token in wanted) or (
                paper.get("openalex_id") in venues
            ):
                filtered.append(paper)
        combined = filtered
    if args.min_citations > 0:
        combined = [
            paper
            for paper in combined
            if not isinstance(paper.get("cited_by_count"), int)
            or paper["cited_by_count"] >= args.min_citations
        ]

    deduped, merged = dedupe_candidates(combined)
    dropped_by_limit = max(0, len(deduped) - args.limit)
    selected = deduped[: args.limit]
    if not selected:
        raise ReviewError(
            "search returned no papers; broaden --year/--venue, lower --min-citations, "
            "or reword the research question"
        )

    query = {
        "question": state["question"],
        "limit": args.limit,
        "year": year_range["raw"] if year_range else None,
        "min_citations": args.min_citations,
        "venues": venues,
        "include_arxiv": bool(args.include_arxiv),
    }
    write_json(
        os.path.join(session_dir, CANDIDATES_FILE),
        {
            "query": query,
            "retrieved_at": timestamp,
            "total_results": openalex_meta.get("total_results"),
            "count": len(selected),
            "merged_duplicates": merged,
            "sources": sources,
            "warnings": warnings,
            "papers": selected,
        },
    )
    state["phase"] = "searched"
    state["updated_at"] = timestamp
    state["counters"] = recompute_counters(session_dir)
    state["last_search"] = dict(query, sources=sources, returned=len(selected))
    write_json(os.path.join(session_dir, STATE_FILE), state)

    if os.path.isfile(os.path.join(session_dir, SHORTLIST_FILE)):
        shortlist = read_json(os.path.join(session_dir, SHORTLIST_FILE))
        if isinstance(shortlist, dict) and shortlist.get("papers"):
            sys.stderr.write(
                "warning: shortlist.json still holds a previous screening; rerun `screen` to refresh it\n"
            )

    emit_json(
        {
            "session": session_dir,
            "phase": state["phase"],
            "candidates": len(selected),
            "merged_duplicates": merged,
            "dropped_by_limit": dropped_by_limit,
            "sources": sources,
            "warnings": warnings,
            "query": query,
            "next_action": "read candidates.json, then run `screen --include <ids>`",
        }
    )
    return 0


def load_reasons(path: "str | None") -> "dict[str, str]":
    """Load --reasons-file as {key: reason} from object or list form."""
    if not path:
        return {}
    payload = read_json(os.path.abspath(os.path.expanduser(path)))
    mapping: "dict[str, str]" = {}
    if isinstance(payload, dict) and isinstance(payload.get("reasons"), dict):
        payload = payload["reasons"]
    if isinstance(payload, dict):
        for key, value in payload.items():
            if isinstance(key, str) and key.strip():
                mapping[key.strip().lower()] = str(value).strip() if value is not None else ""
        return mapping
    if isinstance(payload, list):
        for item in payload:
            if not isinstance(item, dict):
                continue
            key = item.get("id") or item.get("key") or item.get("doi") or item.get("arxiv_id")
            if not key:
                continue
            reason = item.get("reason") or item.get("note") or ""
            mapping[str(key).strip().lower()] = str(reason).strip()
        return mapping
    raise ReviewError("--reasons-file must be an object {id: reason} or a list of {id, reason}")


def token_keys(token: str) -> "set[str]":
    """Expand one --include token into the normalized keys it may match."""
    text = token.strip().strip("\"' ")
    if not text:
        return set()
    lowered = text.lower()
    keys = {lowered}
    doi = norm_doi(text)
    if doi:
        keys.add(doi)
    arxiv_id = norm_arxiv(text)
    if arxiv_id:
        keys.add(arxiv_id)
        keys.add("arxiv:" + arxiv_id)
    title = norm_title(text)
    if title:
        keys.add(title)
    if re.fullmatch(r"w\d+", lowered):
        keys.add("openalex:" + lowered)
    return keys


def cmd_screen(args) -> int:
    """Record the agent's keepers (and optional reasons) into shortlist.json."""
    session_dir = resolve_session_path(args.session)
    state = load_state(session_dir)
    candidates_path = os.path.join(session_dir, CANDIDATES_FILE)
    papers = load_papers(candidates_path, "no candidates yet: run `search` first")
    tokens = [token for token in ",".join(args.include).split(",") if token.strip()]
    if not tokens:
        raise ReviewError("--include needs at least one id (comma-separated)")
    reasons = load_reasons(args.reasons_file)
    timestamp = now_iso()

    keyed = [(paper, candidate_keys(paper)) for paper in papers]
    shortlisted = []
    missing = []
    seen_index = set()
    for token in tokens:
        wanted = token_keys(token)
        hits = [index for index, (_, keys) in enumerate(keyed) if keys & wanted]
        if not hits:
            missing.append(token.strip())
            continue
        if len(hits) > 1:
            raise ReviewError(
                "--include token {0!r} matches {1} candidates; use a doi, arxiv id or "
                "candidate id instead".format(token.strip(), len(hits))
            )
        index = hits[0]
        if index in seen_index:
            continue
        seen_index.add(index)
        paper = dict(keyed[index][0])
        reason = None
        for key in sorted(wanted):
            if key in reasons:
                reason = reasons[key]
                break
        paper["screen_reason"] = reason
        paper["included_at"] = timestamp
        shortlisted.append(paper)
    if missing:
        raise ReviewError(
            "these --include tokens are not in candidates.json: " + ", ".join(missing)
        )
    if not shortlisted:
        raise ReviewError("screen selected no papers")

    write_json(
        os.path.join(session_dir, SHORTLIST_FILE),
        {
            "screened_at": timestamp,
            "count": len(shortlisted),
            "requested": len(tokens),
            "papers": shortlisted,
        },
    )
    state["phase"] = "screened"
    state["updated_at"] = timestamp
    state["counters"] = recompute_counters(session_dir)
    write_json(os.path.join(session_dir, STATE_FILE), state)
    if len(shortlisted) < 10 or len(shortlisted) > 25:
        sys.stderr.write(
            "warning: shortlist has {0} papers; the skill's target is 10-25 "
            "(fewer risks coverage gaps, more is unwieldy)\n".format(len(shortlisted))
        )
    emit_json(
        {
            "session": session_dir,
            "phase": state["phase"],
            "shortlisted": len(shortlisted),
            "missing": [],
            "next_action": "run `fetch` to build the read plan",
        }
    )
    return 0


def read_strategy(paper: dict) -> "dict":
    """Decide how an agent should read one paper (arXiv > PDF > DOI > abstract)."""
    arxiv_id = norm_arxiv(paper.get("arxiv_id"))
    doi = norm_doi(paper.get("doi"))
    pdf_url = paper.get("pdf_url")
    if arxiv_id:
        return {
            "strategy": "arxiv",
            "url": "https://arxiv.org/abs/" + arxiv_id,
            "pdf_url": "https://arxiv.org/pdf/" + arxiv_id,
            "fallback_url": doi_url(doi) or pdf_url,
            "note": "read the arXiv abs page, then the PDF; TeX source is available if needed",
        }
    if pdf_url:
        return {
            "strategy": "pdf",
            "url": pdf_url,
            "pdf_url": pdf_url,
            "fallback_url": doi_url(doi) or paper.get("url"),
            "note": "open-access PDF from the OpenAlex best_oa_location",
        }
    if doi:
        return {
            "strategy": "doi",
            "url": doi_url(doi),
            "pdf_url": None,
            "fallback_url": paper.get("url"),
            "note": "DOI landing page only; if the full text is paywalled, treat as abstract-only",
        }
    return {
        "strategy": "abstract-only",
        "url": paper.get("url"),
        "pdf_url": None,
        "fallback_url": None,
        "note": "no DOI, arXiv id or PDF found; read the abstract and say so in the synthesis",
    }


def cmd_fetch(args) -> int:
    """Turn the shortlist into fetch_plan.json with a read strategy per paper."""
    session_dir = resolve_session_path(args.session)
    state = load_state(session_dir)
    papers = load_papers(
        os.path.join(session_dir, SHORTLIST_FILE),
        "shortlist is empty: run `screen --include <ids>` before `fetch`",
    )
    timestamp = now_iso()
    items = []
    counts = {"arxiv": 0, "pdf": 0, "doi": 0, "abstract-only": 0}
    for paper in papers:
        strategy = read_strategy(paper)
        counts[strategy["strategy"]] = counts.get(strategy["strategy"], 0) + 1
        items.append(
            {
                "id": paper.get("id"),
                "title": paper.get("title"),
                "authors": paper.get("authors") or [],
                "year": paper.get("year"),
                "venue": paper.get("venue"),
                "doi": paper.get("doi"),
                "arxiv_id": paper.get("arxiv_id"),
                "cited_by_count": paper.get("cited_by_count"),
                "screen_reason": paper.get("screen_reason"),
                "read": strategy,
            }
        )
    write_json(
        os.path.join(session_dir, FETCH_PLAN_FILE),
        {
            "planned_at": timestamp,
            "count": len(items),
            "strategies": counts,
            "items": items,
        },
    )
    state["phase"] = "planned"
    state["updated_at"] = timestamp
    state["counters"] = recompute_counters(session_dir)
    write_json(os.path.join(session_dir, STATE_FILE), state)
    read_first = max(
        (item for item in items if isinstance(item.get("cited_by_count"), int)),
        key=lambda item: item["cited_by_count"],
        default=items[0],
    )
    emit_json(
        {
            "session": session_dir,
            "phase": state["phase"],
            "planned": len(items),
            "strategies": counts,
            "next_action": "read papers in fetch_plan.json, start with {0} ({1} citations), "
            "then write final.md".format(
                read_first.get("id"), read_first.get("cited_by_count")
            ),
        }
    )
    return 0


def cmd_status(args) -> int:
    """Report phase, paper counts and the single most useful next action."""
    session_dir = resolve_session_path(args.session)
    state = load_state(session_dir)
    counters = recompute_counters(session_dir)
    phase = state.get("phase") or "initialized"
    shortlist_path = os.path.join(session_dir, SHORTLIST_FILE)
    top = None
    if os.path.isfile(shortlist_path):
        try:
            payload = read_json(shortlist_path)
            papers = payload.get("papers", []) if isinstance(payload, dict) else payload
            cited = [
                paper
                for paper in papers or []
                if isinstance(paper, dict) and isinstance(paper.get("cited_by_count"), int)
            ]
            if cited:
                top = max(cited, key=lambda paper: paper["cited_by_count"])
        except ReviewError:
            top = None

    next_actions = {
        "initialized": "run `search` (default limit 50; add --year/--min-citations to cut noise)",
        "searched": "read candidates.json, then run `screen --include <ids>`",
        "screened": "run `fetch` to build the read plan",
        "planned": "read papers following fetch_plan.json, then write final.md",
    }
    next_action = next_actions.get(phase, "inspect state.json for an unknown phase")
    if top:
        next_action += "; start with {0} ({1} citations)".format(
            top.get("id"), top.get("cited_by_count")
        )
    if phase == "planned" and os.path.isfile(os.path.join(session_dir, FINAL_FILE)):
        next_action = "final.md exists: review the synthesis or start a new session for a new question"

    emit_json(
        {
            "session": session_dir,
            "slug": state.get("slug"),
            "question": state.get("question"),
            "phase": phase,
            "candidates": counters["candidates"],
            "shortlisted": counters["shortlisted"],
            "fetch_plan": counters["fetch_plan"],
            "final_written": os.path.isfile(os.path.join(session_dir, FINAL_FILE)),
            "updated_at": state.get("updated_at"),
            "next_action": next_action,
        }
    )
    return 0


def cmd_list_sessions(args) -> int:
    """List sessions under an out-dir, newest first."""
    base = os.path.abspath(os.path.expanduser(args.out_dir or DEFAULT_OUT_DIR))
    if not os.path.isdir(base):
        raise ReviewError("no session root at {0}: run `init` first or pass --out-dir".format(base))
    sessions = []
    warnings = []
    for name in sorted(os.listdir(base)):
        directory = os.path.join(base, name)
        if not os.path.isdir(directory):
            continue
        state_path = os.path.join(directory, STATE_FILE)
        if not os.path.isfile(state_path):
            continue
        try:
            state = read_json(state_path)
        except ReviewError as exc:
            warnings.append(str(exc))
            continue
        if not isinstance(state, dict):
            warnings.append("invalid state.json in " + directory)
            continue
        sessions.append(
            {
                "slug": state.get("slug") or name,
                "question": state.get("question"),
                "phase": state.get("phase"),
                "updated_at": state.get("updated_at"),
                "session": directory,
            }
        )
    sessions.sort(key=lambda item: str(item.get("updated_at") or ""), reverse=True)
    if not sessions:
        raise ReviewError("no sessions found under {0}: run `init` first".format(base))
    emit_json({"out_dir": base, "count": len(sessions), "sessions": sessions, "warnings": warnings})
    return 0


# --------------------------------------------------------------------------
# Argument parsing
# --------------------------------------------------------------------------


def build_parser() -> argparse.ArgumentParser:
    """Build the CLI surface; every subcommand carries its own --help text."""
    parser = argparse.ArgumentParser(
        prog="literature_review.py",
        description=(
            "Two-pass literature review helper: session state plus OpenAlex/arXiv search. "
            "Screening, reading and synthesis stay with the agent."
        ),
        epilog=(
            "Example: init \"what makes sparse autoencoders interpretable\" then "
            "search ./literature-reviews/<slug> --limit 50 --year 2023-2026"
        ),
    )
    subparsers = parser.add_subparsers(dest="command", metavar="command")
    subparsers.required = True

    init_parser = subparsers.add_parser(
        "init",
        help="create a session directory for a research question",
        description="Create ./literature-reviews/<slug>/ with state.json and empty phase files.",
    )
    init_parser.add_argument("question", nargs="+", help="research question (quote it or pass words)")
    init_parser.add_argument(
        "--out-dir",
        default=DEFAULT_OUT_DIR,
        help="root directory for sessions (default: ./" + DEFAULT_OUT_DIR + ")",
    )
    init_parser.set_defaults(func=cmd_init)

    search_parser = subparsers.add_parser(
        "search",
        help="query OpenAlex (and optionally arXiv) and write candidates.json",
        description=(
            "Query https://api.openalex.org/works with the session question, dedup by "
            "doi/arxiv_id/title, and store at most --limit candidates."
        ),
    )
    search_parser.add_argument("session", help="session directory from `init`")
    search_parser.add_argument(
        "--limit", type=int, default=DEFAULT_LIMIT, help="max candidates to keep (1-200, default 50)"
    )
    search_parser.add_argument(
        "--year", default=None, help="publication year or range: 2023, 2023-2026, 2023-, -2026"
    )
    search_parser.add_argument(
        "--min-citations", type=int, default=0, help="drop papers below this citation count (default 0)"
    )
    search_parser.add_argument(
        "--venue",
        action="append",
        default=None,
        help="venue name substring or OpenAlex source id (repeatable / comma-separated)",
    )
    search_parser.add_argument(
        "--include-arxiv",
        action="store_true",
        help="also query export.arxiv.org; degrades to OpenAlex-only if arXiv is unreachable",
    )
    search_parser.set_defaults(func=cmd_search)

    screen_parser = subparsers.add_parser(
        "screen",
        help="record the agent's keepers into shortlist.json",
        description=(
            "Match --include tokens against candidates.json by candidate id, DOI, arXiv id "
            "or exact title, then write shortlist.json."
        ),
    )
    screen_parser.add_argument("session", help="session directory")
    screen_parser.add_argument(
        "--include",
        nargs="+",
        required=True,
        help="candidate ids / DOIs / arXiv ids / exact titles (comma-separated or space-separated)",
    )
    screen_parser.add_argument(
        "--reasons-file",
        default=None,
        help="JSON file: {id: reason} or [{id, reason}]; reasons land in shortlist.json",
    )
    screen_parser.set_defaults(func=cmd_screen)

    fetch_parser = subparsers.add_parser(
        "fetch",
        help="write fetch_plan.json with one read strategy per shortlisted paper",
        description=(
            "Map each shortlisted paper to arxiv / pdf / doi / abstract-only, "
            "with the URL the agent should open."
        ),
    )
    fetch_parser.add_argument("session", help="session directory")
    fetch_parser.set_defaults(func=cmd_fetch)

    status_parser = subparsers.add_parser(
        "status",
        help="show phase, counts and the next action as JSON",
        description="Recompute paper counts from disk and report the single next action.",
    )
    status_parser.add_argument("session", help="session directory")
    status_parser.set_defaults(func=cmd_status)

    list_parser = subparsers.add_parser(
        "list-sessions",
        help="list sessions under an out-dir, newest first",
        description="Scan <out-dir>/*/state.json and print the surviving sessions.",
    )
    list_parser.add_argument(
        "--out-dir",
        default=DEFAULT_OUT_DIR,
        help="root directory holding sessions (default: ./" + DEFAULT_OUT_DIR + ")",
    )
    list_parser.set_defaults(func=cmd_list_sessions)

    return parser


def main(argv: "list[str] | None" = None) -> int:
    """Parse arguments and dispatch; convert ReviewError into a clean exit 1."""
    parser = build_parser()
    args = parser.parse_args(argv)
    try:
        return args.func(args)
    except ReviewError as exc:
        fail(str(exc))
    except BrokenPipeError:  # pragma: no cover - piping into head
        return 0
    return 0


if __name__ == "__main__":
    try:
        raise SystemExit(main())
    except KeyboardInterrupt:  # pragma: no cover
        sys.stderr.write("interrupted\n")
        raise SystemExit(130)
