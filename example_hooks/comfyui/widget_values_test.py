#!/usr/bin/env python
# -*- coding: utf-8 -*-
"""
widget_values.py 的单元测试。
"""

# 只允许使用项目测试脚本运行测试
# 测试文件允许访问被测模块的私有成员
# pyright: reportPrivateUsage=false, reportUnknownArgumentType=false, reportUnknownVariableType=false, reportArgumentType=false, reportIndexIssue=false, reportAttributeAccessIssue=false, reportUnknownMemberType=false, reportOptionalMemberAccess=false, reportCallIssue=false

import unittest
from typing import Any, Dict

from .prompt_locator import NodeInfo
from .widget_values import set_widget_value


def _node(node_data: Dict[str, Any]) -> NodeInfo:
    return NodeInfo(
        node_id=str(node_data.get("id", "1")),
        node_data=node_data,
        prompt_data={},
        node_type=str(node_data.get("type", "")),
        class_type="",
        is_disabled=False,
        is_subgraph=False,
        subgraph_id=None,
        widgets_values=node_data.get("widgets_values"),
        inputs={},
    )


class TestSetWidgetValue(unittest.TestCase):
    def test_updates_named_entry_by_position(self) -> None:
        """按控件位置同步更新 widgets_values 与 widgets_values_named"""
        node_data: Dict[str, Any] = {
            "id": "1",
            "type": "KSampler",
            "widgets_values": [123, "fixed", 20],
            "widgets_values_named": {
                "seed": 123,
                "control_after_generate": "fixed",
                "steps": 20,
            },
        }
        set_widget_value(_node(node_data), 2, 30)
        self.assertEqual(node_data["widgets_values"][2], 30)
        self.assertEqual(node_data["widgets_values_named"]["steps"], 30)
        self.assertEqual(node_data["widgets_values_named"]["seed"], 123)

    def test_legacy_workflow_without_named_values(self) -> None:
        """旧版工作流没有 widgets_values_named 时只写位置列表"""
        node_data: Dict[str, Any] = {
            "id": "1",
            "type": "SaveImage",
            "widgets_values": ["ComfyUI"],
        }
        set_widget_value(_node(node_data), 0, "sub/ComfyUI")
        self.assertEqual(node_data["widgets_values"][0], "sub/ComfyUI")
        self.assertNotIn("widgets_values_named", node_data)

    def test_missing_named_entry_raises_without_partial_write(self) -> None:
        """命名值存在但缺少目标位置时快速失败，不留下半成品"""
        node_data: Dict[str, Any] = {
            "id": "1",
            "type": "SaveImage",
            "widgets_values": ["a", "b"],
            "widgets_values_named": {"filename_prefix": "a"},
        }
        with self.assertRaises(ValueError):
            set_widget_value(_node(node_data), 1, "b2")
        self.assertEqual(node_data["widgets_values"][1], "b")

    def test_invalid_named_values_raises_without_partial_write(self) -> None:
        """widgets_values_named 不是对象时快速失败，不留下半成品"""
        node_data: Dict[str, Any] = {
            "id": "1",
            "type": "SaveImage",
            "widgets_values": ["a"],
            "widgets_values_named": ["not-a-mapping"],
        }
        with self.assertRaises(ValueError):
            set_widget_value(_node(node_data), 0, "b")
        self.assertEqual(node_data["widgets_values"][0], "a")
