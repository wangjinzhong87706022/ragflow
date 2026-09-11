#
#  Copyright 2025 The InfiniFlow Authors. All Rights Reserved.
#
#  Licensed under the Apache License, Version 2.0 (the "License");
#  you may not use this file except in compliance with the License.
#  You may obtain a copy of the License at
#
#      http://www.apache.org/licenses/LICENSE-2.0
#
#  Unless required by applicable law or agreed to in writing, software
#  distributed under the License is distributed on an "AS IS" BASIS,
#  WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
#  See the License for the specific language governing permissions and
#  limitations under the License.
#
from concurrent.futures import ThreadPoolExecutor, as_completed
import logging
import re

from PIL import Image

from common.constants import LLMType
from api.db.services.llm_service import LLMBundle
from api.db.joint_services.tenant_model_service import get_tenant_default_model_by_type
from common.connection_utils import timeout
from rag.app.picture import vision_llm_chunk as picture_vision_llm_chunk
from rag.prompts.generator import (
    vision_llm_figure_describe_prompt,
    vision_llm_figure_describe_prompt_with_context,
    vision_llm_table_describe_prompt,
)
from rag.nlp import append_context2table_image4pdf
from rag.utils.lazy_image import ensure_pil_image, open_image_for_processing, is_image_like


def vision_figure_parser_figure_data_wrapper(figures_data_without_positions):
    if not figures_data_without_positions:
        return []
    res = []
    for figure_data in figures_data_without_positions:
        img = ensure_pil_image(figure_data[1])
        if not isinstance(img, Image.Image):
            continue
        res.append(
            (
                (img, [figure_data[0]]),
                [(0, 0, 0, 0, 0)],
            )
        )
    return res


def _normalize_vision_language(lang):
    return lang or "English"


def vision_figure_parser_docx_wrapper(sections, tbls, callback=None, lang="English", **kwargs):
    lang = _normalize_vision_language(lang)
    if not sections:
        return tbls
    try:
        vision_model_config = get_tenant_default_model_by_type(kwargs["tenant_id"], LLMType.VISION)
        vision_model = LLMBundle(kwargs["tenant_id"], vision_model_config, lang=lang)
        callback(0.7, "Visual model detected. Attempting to enhance figure extraction...")
    except Exception:
        vision_model = None
    if vision_model:
        figures_data = vision_figure_parser_figure_data_wrapper(sections)
        try:
            docx_vision_parser = VisionFigureParser(
                vision_model=vision_model,
                figures_data=figures_data,
                lang=lang,
                **kwargs,
            )
            boosted_figures = docx_vision_parser(callback=callback)
            tbls.extend(boosted_figures)
        except Exception as e:
            callback(0.8, f"Visual model error: {e}. Skipping figure parsing enhancement.")
    return tbls


def vision_figure_parser_figure_xlsx_wrapper(images, callback=None, lang="English", **kwargs):
    lang = _normalize_vision_language(lang)
    tbls = []
    if not images:
        return []
    try:
        vision_model_config = get_tenant_default_model_by_type(kwargs["tenant_id"], LLMType.VISION)
        vision_model = LLMBundle(kwargs["tenant_id"], vision_model_config, lang=lang)
        callback(0.2, "Visual model detected. Attempting to enhance Excel image extraction...")
    except Exception:
        vision_model = None
    if vision_model:
        figures_data = [
            (
                (
                    img["image"],  # Image.Image or LazyImage (converted by ensure_pil_image)
                    [img["image_description"]],  # description list (must be list)
                ),
                [
                    (0, 0, 0, 0, 0)  # dummy position
                ],
            )
            for img in images
        ]
        try:
            parser = VisionFigureParser(
                vision_model=vision_model,
                figures_data=figures_data,
                lang=lang,
                **kwargs,
            )
            callback(0.22, "Parsing images...")
            boosted_figures = parser(callback=callback)
            tbls.extend(boosted_figures)
        except Exception as e:
            callback(0.25, f"Excel visual model error: {e}. Skipping vision enhancement.")
    return tbls


def _looks_like_vision_table(text):
    """Detect the figure prompt's structured output that identifies the image as a table
    (MODE 1: ``- Visual Type: 表格``), which should be re-transcribed as a Markdown table."""
    return bool(re.search(r"- Visual Type:\s*(表格|table)", text or "", re.IGNORECASE))


def _retranscribe_vision_tables(items, vision_model, lang, callback, kwargs):
    """Re-transcribe figure crops whose vision description identifies them as tables,
    replacing the structured figure output with a unified Markdown table. Items whose
    re-transcription fails or returns empty keep their original description."""
    entries = [(idx, item) for idx, item in enumerate(items) if _looks_like_vision_table(item[0][1])]
    if not entries:
        return items, 0
    table_data = []
    for _, entry in entries:
        (img, _), *rest = entry
        table_data.append(((img, [""]), rest[0]) if rest else (img, [""]))
    try:
        vision_parser = VisionFigureParser(
            vision_model=vision_model,
            figures_data=table_data,
            lang=lang,
            prompt=vision_llm_table_describe_prompt(language=lang),
            **kwargs,
        )
        boosted = vision_parser(callback=callback)
    except Exception:
        return items, 0
    new_items = list(items)
    replaced = 0
    for (idx, entry), boosted_item in zip(entries, boosted):
        if not boosted_item:
            continue
        (img, vlm_text), *_ = boosted_item
        if isinstance(vlm_text, str) and vlm_text.strip():
            new_items[idx] = ((img, vlm_text), entry[1]) if len(entry) == 2 else ((img, vlm_text),)
            replaced += 1
    return new_items, replaced


