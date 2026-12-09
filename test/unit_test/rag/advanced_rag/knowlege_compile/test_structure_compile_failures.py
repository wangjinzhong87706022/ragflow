"""Regression tests for compile-batch failure visibility (P1-4).

A batch that fails must stay distinguishable from a batch that legitimately
produced nothing, and the failure must reach the caller's summary.
"""

import importlib.util
import os
import sys
from types import ModuleType, SimpleNamespace

import pytest

_TEST_DIR = os.path.dirname(os.path.abspath(__file__))
_MODULE_PATH = os.path.normpath(
    os.path.join(_TEST_DIR, "../../../../../rag/advanced_rag/knowlege_compile/structure.py")
)
_PKG = "_kc_compile_failures"


@pytest.fixture(scope="module")
def structure():
    pkg = ModuleType(_PKG)
    pkg.__path__ = []
    sys.modules[_PKG] = pkg

    common_mod = ModuleType(f"{_PKG}._common")
    common_mod.build_chunk_batches = lambda *a, **k: ([], {})
    common_mod.encode = lambda *a, **k: []
    common_mod.find_vec_field = lambda *a, **k: "q_1_vec"
    common_mod.stable_row_id = lambda *a, **k: "row-id"
    common_mod.tokenize_for_search = lambda *a, **k: []
    common_mod.union_ordered = lambda *a, **k: []
    common_mod.knowledge_compile_gen_conf = lambda *a, **k: {}
    common_mod.env_float = lambda *a, **k: 0.0
    common_mod.env_int = lambda *a, **k: 0

    async def _pipeline(batches, *, process_batch, aggregate=None, max_workers=6, callback=None, log_prefix=""):
        results = [await process_batch(batch, i, len(batches)) for i, batch in enumerate(batches)]
        return aggregate(results) if aggregate else results

    common_mod.run_chunked_pipeline = _pipeline
    sys.modules[f"{_PKG}._common"] = common_mod

    exc = sys.modules.get("common.exceptions") or ModuleType("common.exceptions")
    if not hasattr(exc, "TaskCanceledException"):
        exc.TaskCanceledException = type("TaskCanceledException", (Exception,), {})
    sys.modules["common.exceptions"] = exc

    xxhash = ModuleType("xxhash")
    xxhash.xxh64 = lambda value: SimpleNamespace(hexdigest=lambda: "test-hash")
    sys.modules["xxhash"] = xxhash

    token_utils = ModuleType("common.token_utils")
    token_utils.num_tokens_from_string = lambda text: len(text)
    sys.modules["common.token_utils"] = token_utils

    spec = importlib.util.spec_from_file_location(f"{_PKG}.structure", _MODULE_PATH)
    module = importlib.util.module_from_spec(spec)
    module.__package__ = _PKG
    sys.modules[f"{_PKG}.structure"] = module
    spec.loader.exec_module(module)
    return module


def _one_batch(monkeypatch, structure):
    monkeypatch.setattr(
        structure,
        "_build_chunk_batches",
        lambda *a, **k: ([[{"chunk_id": "c1", "text": "hello"}]], {}),
        raising=False,
    )
    monkeypatch.setattr(structure, "_struct_payload_description", lambda p: "desc", raising=False)
    monkeypatch.setattr(
        structure,
        "_struct_to_doc_storage_doc",
        lambda *a, **k: {"id": "doc-row"},
        raising=False,
    )


async def _compile(structure):
    return await structure.compile_structure_from_text(
        [{"id": "c1", "text": "hello"}],
        {"type": "hypergraph"},
        SimpleNamespace(),
        SimpleNamespace(),
        "doc-1",
    )


# ---- the failure carrier ---------------------------------------------------

def test_rechunked_docs_defaults_to_success(structure):
    docs = structure._RechunkedDocs()
    assert docs.failed is False
    assert docs.failure_reason is None
    assert docs.failed_batch_ids == []
    assert list(docs) == []


