# 只允许使用项目测试脚本运行测试

import io
import datetime
import json
import logging
import os
import tempfile
import unittest
import urllib.error
import urllib.request
from contextlib import redirect_stderr, redirect_stdout
from typing import Any, Dict, List, Optional, Tuple
from unittest.mock import patch

from test_support import pin_tempdir

pin_tempdir()

logging.disable(logging.CRITICAL)

from .focus import FocusOutcome
from .model_format import ModelFormatConfig
from .open_workflow import (
    NO_COMFYUI_TAB_ERROR,
    ROUTE_MISSING_ERROR,
    UNREACHABLE_ERROR,
    OpenRequest,
    TabNotOpenError,
    build_request_from_env,
    build_workflow_name,
    main,
    open_workflow,
    send_workflow,
)

# 注入的时间依赖：日期模板求值必须是确定值
_NOW = datetime.datetime(2026, 6, 1, 12, 0, 0)


def _make_loader(
    prompt: Optional[Dict[str, Any]],
    workflow: Optional[Dict[str, Any]],
):
    """构造注入的元数据加载器 mock：忽略路径直接返回给定元数据"""

    def _load(
        image_path: str,
    ) -> Tuple[Optional[Dict[str, Any]], Optional[Dict[str, Any]]]:
        return prompt, workflow

    return _load


def _make_pair_fixture(prefix: str) -> Tuple[Dict[str, Any], Dict[str, Any]]:
    """构造最小的 SaveImage 工作流/prompt 配对数据"""
    workflow: Dict[str, Any] = {
        "nodes": [
            {
                "id": "9",
                "type": "SaveImage",
                "widgets_values": [prefix],
            }
        ]
    }
    prompt: Dict[str, Any] = {
        "9": {"class_type": "SaveImage", "inputs": {"filename_prefix": prefix}}
    }
    return workflow, prompt


def _make_duplicate_fixture() -> Tuple[Dict[str, Any], Dict[str, Any]]:
    """构造含两个同名 Project 节点的最小工作流/prompt 配对数据"""
    workflow: Dict[str, Any] = {
        "nodes": [
            {
                "id": "1",
                "type": "SaveImage",
                "widgets_values": ["%Project.value%/%date:yyyyMMdd_hhmmss%"],
            },
            {"id": "2", "type": "PrimitiveString", "widgets_values": ["TODO"]},
            {"id": "3", "type": "PrimitiveString", "widgets_values": ["TODO"]},
        ]
    }
    prompt: Dict[str, Any] = {
        "1": {
            "class_type": "SaveImage",
            "inputs": {"filename_prefix": "TODO/20260601_120000"},
            "_meta": {"title": "Save Image"},
        },
        "2": {
            "class_type": "PrimitiveString",
            "inputs": {"value": "TODO"},
            "_meta": {"title": "Project"},
        },
        "3": {
            "class_type": "PrimitiveString",
            "inputs": {"value": "TODO"},
            "_meta": {"title": "Project"},
        },
    }
    return workflow, prompt


def _make_sender() -> Tuple[List[Tuple[OpenRequest, Dict[str, Any]]], Any]:
    """构造注入的发送函数 mock：记录 (request, workflow) 调用并返回目标 sid"""

    sent: List[Tuple[OpenRequest, Dict[str, Any]]] = []

    def _send(request: OpenRequest, workflow: Dict[str, Any]) -> Optional[str]:
        sent.append((request, workflow))
        return "target-sid"

    return sent, _send


def _make_activation(
    outcome: FocusOutcome = FocusOutcome.CONFIRMED,
) -> Tuple[List[Optional[str]], Any]:
    """构造注入的激活确认入口 mock：记录传入的 sid 并给出固定结果"""

    calls: List[Optional[str]] = []

    def _activate(sid: Optional[str]) -> FocusOutcome:
        calls.append(sid)
        return outcome

    return calls, _activate


def _make_request(image_path: str, hook_output_dir: str = "") -> OpenRequest:
    return OpenRequest(
        image_path=image_path,
        comfyui_url="http://127.0.0.1:8188",
        comfyui_output_dir="",
        hook_output_dir=hook_output_dir,
    )


