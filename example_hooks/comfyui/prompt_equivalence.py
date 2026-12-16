#!/usr/bin/env python
# -*- coding: utf-8 -*-
"""
prompt_equivalence 模块：判定两份 ComfyUI prompt 是否代表相同的实际生效输入。

prompt 字面相等是「产出相同图」的充分条件，但不是必要条件。开关节点的未选中
分支不会参与执行，而种子更新与原生前端一致：所有 seed 控件都会更新，包括未选中
分支上的。若以整份 prompt 字面相等为判据，这类更新会错误阻止去重与空转保护。

这里从输出节点反向求可达集：对能静态确定走向的开关只跟随选中分支，再以剪枝后
的 prompt 作为等价判定依据。无法静态确定开关走向时保守地保留两个分支，宁可判为
不同也不错误合并。
"""

import copy
import json
from typing import Any, Dict, List, NamedTuple, Optional, Set, Tuple, cast

from .prompt_locator import KNOWN_PRIMITIVE_TYPES


class _SwitchSpec(NamedTuple):
    """一种开关节点的静态语义。"""

    control_input: str
    # (假分支输入端口, 真分支输入端口)
    branches: Tuple[str, str]


# 只有控制语义明确已知的开关类型才参与剪枝；其余类型保守地保留全部分支
_SWITCH_SPECS: Dict[str, _SwitchSpec] = {
    "ComfySwitchNode": _SwitchSpec("switch", ("on_false", "on_true")),
}


def _switch_spec(prompt: Dict[str, Any], node_id: str) -> Optional[_SwitchSpec]:
    return _SWITCH_SPECS.get(prompt.get(node_id, {}).get("class_type", ""))


def _link_target(value: Any) -> Optional[str]:
    """连接线格式为 [target_node_id, slot_index]；其余值都是字面量。"""
    if isinstance(value, list):
        items = cast(List[Any], value)
        if len(items) == 2 and isinstance(items[0], str):
            return items[0]
    return None


def _resolve_bool(
    prompt: Dict[str, Any],
    node_id: str,
    input_key: str,
    seen: Set[Tuple[str, str]],
) -> Optional[bool]:
    """静态求一个布尔输入；遇到无法静态确定的来源时返回 None。"""
    key = (node_id, input_key)
    if key in seen:
        return None
    seen.add(key)
    value = prompt.get(node_id, {}).get("inputs", {}).get(input_key)
    if isinstance(value, bool):
        return value
    if isinstance(value, int) and value in (0, 1):
        return bool(value)
    target = _link_target(value)
    if target is None:
        return None
    target_node = prompt.get(target)
    if target_node is None:
        return None
    # 只信任输出可静态确定的 Primitive 节点；其它节点的输出值未知，保守返回 None
    if target_node.get("class_type") in KNOWN_PRIMITIVE_TYPES:
        return _resolve_bool(prompt, target, "value", seen)
    return None


def _switch_selection(prompt: Dict[str, Any], node_id: str) -> Optional[str]:
    """静态解析开关节点当前选中的分支输入端口；无法确定时返回 None。"""
    spec = _switch_spec(prompt, node_id)
    if spec is None:
        return None
    control = _resolve_bool(prompt, node_id, spec.control_input, set())
    if control is None:
        return None
    return spec.branches[1] if control else spec.branches[0]


def _effective_prompt(prompt: Dict[str, Any]) -> Dict[str, Any]:
    """只保留实际会参与执行的节点，并剔除开关未选中分支的连线。

    根节点取「没有被任何节点消费」的节点（输出节点，也可能含悬空节点）：这是保守
    的过近似，只会多保留、不会少保留。逆向遍历时对可确定走向的开关只跟随选中分支
    及其控制输入。
    """
    if not prompt:
        return {}

    # 每个节点的开关判定只解析一次：遍历与剪枝共用同一结果
    selections: Dict[str, Optional[str]] = {
        node_id: _switch_selection(prompt, node_id) for node_id in prompt
    }

    consumers: Set[str] = set()
    for node in prompt.values():
        for value in node.get("inputs", {}).values():
            target = _link_target(value)
            if target is not None:
                consumers.add(target)

    reachable: Set[str] = set()
    stack = [node_id for node_id in prompt if node_id not in consumers]
    while stack:
        node_id = stack.pop()
        if node_id in reachable:
            continue
        node = prompt.get(node_id)
        if node is None:
            continue
        reachable.add(node_id)
        spec = _switch_spec(prompt, node_id)
        selected = selections[node_id]
        for input_key, value in node.get("inputs", {}).items():
            if (
                spec is not None
                and selected is not None
                and input_key in spec.branches
                and input_key != selected
            ):
                continue
            target = _link_target(value)
            if target is not None and target not in reachable:
                stack.append(target)

    canonical: Dict[str, Any] = {}
    for node_id in sorted(reachable):
        node = copy.deepcopy(prompt[node_id])
        spec = _switch_spec(prompt, node_id)
        selected = selections[node_id]
        if spec is not None and selected is not None:
            inputs = node.get("inputs", {})
            for branch_input in spec.branches:
                if branch_input != selected:
                    inputs.pop(branch_input, None)
        canonical[node_id] = node
    return canonical


def prompt_digest(prompt: Dict[str, Any]) -> str:
    """实际生效输入的归一化文本：键序不影响判定。"""
    return json.dumps(_effective_prompt(prompt), sort_keys=True, ensure_ascii=False)


def prompts_equivalent(left: Dict[str, Any], right: Dict[str, Any]) -> bool:
    """两份 prompt 是否会产生相同的实际生效输入。"""
    if left is right or left == right:
        return True
    return prompt_digest(left) == prompt_digest(right)
