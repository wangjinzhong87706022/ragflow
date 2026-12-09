"""Regression tests for the merge-stage fact-preservation guard (P1-3).

Covers ``_struct_fact_tokens`` / ``_struct_merge_descriptions_by_fact`` /
``_struct_apply_description_integrity`` in structure.py.

The module is loaded under an isolated package name so the directory-level
conftest stubs (which target wiki_incremental) cannot interfere.
"""

import importlib.util
import json
import os
import sys
from types import ModuleType, SimpleNamespace

import pytest

_TEST_DIR = os.path.dirname(os.path.abspath(__file__))
_MODULE_PATH = os.path.normpath(
    os.path.join(_TEST_DIR, "../../../../../rag/advanced_rag/knowlege_compile/structure.py")
)
_PKG = "_kc_merge_integrity"


@pytest.fixture(scope="module")
def structure():
    """Load the real structure.py with deep dependencies stubbed."""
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


def _doc(payload: dict, kind: str = "entity") -> dict:
    return {
        "id": "row-1",
        "knowledge_graph_kwd": kind,
        "content_with_weight": json.dumps(payload, ensure_ascii=False),
        "source_chunk_ids": ["chunk-1"],
    }


# ---- token extraction -------------------------------------------------------

def test_fact_tokens_capture_numbers_with_units_and_identifiers(structure):
    tokens = structure._struct_fact_tokens(
        "水库总库容 1.2 亿立方米，设计洪水位 137.5 米，防御标准为三级，管线编号 PUMP_A1。"
    )
    assert "1.2 亿立方米" in tokens
    assert "137.5 米" in tokens
    assert "三级" in tokens
    assert "PUMP_A1" in tokens


def test_fact_tokens_distinguish_magnitude_and_time_unit(structure):
    """The original bare-number regex failed both of these cases."""
    assert structure._struct_fact_tokens("总库容 1.2 亿立方米") != structure._struct_fact_tokens(
        "总库容 1.2 万立方米"
    )
    assert structure._struct_fact_tokens("复核标准为 100 年一遇") != structure._struct_fact_tokens(
        "复核标准为 100 天一遇"
    )


def test_fact_tokens_ignore_prose_and_single_letters(structure):
    assert structure._struct_fact_tokens("该水库由主管部门统一管理。") == []
    assert structure._struct_fact_tokens("Line A and Item B are visible.") == []


def test_fact_tokens_are_ordered_and_deduplicated(structure):
    tokens = structure._struct_fact_tokens("水位 88.0 米，水位 88.0 米，库容 2.0 亿立方米")
    assert tokens.count("88.0 米") == 1
    assert tokens.index("88.0 米") < tokens.index("2.0 亿立方米")


# ---- deterministic description merge ---------------------------------------

def test_merge_descriptions_keeps_candidate_that_already_covers_everything(structure):
    # The proposal's version of this test omitted 138.2 米 from `merged` while
    # a candidate carried it, so the guard correctly appended it and the
    # assertion `out == merged` could never hold.
    merged = "总库容 1.2 亿立方米，设计洪水位 137.5 米，复核标准 100 年一遇，坝顶高程 138.2 米。"
    out = structure._struct_merge_descriptions_by_fact(
        merged,
        "总库容 1.2 亿立方米，设计洪水位 137.5 米。",
        "复核标准 100 年一遇，坝顶高程 138.2 米。",
    )
    assert out == merged


def test_merge_descriptions_appends_original_that_still_carries_a_fact(structure):
    merged = "总库容 1.2 亿立方米，设计洪水位 137.5 米。"
    out = structure._struct_merge_descriptions_by_fact(
        merged,
        merged,
        "复核洪水标准为 100 年一遇，坝顶高程 138.2 米。",
    )
    assert "138.2 米" in out
    assert "100 年" in out


# ---- the guard --------------------------------------------------------------

