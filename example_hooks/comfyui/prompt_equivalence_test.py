# 只允许使用项目测试脚本运行测试
# pyright: reportPrivateUsage=false, reportUnknownArgumentType=false, reportUnknownVariableType=false, reportArgumentType=false, reportIndexIssue=false, reportAttributeAccessIssue=false, reportUnknownMemberType=false, reportOptionalMemberAccess=false, reportCallIssue=false, reportMissingParameterType=false, reportUnknownParameterType=false

import unittest
from typing import Any, Dict, Optional

from .prompt_equivalence import prompts_equivalent


def _switch_prompt(
    switch: Any,
    fixed_seed: int = 0,
    random_seed: int = 999,
    extra_inputs: Optional[Dict[str, Any]] = None,
) -> Dict[str, Any]:
    """最小开关路由 prompt：KSampler 的 seed 经开关在固定/随机两个种子节点间选择。"""
    switch_inputs: Dict[str, Any] = {
        "switch": switch,
        "on_false": ["fixed", 0],
        "on_true": ["random", 0],
    }
    switch_inputs.update(extra_inputs or {})
    return {
        "sampler": {"class_type": "KSampler", "inputs": {"seed": ["switch", 0]}},
        "switch": {"class_type": "ComfySwitchNode", "inputs": switch_inputs},
        "fixed": {"class_type": "PrimitiveInt", "inputs": {"value": fixed_seed}},
        "random": {"class_type": "PrimitiveInt", "inputs": {"value": random_seed}},
    }


class TestPromptsEquivalent(unittest.TestCase):
    def test_unselected_branch_seed_change_is_equivalent(self) -> None:
        """开关选中固定分支时，未选中分支上的种子变化不影响实际生效输入。"""
        self.assertTrue(
            prompts_equivalent(
                _switch_prompt(False, random_seed=999),
                _switch_prompt(False, random_seed=1000),
            )
        )

    def test_selected_branch_seed_change_is_significant(self) -> None:
        """开关选中随机分支时，该分支上的种子变化必须判为不同。"""
        self.assertFalse(
            prompts_equivalent(
                _switch_prompt(True, random_seed=999),
                _switch_prompt(True, random_seed=1000),
            )
        )

    def _with_control(self, class_type: str, value: Any, seed: int) -> Dict[str, Any]:
        prompt = _switch_prompt(["control", 0], random_seed=seed)
        prompt["control"] = {"class_type": class_type, "inputs": {"value": value}}
        return prompt

    def test_control_resolved_through_primitive_boolean(self) -> None:
        """控制值经 PrimitiveBoolean 连接时按实际布尔值解析。"""
        self.assertTrue(
            prompts_equivalent(
                self._with_control("PrimitiveBoolean", False, seed=999),
                self._with_control("PrimitiveBoolean", False, seed=1000),
            )
        )
        self.assertFalse(
            prompts_equivalent(
                self._with_control("PrimitiveBoolean", True, seed=999),
                self._with_control("PrimitiveBoolean", True, seed=1000),
            )
        )

    def test_unknown_control_is_conservatively_different(self) -> None:
        """控制值无法静态确定时不剪枝：即使未选中分支的种子变化也判为不同。"""
        self.assertFalse(
            prompts_equivalent(
                self._with_control("SomeCustomNode", False, seed=999),
                self._with_control("SomeCustomNode", False, seed=1000),
            )
        )

    def test_node_shared_with_output_is_not_pruned(self) -> None:
        """未选中分支上的节点若同时被其他输出消费，其变化仍是有效差异。"""
        left = _switch_prompt(False, random_seed=999)
        right = _switch_prompt(False, random_seed=1000)
        for prompt in (left, right):
            prompt["save"] = {
                "class_type": "SaveImage",
                "inputs": {"images": ["random", 0]},
            }
        self.assertFalse(prompts_equivalent(left, right))

    def test_other_switch_types_are_conservatively_kept(self) -> None:
        """未覆盖控制语义的开关类型不剪枝，两个分支上的变化都算差异。"""
        left = _switch_prompt(False, random_seed=999)
        right = _switch_prompt(False, random_seed=1000)
        for prompt in (left, right):
            prompt["switch"] = {
                "class_type": "Any Switch (rgthree)",
                "inputs": {"any_1": ["fixed", 0], "any_2": ["random", 0]},
            }
        self.assertFalse(prompts_equivalent(left, right))

    def test_nested_switch_routes_through_selected_branches(self) -> None:
        """嵌套开关逐层按选中分支求可达集：内层未选中分支的种子变化同样被忽略。"""
        left = _switch_prompt(False, random_seed=999)
        right = _switch_prompt(False, random_seed=1000)
        for prompt in (left, right):
            # 外层 false 选中内层开关；内层 false 选中固定种子
            prompt["switch"]["inputs"]["on_false"] = ["inner", 0]
            prompt["inner"] = {
                "class_type": "ComfySwitchNode",
                "inputs": {
                    "switch": False,
                    "on_false": ["fixed", 0],
                    "on_true": ["random", 0],
                },
            }
        self.assertTrue(prompts_equivalent(left, right))
        for prompt in (left, right):
            prompt["inner"]["inputs"]["switch"] = True
        self.assertFalse(prompts_equivalent(left, right))

    def test_empty_prompt_is_equivalent_to_itself_only(self) -> None:
        self.assertTrue(prompts_equivalent({}, {}))
        self.assertFalse(
            prompts_equivalent({}, {"1": {"class_type": "SaveImage", "inputs": {}}})
        )


if __name__ == "__main__":
    unittest.main()