def vision_figure_parser_pdf_wrapper(tbls, callback=None, lang="English", **kwargs):
    lang = _normalize_vision_language(lang)
    if not tbls:
        return []
    sections = kwargs.get("sections")
    parser_config = kwargs.get("parser_config", {})
    context_size = max(0, int(parser_config.get("image_context_size", 0) or 0))
    try:
        vision_model_config = get_tenant_default_model_by_type(kwargs["tenant_id"], LLMType.VISION)
        vision_model = LLMBundle(kwargs["tenant_id"], vision_model_config, lang=lang)
        callback(0.7, "Visual model detected. Attempting to enhance figure extraction...")
    except Exception:
        vision_model = None
    if vision_model:

        def is_figure_item(item):
            return is_image_like(item[0][0]) and isinstance(item[0][1], list)

        def is_table_item(item):
            return is_image_like(item[0][0]) and isinstance(item[0][1], str)

        figures_data = [item for item in tbls if is_figure_item(item)]
        figure_contexts = []
        if sections and figures_data and context_size > 0:
            figure_contexts = append_context2table_image4pdf(
                sections,
                figures_data,
                context_size,
                return_context=True,
            )
        # Optional vision enhancement for tables (parser_config["table_vision_enhance"]):
        # transcribe each TSR table crop with the vision model and replace the OCR/TSR
        # text with a markdown table. Runs before the figure pass so figure items still
        # carry a list payload (is_table_item stays False for them); on any failure the
        # original TSR output is kept.
        # The flag may arrive at the top level (document-level API merges parser_config.ext
        # into the top level) or nested under ext (dataset-level API keeps it nested).
        table_vision_flag = parser_config.get("table_vision_enhance")
        if table_vision_flag is None:
            table_vision_flag = (parser_config.get("ext") or {}).get("table_vision_enhance")
        enable_table_vision = str(table_vision_flag or "").lower() in ("1", "true", "yes")
        table_entries = [item for item in tbls if is_table_item(item)] if enable_table_vision else []
        table_data = []
        for entry in table_entries:
            (img, _), *rest = entry
            table_data.append(((img, [""]), rest[0]) if rest else (img, [""]))
        try:
            if table_data:
                table_vision_parser = VisionFigureParser(
                    vision_model=vision_model,
                    figures_data=table_data,
                    lang=lang,
                    prompt=vision_llm_table_describe_prompt(language=lang),
                    **kwargs,
                )
                boosted_tables = table_vision_parser(callback=callback)
                replaced = 0
                if boosted_tables:
                    new_tbls = []
                    table_iter = iter(boosted_tables)
                    for item in tbls:
                        if not is_table_item(item):
                            new_tbls.append(item)
                            continue
                        try:
                            (img, vlm_text), *_ = next(table_iter)
                        except StopIteration:
                            new_tbls.append(item)
                            continue
                        if isinstance(vlm_text, str) and vlm_text.strip():
                            new_tbls.append(((img, vlm_text), item[1]) if len(item) == 2 else ((img, vlm_text),))
                            replaced += 1
                        else:
                            new_tbls.append(item)
                    tbls = new_tbls
                if replaced:
                    logging.info("Vision model transcribed %d table(s) with markdown output.", replaced)

            docx_vision_parser = VisionFigureParser(
                vision_model=vision_model,
                figures_data=figures_data,
                figure_contexts=figure_contexts,
                context_size=context_size,
                lang=lang,
                **kwargs,
            )
            boosted_figures = docx_vision_parser(callback=callback)
            tbls = [item for item in tbls if not is_figure_item(item)]
            tbls.extend(boosted_figures)

            # Re-transcribe figure crops the vision model identified as tables
            # (output contains "- Visual Type: 表格") with the table prompt, so
            # their output is a unified Markdown table instead of a structured
            # figure description.
            tbls, retranscribed = _retranscribe_vision_tables(tbls, vision_model, lang, callback, kwargs)
            if retranscribed:
                logging.info("Vision model re-transcribed %d table-like figure(s) with markdown output.", retranscribed)
        except Exception as e:
            callback(0.8, f"Visual model error: {e}. Skipping figure parsing enhancement.")
    return tbls


