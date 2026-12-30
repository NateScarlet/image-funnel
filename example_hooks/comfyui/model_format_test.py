# -*- coding: utf-8 -*-
import os
import tempfile
import unittest
from typing import Any, Dict, Tuple
from unittest.mock import patch

from test_support import pin_tempdir

pin_tempdir()

from .model_format import (
    ModelFormatConfig,
    MissingDataDirError,
    NodeTextFormatter,
    existing_tags,
    format_prompt_text,
    format_workflow_prompt_pair,
    get_config_path,
    infer_format_from_prompt,
    inference_text_for_node,
    trace_model_name_for_node,
)
from .workflow_prompt_pair import WorkflowPromptPair


class TestModelFormat(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp_dir = tempfile.mkdtemp()
        self._env_patch = patch.dict(
            os.environ, {"IMAGE_FUNNEL_DATA_DIR": self.tmp_dir}
        )
        self._env_patch.start()

    def tearDown(self) -> None:
        self._env_patch.stop()

    def test_missing_data_dir_raises_error(self) -> None:
        with patch.dict(os.environ, {"IMAGE_FUNNEL_DATA_DIR": ""}):
            with self.assertRaises(MissingDataDirError):
                get_config_path()

    def test_format_prompt_text_anima(self) -> None:
        raw_text = "Blue_Hair, score_7, Safe, Cat_Ears\n// comment line: score_1"
        formatted = format_prompt_text(raw_text, "anima")
        expected = "blue hair, score_7, safe, cat ears\n// comment line: score_1"
        self.assertEqual(formatted, expected)

    def test_format_prompt_text_sdxl(self) -> None:
        raw_text = "blue hair, (cat ears:1.2), masterpiece"
        formatted = format_prompt_text(raw_text, "sdxl")
        expected = "blue_hair, (cat_ears:1.2), masterpiece"
        self.assertEqual(formatted, expected)

    def test_format_prompt_text_keeps_inline_comments_verbatim(self) -> None:
        """行内 // 到行尾整段保持原样，不做小写与下划线转换；注释之后的行仍正常重排。"""
        self.assertEqual(
            format_prompt_text("Blue_Eyes//Red_Hair\nRed_Hair, Safe", "anima"),
            "blue eyes//Red_Hair\nred hair, safe",
        )
        self.assertEqual(
            format_prompt_text("blue hair//red hair", "sdxl"), "blue_hair//red hair"
        )

    def test_format_prompt_text_keeps_block_comments_verbatim(self) -> None:
        """/* ... */ 整段保持原样，注释内的大小写与分隔符都不受影响。"""
        self.assertEqual(
            format_prompt_text("Blue_Eyes/*a b*/Red_Hair", "anima"),
            "blue eyes/*a b*/red hair",
        )
        self.assertEqual(
            format_prompt_text("blue_hair /* a b */ red hair", "sdxl"),
            "blue_hair /* a b */ red_hair",
        )

    def test_format_prompt_text_keeps_multiline_block_comment_verbatim(self) -> None:
        """跨行块注释整段原样，其后的标签仍按格式规则重排。"""
        self.assertEqual(
            format_prompt_text("Blue_Eyes /* A_B\nC_D */ Red_Hair", "anima"),
            "blue eyes /* A_B\nC_D */ red hair",
        )

    def test_format_prompt_text_keeps_unclosed_block_comment_formatted(self) -> None:
        """未闭合的 /* 不产生注释区段，因此按普通文本格式化（只是不被剔除）。"""
        self.assertEqual(
            format_prompt_text("Blue_Eyes /* Not_Closed", "anima"),
            "blue eyes /* not closed",
        )

    def test_format_prompt_text_disabled_returns_original(self) -> None:
        raw_text = "Blue_Hair, score_7\n// maintain as-is"
        self.assertEqual(format_prompt_text(raw_text, "disabled"), raw_text)

    def test_infer_format_from_prompt(self) -> None:
        # 空格多于下划线 -> anima
        self.assertEqual(
            infer_format_from_prompt("blue hair, Safe, detailed eyes"), "anima"
        )
        # 剔除 score_7 后全为空格 -> anima
        self.assertEqual(
            infer_format_from_prompt("masterpiece, best quality, score_7, safe"),
            "anima",
        )
        self.assertEqual(infer_format_from_prompt("blue hair, cat ears"), "anima")
        # 下划线多于空格 -> sdxl
        self.assertEqual(
            infer_format_from_prompt("blue_hair, cat_ears, detailed_eyes"), "sdxl"
        )
        self.assertEqual(infer_format_from_prompt("blue_hair"), "sdxl")
        # 注释行被剔除，不参与判断
        self.assertEqual(
            infer_format_from_prompt("blue hair, safe\n// caption note"), "anima"
        )
        # 无法判断 -> None
        self.assertIsNone(infer_format_from_prompt(""))
        self.assertIsNone(infer_format_from_prompt("score_7"))
        self.assertIsNone(infer_format_from_prompt("score_7, score_8"))
        self.assertIsNone(infer_format_from_prompt("// only comments"))

    def test_infer_format_ignores_whitespace_outside_tags(self) -> None:
        """标签之间、行首行尾与权重写法周围的空白不算证据，只有标签名内部的词间分隔算。"""
        # 每个标签后面留一个空格、每组标签各占一行的 sdxl 提示词：排版空格远多于下划线，
        # 按全文数空格会把它读成 anima
        prompt = (
            "first_tag, second_tag, \n\n"
            "(third_tag, fourth_tag:0.2), \n\n"
            "fifth_tag, sixth_tag, seventh_tag, \n"
            "eighth_tag, \n"
        )
        self.assertEqual(infer_format_from_prompt(prompt), "sdxl")
        # 权重括号与权重后缀周围的同理
        self.assertEqual(infer_format_from_prompt("( blue_eyes:1.2 ), 1girl"), "sdxl")
        self.assertEqual(infer_format_from_prompt("( blue eyes:1.2 ), 1girl"), "anima")

    def test_infer_format_without_word_separator_returns_none(self) -> None:
        """纯单词标签的提示词两个方向都没有证据，不猜格式。"""
        self.assertIsNone(infer_format_from_prompt("1girl, solo"))
        self.assertIsNone(infer_format_from_prompt("  alpha, \n\tbeta  "))
        # 全角逗号两侧的空白同理
        self.assertIsNone(infer_format_from_prompt("one, 1girl， two"))

    def test_infer_format_tie_is_sdxl(self) -> None:
        """空格与下划线一样多时取 sdxl，与既有行为一致。"""
        self.assertEqual(infer_format_from_prompt("blue eyes, red_hair"), "sdxl")

    def test_infer_format_ignores_inline_line_comments(self) -> None:
        """行内 // 到行尾都算注释：1girl//blue_eyes 只剩 1girl，推不出格式。"""
        self.assertIsNone(infer_format_from_prompt("1girl//blue_eyes"))
        # 注释里的空格若参与计数会判为 anima
        self.assertIsNone(infer_format_from_prompt("1girl//x y z"))
        # 注释里的下划线若参与计数会判为 sdxl
        self.assertEqual(infer_format_from_prompt("blue hair, a//x_y_z"), "anima")
        # 行注释止于行终止符（与上游的 . 一致），\u2028 之后的标签仍是提示词
        self.assertEqual(infer_format_from_prompt("1girl//x\u2028blue_eyes"), "sdxl")

    def test_infer_format_ignores_block_comments(self) -> None:
        """/* ... */ 整段剔除后不参与空格/下划线计数。"""
        self.assertEqual(infer_format_from_prompt("long_hair/* note */"), "sdxl")
        self.assertIsNone(infer_format_from_prompt("1girl/*x_y*/"))
        self.assertEqual(infer_format_from_prompt("blue_eyes/*a b*/"), "sdxl")

    def test_infer_format_block_comment_is_non_greedy(self) -> None:
        """块注释匹配到最近的 */，不支持嵌套，剩余的 c_d 继续参与计数。"""
        # 若匹配到末尾的 */，c_d 会被一并吞掉从而少一个下划线（未剔除时判为 anima）
        self.assertEqual(infer_format_from_prompt("a_b /* x /* y */ c_d"), "sdxl")

    def test_infer_format_keeps_unclosed_block_comment(self) -> None:
        """未闭合的 /* 不是注释，原样保留参与计数。"""
        self.assertEqual(infer_format_from_prompt("a /* not closed b"), "anima")
        # 若错误地剔除到文档末尾，a_b 的下划线会消失从而判为 sdxl
        self.assertEqual(infer_format_from_prompt("a_b /* not closed c"), "anima")

    def test_infer_format_block_comment_spans_lines(self) -> None:
        """块注释可跨行，且整段消失不留换行，两侧文本直接拼在一起。"""
        # 跨行的块注释里那个换行若被保留，空格数会与下划线数持平从而判为 anima
        self.assertEqual(
            infer_format_from_prompt("blue_eyes /* multi\nline */ red_hair"), "sdxl"
        )

    def test_resolve_format_explicit_mapping_overrides_inference(self) -> None:
        config = ModelFormatConfig.load()
        config.models["animaModel.safetensors"] = "sdxl"
        # 提示词推理本会判为 anima，但显式映射覆盖为 sdxl
        fmt = config.resolve_format("animaModel.safetensors", "blue hair, safe")
        self.assertEqual(fmt, "sdxl")

    def test_resolve_format_disabled(self) -> None:
        config = ModelFormatConfig.load()
        config.models["someModel.safetensors"] = "disabled"
        fmt = config.resolve_format("someModel.safetensors", "blue hair")
        self.assertEqual(fmt, "disabled")

    def test_resolve_format_infers_and_persists(self) -> None:
        config = ModelFormatConfig.load()
        fmt = config.resolve_format("someModel.safetensors", "blue hair, safe")
        self.assertEqual(fmt, "anima")
        # 推理结果被自动记录到配置文件，供后续复用
        reloaded = ModelFormatConfig.load()
        self.assertEqual(reloaded.models.get("someModel.safetensors"), "anima")

    def test_resolve_format_falls_back_to_default_when_cannot_infer(self) -> None:
        config = ModelFormatConfig.load()
        # 仅评分标签无法判断，回落到默认格式 sdxl，且不写入 models
        self.assertEqual(
            config.resolve_format("someModel.safetensors", "score_7"), "sdxl"
        )
        self.assertEqual(config.resolve_format("someModel.safetensors", ""), "sdxl")
        self.assertEqual(config.models, {})

    def test_config_save_load_roundtrip(self) -> None:
        config = ModelFormatConfig.load()
        config.models["a.safetensors"] = "anima"
        config.models["b.safetensors"] = "disabled"
        saved_path = config.save()
        self.assertTrue(os.path.isfile(saved_path))

        reloaded = ModelFormatConfig.load()
        self.assertEqual(reloaded.models["a.safetensors"], "anima")
        self.assertEqual(reloaded.models["b.safetensors"], "disabled")

    def test_trace_model_name_for_node(self) -> None:
        prompt_meta = {
            "4": {
                "class_type": "CheckpointLoaderSimple",
                "inputs": {"ckpt_name": "animaPencilXL_v10.safetensors"},
            },
            "8": {
                "class_type": "LoraLoader",
                "inputs": {"clip": ["4", 1]},
            },
            "6": {
                "class_type": "CLIPTextEncode",
                "inputs": {"clip": ["8", 1], "text": "masterpiece, 1girl"},
            },
        }

        ckpt_name = trace_model_name_for_node(prompt_meta, "6")
        self.assertEqual(ckpt_name, "animaPencilXL_v10.safetensors")

    def test_trace_model_name_falls_back_to_checkpoint_after_clip_loader(self) -> None:
        """clip 链终止于普通 CLIPLoader 时，回退沿 model 连线取检查点名（qwen 场景）。

        普通 CLIPLoader 只提供文本编码权重，不决定标签格式；格式键应落在
        model 侧连接的检查点（anima-base-v1.0）上，而不是 CLIPLoader 的 clip_name。
        """
        prompt_meta = {
            "8": {
                "class_type": "CheckpointLoaderSimple",
                "inputs": {"ckpt_name": "anima-base-v1.0.safetensors"},
            },
            "165": {
                "class_type": "Power Lora Loader (rgthree)",
                "inputs": {"model": ["8", 0], "clip": ["299", 0]},
            },
            "166": {
                "class_type": "Context (rgthree)",
                "inputs": {"model": ["165", 0], "clip": ["165", 1]},
            },
            "299": {
                "class_type": "CLIPLoader",
                "inputs": {
                    "clip_name": "qwen_3_06b_base.safetensors",
                    "type": "qwen_image",
                },
            },
            "1": {
                "class_type": "CLIPTextEncode",
                "inputs": {"clip": ["166", 2], "text": "pink_hair, score_7"},
            },
        }

        self.assertEqual(
            trace_model_name_for_node(prompt_meta, "1"),
            "anima-base-v1.0.safetensors",
        )

    def test_trace_model_name_ignores_plain_clip_loader(self) -> None:
        """普通 CLIPLoader 的 clip_name 不是格式键：仅 CLIPLoader 时返回 None。"""
        prompt_meta = {
            "299": {
                "class_type": "CLIPLoader",
                "inputs": {
                    "clip_name": "qwen_3_06b_base.safetensors",
                    "type": "qwen_image",
                },
            },
            "1": {
                "class_type": "CLIPTextEncode",
                "inputs": {"clip": ["299", 0], "text": "pink_hair"},
            },
        }

        self.assertIsNone(trace_model_name_for_node(prompt_meta, "1"))

    def test_trace_model_name_for_dual_clip_loader(self) -> None:
        """追溯结尾的 DualCLIPLoader 节点应读取其 clip_name1 作为模型名。"""
        prompt_meta = {
            "4": {
                "class_type": "DualCLIPLoader",
                "inputs": {
                    "clip_name1": "animaPencilXL_v10.safetensors",
                    "clip_name2": "clip_sd_xl.safetensors",
                    "type": "sdxl",
                },
            },
            "6": {
                "class_type": "CLIPTextEncode",
                "inputs": {"clip": ["4", 0], "text": "masterpiece"},
            },
        }

        ckpt_name = trace_model_name_for_node(prompt_meta, "6")
        self.assertEqual(ckpt_name, "animaPencilXL_v10.safetensors")


class TestFormatWorkflowPromptPair(unittest.TestCase):
    """集中式重排：所有 CLIPTextEncode 节点的双轨道全文统一按各自模型格式重排。"""

    def setUp(self) -> None:
        self.tmp_dir = tempfile.mkdtemp()
        self._env_patch = patch.dict(
            os.environ, {"IMAGE_FUNNEL_DATA_DIR": self.tmp_dir}
        )
        self._env_patch.start()

    def tearDown(self) -> None:
        self._env_patch.stop()

    def _make_pair(
        self,
    ) -> Tuple[WorkflowPromptPair, Dict[str, Any], Dict[str, Any]]:
        workflow = {
            "nodes": [
                {
                    "id": "10",
                    "type": "CLIPTextEncode",
                    "widgets_values": ["masterpiece, Blue_Hair"],
                },
                {
                    "id": "11",
                    "type": "CLIPTextEncode",
                    "widgets_values": ["blue hair, (cat ears:1.2)"],
                },
            ],
        }
        prompt = {
            "10": {
                "class_type": "CLIPTextEncode",
                "inputs": {
                    "text": "masterpiece, Blue_Hair",
                    "clip": ["4", 0],
                },
            },
            "11": {
                "class_type": "CLIPTextEncode",
                "inputs": {
                    "text": "blue hair, (cat ears:1.2)",
                    "clip": ["5", 0],
                },
            },
            "4": {
                "class_type": "CheckpointLoaderSimple",
                "inputs": {"ckpt_name": "animaPencilXL_v10.safetensors"},
            },
            "5": {
                "class_type": "CheckpointLoaderSimple",
                "inputs": {"ckpt_name": "sdxlModel.safetensors"},
            },
        }
        return WorkflowPromptPair(workflow, prompt), workflow, prompt

    def test_reformats_all_clip_nodes(self) -> None:
        """每个节点按各自模型格式重排双轨道全文。"""
        config = ModelFormatConfig.load()
        config.models["animaPencilXL_v10.safetensors"] = "anima"
        config.models["sdxlModel.safetensors"] = "sdxl"
        config.save()

        pair, workflow, prompt = self._make_pair()
        format_workflow_prompt_pair(pair)

        # anima 节点：小写 + 下划线转空格
        self.assertEqual(
            workflow["nodes"][0]["widgets_values"][0], "masterpiece, blue hair"
        )
        self.assertEqual(prompt["10"]["inputs"]["text"], "masterpiece, blue hair")
        # sdxl 节点：空格转下划线，权重括号内同样转换
        self.assertEqual(
            workflow["nodes"][1]["widgets_values"][0], "blue_hair, (cat_ears:1.2)"
        )
        self.assertEqual(prompt["11"]["inputs"]["text"], "blue_hair, (cat_ears:1.2)")

    def test_reformats_named_widget_values(self) -> None:
        """ComfyUI 0.50+ 按名称恢复控件：提示词重排也要写入 widgets_values_named"""
        config = ModelFormatConfig.load()
        config.models["animaPencilXL_v10.safetensors"] = "anima"
        config.models["sdxlModel.safetensors"] = "sdxl"
        config.save()

        pair, workflow, _ = self._make_pair()
        workflow["nodes"][0]["widgets_values_named"] = {
            "text": "masterpiece, Blue_Hair"
        }
        workflow["nodes"][1]["widgets_values_named"] = {
            "text": "blue hair, (cat ears:1.2)"
        }
        format_workflow_prompt_pair(pair)

        self.assertEqual(
            workflow["nodes"][0]["widgets_values_named"]["text"],
            "masterpiece, blue hair",
        )
        self.assertEqual(
            workflow["nodes"][1]["widgets_values_named"]["text"],
            "blue_hair, (cat_ears:1.2)",
        )

    def test_disabled_node_keeps_text(self) -> None:
        """disabled 节点完全跳过格式化。"""
        config = ModelFormatConfig.load()
        config.models["animaPencilXL_v10.safetensors"] = "disabled"
        config.save()

        pair, workflow, prompt = self._make_pair()
        format_workflow_prompt_pair(pair)

        self.assertEqual(
            workflow["nodes"][0]["widgets_values"][0], "masterpiece, Blue_Hair"
        )
        self.assertEqual(prompt["10"]["inputs"]["text"], "masterpiece, Blue_Hair")
        # 未配置的节点按推理重排：空格制文本判为 anima，本身已小写无下划线故保持原样
        self.assertEqual(
            workflow["nodes"][1]["widgets_values"][0], "blue hair, (cat ears:1.2)"
        )

    def test_reformats_by_checkpoint_when_clip_chain_ends_at_clip_loader(self) -> None:
        """clip 链终止于 CLIPLoader、检查点挂在 model 侧：格式按检查点配置生效。

        用户为检查点（anima-base-v1.0）配置 anima 后，即使 CLIPTextEncode 的
        clip 链末端是普通 CLIPLoader，也应沿 model 连线取检查点名并按其格式重排。
        """
        config = ModelFormatConfig.load()
        config.models["anima-base-v1.0.safetensors"] = "anima"
        config.save()

        workflow = {
            "nodes": [
                {
                    "id": "1",
                    "type": "CLIPTextEncode",
                    "widgets_values": ["pink_hair, score_7"],
                },
            ],
        }
        prompt: Dict[str, Any] = {
            "1": {
                "class_type": "CLIPTextEncode",
                "inputs": {
                    "text": "pink_hair, score_7",
                    "clip": ["166", 2],
                },
            },
            "8": {
                "class_type": "CheckpointLoaderSimple",
                "inputs": {"ckpt_name": "anima-base-v1.0.safetensors"},
            },
            "165": {
                "class_type": "Power Lora Loader (rgthree)",
                "inputs": {"model": ["8", 0], "clip": ["299", 0]},
            },
            "166": {
                "class_type": "Context (rgthree)",
                "inputs": {"model": ["165", 0], "clip": ["165", 1]},
            },
            "299": {
                "class_type": "CLIPLoader",
                "inputs": {
                    "clip_name": "qwen_3_06b_base.safetensors",
                    "type": "qwen_image",
                },
            },
        }
        pair = WorkflowPromptPair(workflow, prompt)
        format_workflow_prompt_pair(pair)

        # anima 格式：普通标签下划线转空格且小写，score_7 保留下划线
        self.assertEqual(
            workflow["nodes"][0]["widgets_values"][0], "pink hair, score_7"
        )
        self.assertEqual(prompt["1"]["inputs"]["text"], "pink hair, score_7")

    def test_missing_data_dir_raises(self) -> None:
        """集中重排时缺 IMAGE_FUNNEL_DATA_DIR 且存在可追溯模型则快速失败。"""
        pair, _, _ = self._make_pair()
        with patch.dict(os.environ, {"IMAGE_FUNNEL_DATA_DIR": ""}):
            with self.assertRaises(MissingDataDirError):
                format_workflow_prompt_pair(pair)


class TestSharedFormattingSeam(unittest.TestCase):
    """共享 seam：补全建议与提交落盘共用「取推理文本→解析格式→重排文本」整条链。"""

    def setUp(self) -> None:
        self.tmp_dir = tempfile.mkdtemp()
        self._env_patch = patch.dict(
            os.environ, {"IMAGE_FUNNEL_DATA_DIR": self.tmp_dir}
        )
        self._env_patch.start()

    def tearDown(self) -> None:
        self._env_patch.stop()

    @staticmethod
    def _pair() -> WorkflowPromptPair:
        workflow = {
            "nodes": [
                {
                    "id": "6",
                    "type": "CLIPTextEncode",
                    "widgets_values": ["workflow track, blue hair"],
                }
            ]
        }
        prompt = {
            "6": {
                "class_type": "CLIPTextEncode",
                "inputs": {"text": "prompt track, blue hair", "clip": ["4", 0]},
            },
            "4": {
                "class_type": "CheckpointLoaderSimple",
                "inputs": {"ckpt_name": "anima.safetensors"},
            },
        }
        return WorkflowPromptPair(workflow, prompt)

    def test_inference_text_prefers_prompt_track(self) -> None:
        """推理来源选择：目标节点 prompt 轨道文本非空时优先。"""
        self.assertEqual(
            inference_text_for_node(self._pair(), "6"), "prompt track, blue hair"
        )

    def test_inference_text_falls_back_to_workflow_track(self) -> None:
        """prompt 轨道文本为空时回落到 workflow 轨道文本。"""
        pair = self._pair()
        pair.set_prompt_input("6", "text", "")
        self.assertEqual(
            inference_text_for_node(pair, "6"), "workflow track, blue hair"
        )

    def test_shared_seam_matches_submit_written_text(self) -> None:
        """接口级不变量：相同元数据+目标节点+输入文本下，seam 输出与提交落盘文本逐字符相等。"""
        config = ModelFormatConfig.load()
        config.models["anima.safetensors"] = "anima"
        config.save()
        candidate = "Blue_Hair, Cat_Ears"

        suggestion = NodeTextFormatter(ModelFormatConfig.load()).format_for_node(
            self._pair(), "6", candidate
        )

        submit_pair = self._pair()
        submit_pair.set_prompt_input("6", "text", candidate)
        submit_pair.update_workflow_node_text("6", candidate)
        format_workflow_prompt_pair(submit_pair)

        self.assertEqual(suggestion, "blue hair, cat ears")
        self.assertEqual(suggestion, submit_pair.get_prompt_input("6", "text"))
        self.assertEqual(suggestion, submit_pair.get_workflow_node_text("6"))

    def test_shared_seam_derives_inference_source_on_both_paths(self) -> None:
        """无显式配置时共享 seam 与提交路径按同一推理来源得到相同文本。"""
        pair = self._pair()
        # prompt 轨道文本含空格证据（anima），候选为下划线形态
        pair.set_prompt_input("6", "text", "Prompt Track, Blue_Hair, blue hair")
        self.assertEqual(
            NodeTextFormatter(ModelFormatConfig.load()).format_for_node(
                pair, "6", "Blue_Hair"
            ),
            "blue hair",
        )

        submit_pair = self._pair()
        submit_pair.set_prompt_input("6", "text", "Prompt Track, Blue_Hair, blue hair")
        submit_pair.update_workflow_node_text("6", "Prompt Track, Blue_Hair, blue hair")
        format_workflow_prompt_pair(submit_pair)
        self.assertEqual(
            submit_pair.get_prompt_input("6", "text"),
            "prompt track, blue hair, blue hair",
        )

    def test_shared_seam_falls_back_to_workflow_track_for_inference(self) -> None:
        """prompt 轨道为空时，共享 seam 回落 workflow 轨道文本做格式推理。"""
        pair = self._pair()
        pair.set_prompt_input("6", "text", "")
        self.assertEqual(
            NodeTextFormatter(ModelFormatConfig.load()).format_for_node(
                pair, "6", "Blue_Hair"
            ),
            "blue hair",
        )
        self.assertEqual(ModelFormatConfig.load().models["anima.safetensors"], "anima")

    def test_submit_path_writes_back_first_inference(self) -> None:
        """提交路径的首次推理同样经共享模块写回配置。"""
        format_workflow_prompt_pair(self._pair())
        self.assertEqual(ModelFormatConfig.load().models["anima.safetensors"], "anima")

    def test_default_source_does_not_write_config(self) -> None:
        """无可推理证据时走默认格式，不写回配置。"""
        pair = self._pair()
        pair.set_prompt_input("6", "text", "masterpiece")
        pair.update_workflow_node_text("6", "masterpiece")
        format_workflow_prompt_pair(pair)
        self.assertEqual(ModelFormatConfig.load().models, {})

    def test_first_inference_writes_back_via_shared_seam(self) -> None:
        """首次推理经共享 seam 写回配置；显式配置来源不写、disabled 原样返回。"""
        pair = self._pair()
        NodeTextFormatter(ModelFormatConfig.load()).format_for_node(
            pair, "6", "Blue_Hair"
        )
        self.assertEqual(ModelFormatConfig.load().models["anima.safetensors"], "anima")

        config = ModelFormatConfig.load()
        config.models.clear()
        config.models["anima.safetensors"] = "disabled"
        config.save()
        pair = self._pair()
        self.assertEqual(
            NodeTextFormatter(ModelFormatConfig.load()).format_for_node(
                pair, "6", "Blue_Hair"
            ),
            "Blue_Hair",
        )
        self.assertEqual(
            ModelFormatConfig.load().models, {"anima.safetensors": "disabled"}
        )


class TestExistingTags(unittest.TestCase):
    """已存在判定：两侧都规范化到目标格式后再比对。"""

    def test_anima_treats_space_and_underscore_as_the_same_tag(self) -> None:
        # anima 下提示词写的是空格分隔，候选是标签名形态
        self.assertEqual(
            existing_tags(["blue eyes"], ["blue_eyes", "red_eyes"], "anima"),
            {"blue_eyes"},
        )

    def test_anima_comparison_is_case_insensitive(self) -> None:
        self.assertEqual(existing_tags(["Solo"], ["solo"], "anima"), {"solo"})

    def test_sdxl_treats_space_and_underscore_as_the_same_tag(self) -> None:
        self.assertEqual(
            existing_tags(["blue_hair"], ["blue_hair", "red hair"], "sdxl"),
            {"blue_hair"},
        )

    def test_sdxl_keeps_case(self) -> None:
        self.assertEqual(existing_tags(["solo"], ["Solo"], "sdxl"), set())

    def test_score_tags_keep_their_underscore_in_both_formats(self) -> None:
        self.assertEqual(existing_tags(["score_7"], ["score_7"], "anima"), {"score_7"})
        self.assertEqual(existing_tags(["score_7"], ["score_7"], "sdxl"), {"score_7"})

    def test_candidate_quotes_are_stripped_before_comparison(self) -> None:
        # 候选文本会按格式化结果决定是否引号包裹，引号不该挡住「已有」判定
        self.assertEqual(
            existing_tags(["long hair"], ['"long hair"'], "anima"), {'"long hair"'}
        )

    def test_candidate_escaped_parentheses_are_unwrapped_before_comparison(
        self,
    ) -> None:
        self.assertEqual(
            existing_tags(["(long hair)"], [r"\(long hair\)"], "anima"),
            {r"\(long hair\)"},
        )

    def test_disabled_format_compares_verbatim(self) -> None:
        self.assertEqual(existing_tags(["blue eyes"], ["blue_eyes"], "disabled"), set())

    def test_returns_candidates_rather_than_prompt_tags(self) -> None:
        """返回值用于标记候选，因此必须回候选自身的形态（含候选侧才有的引号与转义）。"""
        self.assertEqual(
            existing_tags(["blue eyes"], ['"blue eyes"'], "anima"), {'"blue eyes"'}
        )

    def test_empty_inputs_yield_no_existing_tags(self) -> None:
        self.assertEqual(existing_tags([], ["solo"], "anima"), set())
        self.assertEqual(existing_tags(["solo"], [], "anima"), set())


if __name__ == "__main__":
    unittest.main()