def test_aggregate_keeps_rows_and_reports_failures(structure):
    ok = structure._RechunkedDocs([{"id": "a"}], [{"id": "chunk-1"}])
    bad = structure._RechunkedDocs(
        rechunked_chunks=[{"id": "chunk-2"}],
        failed=True,
        failure_reason="extraction failed: boom",
        failed_batch_ids=[3],
    )

    out = structure._struct_aggregate_batches([ok, bad])

    assert [d["id"] for d in out] == ["a"]
    assert out.failed is True
    assert out.failure_reason == "extraction failed: boom"
    assert out.failed_batch_ids == [3]
    assert len(out.rechunked_chunks) == 2


def test_aggregate_reports_failure_without_batch_id(structure):
    """Config-level failures have no batch id but are still failures."""
    bad = structure._RechunkedDocs(failed=True, failure_reason="invalid parser_config JSON")
    out = structure._struct_aggregate_batches([bad])
    assert out.failed is True
    assert out.failed_batch_ids == []
    assert "invalid parser_config" in out.failure_reason


def test_aggregate_of_all_successful_batches_reports_no_failure(structure):
    a = structure._RechunkedDocs([{"id": "a"}])
    b = structure._RechunkedDocs([{"id": "b"}])
    out = structure._struct_aggregate_batches([a, b])
    assert out.failed is False
    assert out.failed_batch_ids == []
    assert out.failure_reason is None


def test_empty_batch_is_not_a_failure(structure):
    out = structure._struct_aggregate_batches([structure._RechunkedDocs()])
    assert out.failed is False
    assert list(out) == []


# ---- compile_structure_from_text -------------------------------------------

@pytest.mark.asyncio
async def test_extraction_failure_is_reported_not_swallowed(structure, monkeypatch):
    async def _boom(*args, **kwargs):
        raise RuntimeError("llm exploded")

    _one_batch(monkeypatch, structure)
    monkeypatch.setattr(structure, "_struct_extract_hypergraph", _boom, raising=False)

    result = await _compile(structure)

    assert result.failed is True
    assert "extraction failed" in (result.failure_reason or "")
    assert result.failed_batch_ids == [0]
    assert list(result) == []


@pytest.mark.asyncio
async def test_embedding_failure_is_reported(structure, monkeypatch):
    async def _extract(*args, **kwargs):
        return ([{"name": "n", "description": "d"}], [], {}, [])

    async def _embed_fail(*args, **kwargs):
        raise RuntimeError("embedding service down")

    _one_batch(monkeypatch, structure)
    monkeypatch.setattr(structure, "_struct_extract_hypergraph", _extract, raising=False)
    monkeypatch.setattr(structure, "_struct_embed", _embed_fail, raising=False)

    result = await _compile(structure)

    assert result.failed is True
    assert "embedding failed" in (result.failure_reason or "")


@pytest.mark.asyncio
async def test_embedding_count_mismatch_is_reported(structure, monkeypatch):
    async def _extract(*args, **kwargs):
        return ([{"name": "n", "description": "d"}], [], {}, [])

    async def _embed_short(*args, **kwargs):
        return []

    _one_batch(monkeypatch, structure)
    monkeypatch.setattr(structure, "_struct_extract_hypergraph", _extract, raising=False)
    monkeypatch.setattr(structure, "_struct_embed", _embed_short, raising=False)

    result = await _compile(structure)

    assert result.failed is True
    assert "embedding count mismatch" in (result.failure_reason or "")


@pytest.mark.asyncio
async def test_successful_compile_reports_no_failure(structure, monkeypatch):
    async def _extract(*args, **kwargs):
        return ([{"name": "n", "description": "d"}], [], {"c1": "c1"}, [])

    async def _embed(*args, **kwargs):
        return [[0.0, 0.0]]

    _one_batch(monkeypatch, structure)
    monkeypatch.setattr(structure, "_struct_extract_hypergraph", _extract, raising=False)
    monkeypatch.setattr(structure, "_struct_embed", _embed, raising=False)

    result = await _compile(structure)

    assert result.failed is False
    assert result.failed_batch_ids == []
    assert len(result) == 1


@pytest.mark.asyncio
async def test_invalid_parser_config_is_reported(structure, monkeypatch):
    result = await structure.compile_structure_from_text(
        [{"id": "c1", "text": "hello"}],
        "not-json",
        SimpleNamespace(),
        SimpleNamespace(),
        "doc-1",
    )
    assert result.failed is True
    assert "invalid parser_config JSON" in (result.failure_reason or "")