class TestOpenWorkflow(unittest.TestCase):

    def test_delivers_adjusted_workflow_to_sender(self):
        """正常路径：送达的工作流已把输出目录调整为图片所在目录"""
        workflow, prompt = _make_pair_fixture("ComfyUI")
        sent, send = _make_sender()
        _, activate = _make_activation()

        result = open_workflow(
            _make_request(r"C:\output\sub1\sub2\image.png"),
            _make_loader(prompt, workflow),
            send,
            activate,
            _NOW,
        )

        self.assertIn("打开", result)
        self.assertEqual(len(sent), 1)
        request, delivered = sent[0]
        self.assertEqual(request.comfyui_url, "http://127.0.0.1:8188")
        self.assertEqual(
            delivered["nodes"][0]["widgets_values"][0], "sub1/sub2/ComfyUI"
        )

    def test_duplicate_title_nodes_notified_in_result(self):
        """同名节点被同步时，打开入口通过既有的结果描述通道提示用户"""
        workflow, prompt = _make_duplicate_fixture()
        sent, send = _make_sender()
        _, activate = _make_activation()

        result = open_workflow(
            _make_request(r"C:\output\New\image.png"),
            _make_loader(prompt, workflow),
            send,
            activate,
            _NOW,
        )

        self.assertIn("存在同名节点 Project", result)
        self.assertEqual(len(sent), 1)
        self.assertEqual(sent[0][1]["nodes"][1]["widgets_values"][0], "New")
        self.assertEqual(sent[0][1]["nodes"][2]["widgets_values"][0], "New")

    def test_strips_previous_output_directory_before_applying_target(self):
        """与复制增强一致：先剥离源图所在目录，再拼本次目标目录"""
        workflow, prompt = _make_pair_fixture("A/B/C__D__image_")
        sent, send = _make_sender()
        _, activate = _make_activation()

        open_workflow(
            _make_request(r"C:\output\A\B\image.png", "Z"),
            _make_loader(prompt, workflow),
            send,
            activate,
            _NOW,
        )

        self.assertEqual(sent[0][1]["nodes"][0]["widgets_values"][0], "Z/C__D__image_")

    def test_inherit_passthrough_original_workflow(self):
        """:inherit: 时完全关闭目录调整，原样送达工作流"""
        workflow, prompt = _make_pair_fixture("ComfyUI")
        sent, send = _make_sender()
        _, activate = _make_activation()

        open_workflow(
            _make_request(r"C:\anywhere\image.png", ":inherit:"),
            _make_loader(prompt, workflow),
            send,
            activate,
            _NOW,
        )

        self.assertEqual(sent[0][1]["nodes"][0]["widgets_values"][0], "ComfyUI")

    def test_applies_model_formatting(self):
        """与入列/复制一致：送达前按节点模型格式重排提示词"""
        workflow: Dict[str, Any] = {
            "nodes": [
                {
                    "id": "6",
                    "type": "CLIPTextEncode",
                    "widgets_values": ["masterpiece, Blue_Hair"],
                },
                {
                    "id": "9",
                    "type": "SaveImage",
                    "widgets_values": ["sub/ComfyUI"],
                },
            ]
        }
        prompt: Dict[str, Any] = {
            "6": {
                "class_type": "CLIPTextEncode",
                "inputs": {"text": "masterpiece, Blue_Hair", "clip": ["4", 0]},
            },
            "4": {
                "class_type": "CheckpointLoaderSimple",
                "inputs": {"ckpt_name": "animaPencilXL_v10.safetensors"},
            },
            "9": {
                "class_type": "SaveImage",
                "inputs": {"filename_prefix": "sub/ComfyUI"},
            },
        }
        sent, send = _make_sender()
        _, activate = _make_activation()

        with patch.dict(os.environ, {"IMAGE_FUNNEL_DATA_DIR": tempfile.mkdtemp()}):
            config = ModelFormatConfig.load()
            config.models["animaPencilXL_v10.safetensors"] = "anima"
            config.save()
            open_workflow(
                _make_request(r"C:\output\sub\image.png"),
                _make_loader(prompt, workflow),
                send,
                activate,
                _NOW,
            )

        self.assertEqual(
            sent[0][1]["nodes"][0]["widgets_values"][0], "masterpiece, blue hair"
        )

    def test_missing_metadata_raises_error(self):
        """无内嵌工作流的图片不适用：快速失败，不静默降级"""
        sent, send = _make_sender()
        _, activate = _make_activation()
        with self.assertRaises(ValueError):
            open_workflow(
                _make_request(r"C:\out\image.png"),
                _make_loader(None, None),
                send,
                activate,
                _NOW,
            )
        self.assertEqual(sent, [])

    def test_matches_copy_workflow_output(self):
        """与复制增强产出一致：同一张图片两条路径得到相同的工作流"""
        wf_copy, prompt_copy = _make_pair_fixture("ComfyUI")
        wf_open, prompt_open = _make_pair_fixture("ComfyUI")
        sent, send = _make_sender()
        _, activate = _make_activation()

        from .copy_workflow import CopyRequest, build_copy_content

        copy_result = build_copy_content(
            CopyRequest(
                image_paths=[r"C:\output\sub\image.png"],
                comfyui_output_dir="",
                hook_output_dir="",
            ),
            _make_loader(prompt_copy, wf_copy),
            _NOW,
        )
        open_workflow(
            _make_request(r"C:\output\sub\image.png"),
            _make_loader(prompt_open, wf_open),
            send,
            activate,
            _NOW,
        )

        assert copy_result is not None
        self.assertEqual(json.loads(copy_result.content), sent[0][1])

    def test_activates_target_window_after_delivery(self):
        """送达后把响应里的 sid 交给与 focus 相同的激活确认入口"""
        workflow, prompt = _make_pair_fixture("ComfyUI")
        _, send = _make_sender()
        calls, activate = _make_activation()

        result = open_workflow(
            _make_request(r"C:\output\sub\image.png"),
            _make_loader(prompt, workflow),
            send,
            activate,
            _NOW,
        )

        self.assertEqual(calls, ["target-sid"])
        self.assertIn("确认", result)

    def test_unconfirmed_focus_does_not_fail_delivery(self):
        """确认失败不影响「工作流已送达」这一事实，仍按成功输出"""
        workflow, prompt = _make_pair_fixture("ComfyUI")
        _, send = _make_sender()
        _, activate = _make_activation(FocusOutcome.UNCONFIRMED)

        result = open_workflow(
            _make_request(r"C:\output\sub\image.png"),
            _make_loader(prompt, workflow),
            send,
            activate,
            _NOW,
        )

        self.assertIn("打开", result)
        self.assertIn("无法确认", result)