def test_guard_restores_facts_dropped_by_the_llm_merge(structure):
    existing = _doc({"name": "某水库", "description": "总库容 1.2 亿立方米，设计洪水位 137.5 米。"})
    incoming = _doc({"name": "某水库", "description": "复核洪水标准为 100 年一遇，坝顶高程 138.2 米。"})
    merged = {"name": "某水库", "description": "总库容 1.2 亿立方米，设计洪水位 137.5 米。"}

    out = structure._struct_apply_description_integrity(existing, [incoming], merged)

    assert "138.2 米" in out["description"]
    assert "100 年" in out["description"]
    assert "137.5 米" in out["description"]


def test_guard_restores_changed_unit(structure):
    """A magnitude change must not be treated as an already-covered fact."""
    existing = _doc({"description": "总库容 1.2 亿立方米。"})
    incoming = _doc({"description": "总库容 1.2 万立方米。"})
    merged = {"description": "总库容 1.2 万立方米。"}

    out = structure._struct_apply_description_integrity(existing, [incoming], merged)

    assert "1.2 亿立方米" in out["description"]


def test_guard_is_a_noop_when_no_fact_is_lost(structure):
    existing = _doc({"description": "总库容 1.2 亿立方米，设计洪水位 137.5 米。"})
    incoming = _doc({"description": "复核洪水标准为 100 年一遇。"})
    merged = {"description": "总库容 1.2 亿立方米，设计洪水位 137.5 米，复核洪水标准为 100 年一遇。"}

    out = structure._struct_apply_description_integrity(existing, [incoming], merged)

    assert out["description"] == merged["description"]


def test_guard_never_invents_content_outside_the_inputs(structure):
    existing = _doc({"description": "总库容 1.2 亿立方米。"})
    incoming = _doc({"description": "坝顶高程 138.2 米。"})
    merged = {"description": "总库容 1.2 亿立方米。"}

    out = structure._struct_apply_description_integrity(existing, [incoming], merged)

    appended = out["description"][len(merged["description"]):].strip()
    assert appended in existing["content_with_weight"] or appended in incoming["content_with_weight"]
    assert "999" not in out["description"]


def test_guard_handles_payloads_without_description(structure):
    existing = _doc({"name": "某水库"})
    incoming = _doc({"name": "某水库"})
    merged = {"name": "某水库"}
    assert structure._struct_apply_description_integrity(existing, [incoming], merged) == merged


def test_guard_output_length_is_bounded(structure):
    existing = _doc({"description": "总库容 1.2 亿立方米，设计洪水位 137.5 米。"})
    incoming = _doc({"description": "复核洪水标准为 100 年一遇，坝顶高程 138.2 米。"})
    merged = {"description": "总库容 1.2 亿立方米。"}
    out = structure._struct_apply_description_integrity(existing, [incoming], merged)
    assert len(out["description"]) <= sum(
        len(d["content_with_weight"]) for d in (existing, incoming)
    ) + len(merged["description"])


# ---- regressions on existing behaviour -------------------------------------

def test_exact_entity_merge_keeps_both_descriptions(structure):
    short = _doc({"description": "总库容 1.2 亿立方米。"})
    long = _doc({"description": "总库容 1.2 亿立方米，设计洪水位 137.5 米。"})
    out = structure._struct_merge_exact_entity_payload(short, long)
    assert "1.2 亿立方米" in out["description"]
    assert "137.5 米" in out["description"]


def test_relation_source_target_invariant_is_untouched(structure):
    existing = _doc({"source": "A", "target": "B", "description": "关系描述 1.0 米。"}, kind="relation")
    merged = {"source": "X", "target": "Y", "description": "关系描述 1.0 米。"}
    out = structure._struct_apply_merge_invariants(existing, merged)
    assert out["source"] == "A"
    assert out["target"] == "B"


def test_merge_prompt_requires_fact_preservation(structure):
    prompt = structure.MERGE_SYSTEM_PROMPT
    assert "keep every concrete fact" in prompt
    assert "vague summary" in prompt
    assert "Rule 2 applies only to genuinely conflicting values" in prompt
