#!/usr/bin/env python
# -*- coding: utf-8 -*-
"""
工作流节点控件值的共用写入入口。

ComfyUI 0.50.0 起前端默认按名称恢复控件值（Comfy.Workflow.NamedValuesRestore），
加载工作流时优先读取 widgets_values_named。只写 widgets_values 会让网页端用旧命名值
覆盖调整结果，因此所有 workflow 侧控件写入统一经过这里，同步维护两套序列化字段。
"""

from typing import Any, Dict, List, Optional, cast

from .prompt_locator import NodeInfo


def set_widget_value(node_info: NodeInfo, index: int, value: Any) -> None:
    """修改 workflow 节点第 index 个控件值，并同步 widgets_values_named 对应命名值。

    旧版工作流没有 widgets_values_named，此时保持只写 widgets_values。命名映射与位置
    列表都由同一控件序列生成，按位置对应。命名映射存在但缺少目标位置时直接报错，
    避免旧命名值继续覆盖写入结果。调用方已保证 widgets_values 非空且 index 有效。
    """
    named_raw: Any = node_info.node_data.get("widgets_values_named")
    named_key: Optional[str] = None
    if named_raw is not None:
        if not isinstance(named_raw, dict):
            raise ValueError(
                f"Workflow node '{node_info.node_id}' has invalid widgets_values_named"
            )
        named = cast(Dict[str, Any], named_raw)
        keys = list(named.keys())
        if index >= len(keys):
            raise ValueError(
                f"Workflow node '{node_info.node_id}' has no widgets_values_named entry for widget index {index}"
            )
        named_key = keys[index]

    widgets_values = cast(List[Any], node_info.widgets_values)
    widgets_values[index] = value
    if named_key is not None:
        cast(Dict[str, Any], named_raw)[named_key] = value