class TestBuildWorkflowName(unittest.TestCase):

    def test_joins_directory_and_image_name(self):
        """名称 = 目录 basename + 双下划线 + 图片名（去扩展名）"""
        self.assertEqual(build_workflow_name(r"C:\output\sub\image.png"), "sub__image")

    def test_uses_containing_directory_not_ancestors(self):
        """只取图片的直接上级目录名，更上层目录不参与"""
        self.assertEqual(
            build_workflow_name(r"C:\output\sub1\sub2\image.png"), "sub2__image"
        )

    def test_strips_only_the_extension(self):
        """文件名中的其他点号保留，只剥掉最后一个扩展名"""
        self.assertEqual(
            build_workflow_name(r"C:\output\sub\my.photo.png"), "sub__my.photo"
        )


class _FakeResponse:
    """urlopen 的最小响应替身：只需支持上下文管理器与 read。"""

    def __init__(self, body: bytes = b"{}") -> None:
        self._body = body

    def read(self) -> bytes:
        return self._body

    def __enter__(self) -> "_FakeResponse":
        return self

    def __exit__(self, *args: object) -> bool:
        return False


class TestSendWorkflow(unittest.TestCase):

    def _patch_urlopen(self, side_effect: BaseException):
        return patch("urllib.request.urlopen", side_effect=side_effect)

    def test_posts_workflow_with_name_to_open_route(self):
        """请求体为 {workflow, name}，name 由图片路径派生"""
        captured: Dict[str, Any] = {}

        def _urlopen(
            req: urllib.request.Request,
            *args: object,
            **kwargs: object,
        ) -> _FakeResponse:
            captured["url"] = req.full_url
            captured["method"] = req.get_method()
            captured["data"] = req.data
            return _FakeResponse()

        with patch("urllib.request.urlopen", _urlopen):
            send_workflow(_make_request(r"C:\output\sub\image.png"), {"nodes": []})

        self.assertEqual(
            captured["url"], "http://127.0.0.1:8188/api/io.github.natescarlet/open"
        )
        self.assertEqual(captured["method"], "POST")
        self.assertEqual(
            json.loads(captured["data"]),
            {"workflow": {"nodes": []}, "name": "sub__image"},
        )

    def test_legacy_target_reading_only_workflow_still_delivered(self):
        """旧版目标能理解的只有 workflow 字段：多余字段被忽略，请求依然有效送达"""

        def _urlopen(
            req: urllib.request.Request,
            *args: object,
            **kwargs: object,
        ) -> _FakeResponse:
            data: Any = req.data
            body = json.loads(data)
            self.assertIn("workflow", body)
            return _FakeResponse()

        with patch("urllib.request.urlopen", _urlopen):
            send_workflow(_make_request(r"C:\output\sub\image.png"), {"nodes": []})

    def test_returns_target_sid_from_response(self):
        """打开路由在响应里给出本次送达的目标 sid"""
        with patch(
            "urllib.request.urlopen",
            return_value=_FakeResponse(b'{"sid": "target-sid"}'),
        ):
            sid = send_workflow(_make_request(r"C:\out\image.png"), {"nodes": []})

        self.assertEqual(sid, "target-sid")

    def test_legacy_response_without_sid_returns_none(self):
        """旧版扩展返回空响应：送达仍然成功，只是拿不到 sid 无法确认"""
        with patch("urllib.request.urlopen", return_value=_FakeResponse(b"")):
            sid = send_workflow(_make_request(r"C:\out\image.png"), {"nodes": []})

        self.assertIsNone(sid)

    def test_malformed_response_degrades_to_no_sid(self):
        """响应体不符合契约：工作流已送达，按拿不到 sid 降级而不是改判失败"""
        with patch("urllib.request.urlopen", return_value=_FakeResponse(b"not json")):
            sid = send_workflow(_make_request(r"C:\out\image.png"), {"nodes": []})

        self.assertIsNone(sid)

    def test_404_raises_route_missing_error(self):
        """目标返回 404：提示 comfyui-nodes 扩展未安装/未启用"""
        error = urllib.error.HTTPError(
            url="http://127.0.0.1:8188",
            code=404,
            msg="Not Found",
            hdrs=None,  # type: ignore[arg-type]
            fp=None,
        )
        with self._patch_urlopen(side_effect=error):
            with self.assertRaises(ValueError) as ctx:
                send_workflow(_make_request(r"C:\out\image.png"), {"nodes": []})
        self.assertIn("comfyui-nodes", str(ctx.exception))

    def test_409_raises_friendly_tab_not_open_error(self):
        """409 表示没有可接收工作流的 ComfyUI 标签：转成友好错误，stderr 不再写堆栈"""
        error = urllib.error.HTTPError(
            url="http://127.0.0.1:8188",
            code=409,
            msg="Conflict",
            hdrs=None,  # type: ignore[arg-type]
            fp=None,
        )
        with self._patch_urlopen(side_effect=error):
            with self.assertRaises(TabNotOpenError) as ctx:
                send_workflow(_make_request(r"C:\out\image.png"), {"nodes": []})

        self.assertEqual(str(ctx.exception), NO_COMFYUI_TAB_ERROR)
        self.assertNotIn("Traceback", str(ctx.exception))
        self.assertNotIn("HTTPError", str(ctx.exception))

    def test_other_http_errors_keep_original_exception(self):
        """非 409 的 HTTP 错误原样传播，行为不变"""
        error = urllib.error.HTTPError(
            url="http://127.0.0.1:8188",
            code=500,
            msg="Internal Server Error",
            hdrs=None,  # type: ignore[arg-type]
            fp=None,
        )
        with self._patch_urlopen(side_effect=error):
            with self.assertRaises(urllib.error.HTTPError) as ctx:
                send_workflow(_make_request(r"C:\out\image.png"), {"nodes": []})
        self.assertIs(ctx.exception, error)

    def test_connection_error_raises_unreachable_error(self):
        """连不上目标：提示连不上 ComfyUI（与 404 文案不同）"""
        error = urllib.error.URLError("connection refused")
        with self._patch_urlopen(side_effect=error):
            with self.assertRaises(ValueError) as ctx:
                send_workflow(_make_request(r"C:\out\image.png"), {"nodes": []})
        self.assertEqual(str(ctx.exception), UNREACHABLE_ERROR)

    def test_route_missing_and_unreachable_messages_differ(self):
        """404 与连接失败是两种情况，文案必须不同以便用户采取对应行动"""
        self.assertNotEqual(ROUTE_MISSING_ERROR, UNREACHABLE_ERROR)