def vision_figure_parser_docx_wrapper_naive(chunks, idx_lst, callback=None, lang="English", **kwargs):
    lang = _normalize_vision_language(lang)
    if not chunks:
        return []
    try:
        vision_model_config = get_tenant_default_model_by_type(kwargs["tenant_id"], LLMType.VISION)
        vision_model = LLMBundle(kwargs["tenant_id"], vision_model_config, lang=lang)
        callback(0.7, "Visual model detected. Attempting to enhance figure extraction...")
    except Exception:
        vision_model = None
    if vision_model:

        @timeout(30, 3)
        def worker(idx, ck):
            img, close_after = open_image_for_processing(ck.get("image"), allow_bytes=True)
            if not isinstance(img, Image.Image):
                return idx, ""
            context_above = ck.get("context_above", "")
            context_below = ck.get("context_below", "")
            if context_above or context_below:
                prompt = vision_llm_figure_describe_prompt_with_context(
                    # context_above + caption if any
                    context_above=ck.get("context_above") + ck.get("text", ""),
                    context_below=ck.get("context_below"),
                    language=lang,
                )
                logging.info(f"[VisionFigureParser] figure={idx} context_above_len={len(context_above)} context_below_len={len(context_below)} prompt=with_context")
            else:
                prompt = vision_llm_figure_describe_prompt(language=lang)
                logging.info(f"[VisionFigureParser] figure={idx} context_len=0 prompt=default")

            try:
                description_text = picture_vision_llm_chunk(
                    binary=img,
                    vision_model=vision_model,
                    prompt=prompt,
                    callback=callback,
                )
                return idx, description_text
            finally:
                if close_after and isinstance(img, Image.Image):
                    try:
                        img.close()
                    except Exception:
                        pass

        with ThreadPoolExecutor(max_workers=10) as executor:
            futures = [executor.submit(worker, idx, chunks[idx]) for idx in idx_lst]

            for future in as_completed(futures):
                idx, description = future.result()
                chunks[idx]["text"] += description


shared_executor = ThreadPoolExecutor(max_workers=10)


class VisionFigureParser:
    def __init__(self, vision_model, figures_data, *args, **kwargs):
        self.vision_model = vision_model
        self.language = kwargs.get("lang") or "English"
        self.figure_contexts = kwargs.get("figure_contexts") or []
        self.context_size = max(0, int(kwargs.get("context_size", 0) or 0))
        self.prompt = kwargs.get("prompt")
        self._extract_figures_info(figures_data)
        assert len(self.figures) == len(self.descriptions)
        assert not self.positions or (len(self.figures) == len(self.positions))

    def _extract_figures_info(self, figures_data):
        self.figures = []
        self.descriptions = []
        self.positions = []

        for item in figures_data:
            # position
            if len(item) == 2 and isinstance(item[0], tuple) and len(item[0]) == 2 and isinstance(item[1], list) and isinstance(item[1][0], tuple) and len(item[1][0]) == 5:
                img_desc = item[0]
                img = ensure_pil_image(img_desc[0])
                if img is None:
                    continue
                assert len(img_desc) == 2 and isinstance(img_desc[1], list), "Should be (figure, [description])"
                self.figures.append(img)
                self.descriptions.append(img_desc[1])
                self.positions.append(item[1])
            else:
                img = ensure_pil_image(item[0])
                if img is None:
                    continue
                assert len(item) == 2 and isinstance(item[1], list), f"Unexpected form of figure data: get {len(item)=}, {item=}"
                self.figures.append(img)
                self.descriptions.append(item[1])

    def _assemble(self):
        self.assembled = []
        self.has_positions = len(self.positions) != 0
        for i in range(len(self.figures)):
            figure = self.figures[i]
            desc = self.descriptions[i]
            pos = self.positions[i] if self.has_positions else None

            figure_desc = (figure, desc)

            if pos is not None:
                self.assembled.append((figure_desc, pos))
            else:
                self.assembled.append((figure_desc,))

        return self.assembled

    def __call__(self, **kwargs):
        callback = kwargs.get("callback", lambda prog, msg: None)

        @timeout(30, 3)
        def process(figure_idx, figure_binary):
            context_above = ""
            context_below = ""
            if figure_idx < len(self.figure_contexts):
                context_above, context_below = self.figure_contexts[figure_idx]
            if self.prompt:
                prompt = self.prompt
            elif context_above or context_below:
                prompt = vision_llm_figure_describe_prompt_with_context(
                    context_above=context_above,
                    context_below=context_below,
                    language=self.language,
                )
                logging.info(
                    f"[VisionFigureParser] figure={figure_idx} context_size={self.context_size} context_above_len={len(context_above)} context_below_len={len(context_below)} prompt=with_context"
                )
            else:
                prompt = vision_llm_figure_describe_prompt(language=self.language)
                logging.info(f"[VisionFigureParser] figure={figure_idx} context_size={self.context_size} context_len=0 prompt=default")
            description_text = picture_vision_llm_chunk(
                binary=figure_binary,
                vision_model=self.vision_model,
                prompt=prompt,
                callback=callback,
            )
            return figure_idx, description_text

        futures = []
        for idx, img_binary in enumerate(self.figures or []):
            futures.append(shared_executor.submit(process, idx, img_binary))

        for future in as_completed(futures):
            figure_num, txt = future.result()
            if txt:
                self.descriptions[figure_num] = txt + "\n".join(self.descriptions[figure_num])

        self._assemble()

        return self.assembled