class TestMainEntrypoint(unittest.TestCase):

    def test_build_request_from_env_missing_var_raises(self):
        """缺失 IMAGE_FUNNEL_IMAGE_PATHS 时快速报错"""
        env = {k: v for k, v in os.environ.items() if k != "IMAGE_FUNNEL_IMAGE_PATHS"}
        with patch.dict(os.environ, env, clear=True):
            with self.assertRaises(ValueError):
                build_request_from_env()

    def test_build_request_from_env_parses_config(self):
        env = dict(
            os.environ,
            IMAGE_FUNNEL_IMAGE_PATHS=json.dumps([r"C:\out\image.png"]),
            COMFYUI_URL="http://example:8188",
            COMFYUI_OUTPUT_DIR=r"C:\comfy\output",
            HOOK_OUTPUT_DIR="custom",
        )
        with patch.dict(os.environ, env):
            request = build_request_from_env()
        self.assertEqual(request.image_path, r"C:\out\image.png")
        self.assertEqual(request.comfyui_url, "http://example:8188")
        self.assertEqual(request.comfyui_output_dir, r"C:\comfy\output")
        self.assertEqual(request.hook_output_dir, "custom")

    def test_multiple_images_raises_error(self):
        """上下文必须恰好一张图片，多值应快速失败"""
        env = dict(
            os.environ,
            IMAGE_FUNNEL_IMAGE_PATHS=json.dumps([r"C:\a.png", r"C:\b.png"]),
        )
        with patch.dict(os.environ, env):
            with self.assertRaises(ValueError):
                build_request_from_env()

    def test_main_prints_result_line(self):
        """成功时 stdout 打印一行结果描述"""
        workflow, prompt = _make_pair_fixture("ComfyUI")
        env = dict(
            os.environ,
            IMAGE_FUNNEL_IMAGE_PATHS=json.dumps([r"C:\output\sub\image.png"]),
        )
        with patch.dict(os.environ, env), patch(
            "comfyui.open_workflow.load_prompt_and_workflow",
            return_value=(prompt, workflow),
        ), patch(
            "comfyui.open_workflow.send_workflow",
            return_value="target-sid",
        ), patch(
            "comfyui.open_workflow.build_activation",
            return_value=_make_activation()[1],
        ):
            stdout = io.StringIO()
            with redirect_stdout(stdout):
                main()
        lines = stdout.getvalue().splitlines()
        self.assertEqual(len(lines), 1)
        self.assertIn("打开", lines[0])

    def test_main_writes_only_friendly_message_to_stderr_on_409(self):
        """409 时 stderr 只有原因与行动指引：核心应用原样展示，用户看不到 traceback"""
        request = _make_request(r"C:\output\sub\image.png")
        with patch(
            "comfyui.open_workflow.build_request_from_env", return_value=request
        ), patch(
            "comfyui.open_workflow.open_workflow",
            side_effect=TabNotOpenError(NO_COMFYUI_TAB_ERROR),
        ):
            stderr = io.StringIO()
            with redirect_stderr(stderr):
                with self.assertRaises(SystemExit) as ctx:
                    main()

        self.assertEqual(ctx.exception.code, 1)
        self.assertEqual(stderr.getvalue().strip(), NO_COMFYUI_TAB_ERROR)
        self.assertNotIn("Traceback", stderr.getvalue())
        self.assertNotIn("HTTPError", stderr.getvalue())


if __name__ == "__main__":
    unittest.main()
