# -*- coding: utf-8 -*-
"""编译管线：源识别、产物写出/加载、环境目录解析。"""

from __future__ import annotations

import json
import os
import shutil
import tempfile
import threading
import unittest
from contextlib import contextmanager
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from pathlib import Path
from typing import Any, Generator, List, Optional, Sequence, Tuple, cast
from unittest.mock import patch

from test_support import pin_tempdir

pin_tempdir()

from .danbooru_data import (
    COMPILED_COOC_FILENAME,
    COMPILED_TAGS_FILENAME,
    COMPILE_SCRIPT_HINT,
    SOURCE_DOWNLOAD_HINT,
    SourceTagViews,
    compile_dataset,
    default_compile_data_dir,
    find_cooc_source,
    find_tags_source,
    has_compiled_dataset,
    load_compiled_cooc,
    load_compiled_tags,
    open_vector_cache,
    read_source_tags,
    resolve_danbooru_data_dir,
    resolve_image_funnel_data_dir,
    tag_text_views,
)
from .danbooru_embedding import (
    COMPILED_EMBEDDINGS_FILENAME,
    EMBEDDING_PROVIDER_URL_ENV,
    EmbeddingError,
    NullTagEmbeddingSource,
    TagEmbeddingMatrix,
    staged_embeddings_path,
)
from .danbooru_test import FakeTagEmbeddingSource, write_file_fixture


class TestFindSource(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp_dir = Path(tempfile.mkdtemp())

    def tearDown(self) -> None:
        shutil.rmtree(self.tmp_dir, ignore_errors=True)

    def test_preferred_names_win(self) -> None:
        write_file_fixture(
            str(self.tmp_dir),
            [
                {
                    "name": "1girl",
                    "cn_name": "一个女孩",
                    "wiki": "",
                    "post_count": "10",
                    "category": "0",
                    "nsfw": "0",
                }
            ],
            [],
        )
        # 同目录再放一个 schema 合法的变体名，精确名应优先
        (self.tmp_dir / "my_tags.csv").write_text(
            "name,cn_name\nsolo,单人\n", encoding="utf-8"
        )
        tags_src = find_tags_source(self.tmp_dir)
        assert tags_src is not None
        self.assertEqual(tags_src.name, "tags_enhanced.csv")

        cooc_src = find_cooc_source(self.tmp_dir)
        assert cooc_src is not None
        self.assertEqual(cooc_src.name, "cooccurrence_clean.parquet")

    def test_scan_renamed_inputs_by_schema(self) -> None:
        write_file_fixture(
            str(self.tmp_dir),
            [
                {
                    "name": "1girl",
                    "cn_name": "一个女孩",
                    "wiki": "",
                    "post_count": "10",
                    "category": "0",
                    "nsfw": "0",
                }
            ],
            [],
        )
        # 重命名精确名 → 进入 schema 扫描
        (self.tmp_dir / "tags_enhanced.csv").rename(self.tmp_dir / "export_tags.csv")
        (self.tmp_dir / "cooccurrence_clean.parquet").rename(
            self.tmp_dir / "pairs_v2.parquet"
        )
        tags_src = find_tags_source(self.tmp_dir)
        assert tags_src is not None
        self.assertEqual(tags_src.name, "export_tags.csv")
        cooc_src = find_cooc_source(self.tmp_dir)
        assert cooc_src is not None
        self.assertEqual(cooc_src.name, "pairs_v2.parquet")

    def test_missing_sources_returns_none(self) -> None:
        self.assertIsNone(find_tags_source(self.tmp_dir))
        self.assertIsNone(find_cooc_source(self.tmp_dir))
        self.assertIsNone(find_tags_source(self.tmp_dir / "no-such"))


class TestCompileDataset(unittest.TestCase):
    def setUp(self) -> None:
        self.tmp_dir = Path(tempfile.mkdtemp())

    def tearDown(self) -> None:
        shutil.rmtree(self.tmp_dir, ignore_errors=True)

    def test_compile_missing_sources_raises_with_download_hint(self) -> None:
        out = self.tmp_dir / "out"
        with self.assertRaises(FileNotFoundError) as ctx:
            compile_dataset(self.tmp_dir, out, FakeTagEmbeddingSource())
        msg = str(ctx.exception)
        self.assertIn("github.com", msg)
        self.assertIn("huggingface.co", msg)
        self.assertIn("modelscope.cn", msg)

    def test_compile_missing_dir_raises(self) -> None:
        with self.assertRaises(FileNotFoundError) as ctx:
            compile_dataset(
                self.tmp_dir / "no-such", self.tmp_dir / "out", FakeTagEmbeddingSource()
            )
        self.assertIn("github.com", str(ctx.exception))

    def test_embedding_failure_aborts_before_writing_artifacts(self) -> None:
        """嵌入接口不可用时快速失败：tags/cooc/embeddings 三个产物都不落盘。"""
        source = self.tmp_dir / "source"
        output = self.tmp_dir / "out"
        source.mkdir()
        write_file_fixture(
            str(source),
            [
                {
                    "name": "1girl",
                    "cn_name": "一个女孩",
                    "wiki": "A girl.",
                    "post_count": "10",
                    "category": "0",
                    "nsfw": "0",
                }
            ],
            [],
        )
        (source / COMPILED_TAGS_FILENAME).unlink()
        (source / COMPILED_COOC_FILENAME).unlink()
        (source / COMPILED_EMBEDDINGS_FILENAME).unlink()

        class FailingEmbeddingSource:
            def build(
                self, views: Sequence[Tuple[str, str, str]]
            ) -> Optional[TagEmbeddingMatrix]:
                raise EmbeddingError("嵌入接口不可达")

        with self.assertRaises(EmbeddingError):
            compile_dataset(source, output, cast(Any, FailingEmbeddingSource()))
        self.assertFalse((output / COMPILED_TAGS_FILENAME).exists())
        self.assertFalse((output / COMPILED_COOC_FILENAME).exists())
        self.assertFalse((output / COMPILED_EMBEDDINGS_FILENAME).exists())

    def test_null_embedding_source_compiles_literal_only(self) -> None:
        """--no-embedding：只编译字面匹配产物，且不产出向量（仍满足 has_compiled_dataset）。"""
        source = self.tmp_dir / "source"
        source.mkdir()
        write_file_fixture(
            str(source),
            [
                {
                    "name": "1girl",
                    "cn_name": "一个女孩",
                    "wiki": "A girl.",
                    "post_count": "10",
                    "category": "0",
                    "nsfw": "0",
                }
            ],
            [],
        )
        # 只留源数据，清掉夹具顺手编译出的产物
        for name in (
            COMPILED_TAGS_FILENAME,
            COMPILED_COOC_FILENAME,
            COMPILED_EMBEDDINGS_FILENAME,
        ):
            (source / name).unlink()

        output = self.tmp_dir / "out"
        compiled = compile_dataset(source, output, NullTagEmbeddingSource())
        self.assertIsNone(compiled.embeddings)
        self.assertTrue(compiled.tags.is_file())
        self.assertTrue(compiled.cooc.is_file())
        self.assertFalse((output / COMPILED_EMBEDDINGS_FILENAME).exists())
        # 字面链路照常可用：补全入口据此启用本地 provider
        self.assertTrue(has_compiled_dataset(output))

    def test_null_embedding_source_removes_stale_vectors(self) -> None:
        """显式跳过向量时清掉旧向量：留着会与新标签表行序错位，静默给出错误召回。"""
        write_file_fixture(
            str(self.tmp_dir),
            [
                {
                    "name": "1girl",
                    "cn_name": "一个女孩",
                    "wiki": "A girl.",
                    "post_count": "10",
                    "category": "0",
                    "nsfw": "0",
                }
            ],
            [],
        )
        stale = self.tmp_dir / COMPILED_EMBEDDINGS_FILENAME
        self.assertTrue(stale.is_file())

        compiled = compile_dataset(self.tmp_dir, self.tmp_dir, NullTagEmbeddingSource())
        self.assertIsNone(compiled.embeddings)
        self.assertFalse(stale.exists())
        self.assertTrue(has_compiled_dataset(self.tmp_dir))

    def test_source_and_output_are_separate(self) -> None:
        """源目录只放源数据；产物只写入 output_dir，不污染源目录。"""
        source = self.tmp_dir / "source"
        output = self.tmp_dir / "out"
        source.mkdir()
        write_file_fixture(
            str(source),
            [
                {
                    "name": "1girl",
                    "cn_name": "一个女孩",
                    "wiki": "",
                    "post_count": "10",
                    "category": "0",
                    "nsfw": "0",
                }
            ],
            [],
        )
        # write_file_fixture 会在 source 内编译；清掉产物后单独验证分离路径
        (source / COMPILED_TAGS_FILENAME).unlink()
        (source / COMPILED_COOC_FILENAME).unlink()
        (source / COMPILED_EMBEDDINGS_FILENAME).unlink()

        compiled = compile_dataset(source, output, FakeTagEmbeddingSource())
        self.assertTrue(compiled.tags.is_file())
        self.assertTrue(compiled.cooc.is_file())
        assert compiled.embeddings is not None
        self.assertTrue(compiled.embeddings.is_file())
        self.assertTrue(has_compiled_dataset(output))
        # 源目录不写产物
        self.assertFalse((source / COMPILED_TAGS_FILENAME).is_file())
        self.assertFalse((source / COMPILED_COOC_FILENAME).is_file())

    def test_roundtrip_tags_and_cooc(self) -> None:
        write_file_fixture(
            str(self.tmp_dir),
            [
                {
                    "name": "1girl",
                    "cn_name": "一个女孩,女孩",
                    "wiki": "A girl.",
                    "post_count": "100",
                    "category": "0",
                    "nsfw": "0",
                },
                {
                    "name": "white_hair",
                    "cn_name": "白发",
                    "wiki": "White hair.",
                    "post_count": "50",
                    "category": "0",
                    "nsfw": "0",
                },
            ],
            [("1girl", "white_hair", 10)],
        )
        tags_path = self.tmp_dir / COMPILED_TAGS_FILENAME
        cooc_path = self.tmp_dir / COMPILED_COOC_FILENAME
        self.assertTrue(tags_path.is_file())
        self.assertTrue(cooc_path.is_file())
        self.assertTrue(has_compiled_dataset(self.tmp_dir))

        records = load_compiled_tags(tags_path)
        self.assertEqual([r.tag for r in records], ["1girl", "white_hair"])
        # rec_id 即 CSR 节点下标
        self.assertEqual([r.rec_id for r in records], [0, 1])
        self.assertEqual(records[0].category, "General")
        self.assertEqual(records[0].name_norm, "1girl")
        self.assertEqual(records[0].cn_aliases_norm, ("一个女孩", "女孩"))

        index = load_compiled_cooc(cooc_path)
        self.assertEqual(index.n_nodes, 2)
        # 双向 CSR：每端各一条边
        self.assertEqual(index.n_edges, 2)
        scores = index.aggregate({0})
        self.assertEqual(scores, {1: 10})
        # 种子互斥
        self.assertEqual(index.aggregate({0, 1}), {})

    def test_gbk_csv_compiles(self) -> None:
        write_file_fixture(
            str(self.tmp_dir),
            [
                {
                    "name": "1girl",
                    "cn_name": "一个女孩",
                    "wiki": "A girl.",
                    "post_count": "100",
                    "category": "0",
                    "nsfw": "0",
                }
            ],
            [],
            csv_encoding="gbk",
        )
        records = load_compiled_tags(self.tmp_dir / COMPILED_TAGS_FILENAME)
        self.assertEqual(records[0].cn_name, "一个女孩")


class TestResolveDirs(unittest.TestCase):
    def test_resolve_image_funnel_env(self) -> None:
        with patch.dict(os.environ, {"IMAGE_FUNNEL_DATA_DIR": "/custom/root"}):
            self.assertEqual(resolve_image_funnel_data_dir(), "/custom/root")

    def test_resolve_image_funnel_fallback_user_config(self) -> None:
        env = {
            k: v
            for k, v in os.environ.items()
            if k not in ("IMAGE_FUNNEL_DATA_DIR", "DANBOORU_DATA_DIR")
        }
        env["APPDATA"] = r"C:\Users\test\AppData\Roaming"
        with patch.dict(os.environ, env, clear=True):
            root = resolve_image_funnel_data_dir()
            self.assertEqual(
                root,
                os.path.join(
                    r"C:\Users\test\AppData\Roaming",
                    "io.github.natescarlet.image-funnel",
                ),
            )

    def test_default_compile_data_dir_joins_danbooru(self) -> None:
        with patch.dict(os.environ, {"IMAGE_FUNNEL_DATA_DIR": "/data/if"}):
            self.assertEqual(
                default_compile_data_dir(), os.path.join("/data/if", "danbooru")
            )

    def test_resolve_danbooru_explicit_wins(self) -> None:
        with patch.dict(
            os.environ,
            {"DANBOORU_DATA_DIR": "/explicit", "IMAGE_FUNNEL_DATA_DIR": "/base"},
        ):
            self.assertEqual(resolve_danbooru_data_dir(), "/explicit")

    def test_resolve_danbooru_default_requires_compiled_artifacts(self) -> None:
        with tempfile.TemporaryDirectory() as base:
            default_dir = os.path.join(base, "danbooru")
            env = {"DANBOORU_DATA_DIR": "", "IMAGE_FUNNEL_DATA_DIR": base}
            with patch.dict(os.environ, env, clear=False):
                # 未编译 → 空（回落在线链路）
                self.assertEqual(resolve_danbooru_data_dir(), "")
                os.makedirs(default_dir, exist_ok=True)
                self.assertEqual(resolve_danbooru_data_dir(), "")

                write_file_fixture(
                    default_dir,
                    [
                        {
                            "name": "1girl",
                            "cn_name": "一个女孩",
                            "wiki": "",
                            "post_count": "10",
                            "category": "0",
                            "nsfw": "0",
                        }
                    ],
                    [],
                )
                self.assertEqual(resolve_danbooru_data_dir(), default_dir)

    def test_resolve_danbooru_no_base_returns_empty(self) -> None:
        with patch.dict(
            os.environ, {"DANBOORU_DATA_DIR": "", "IMAGE_FUNNEL_DATA_DIR": ""}
        ):
            self.assertEqual(resolve_danbooru_data_dir(), "")

    def test_compile_script_hint_points_to_script(self) -> None:
        self.assertIn("compile_danbooru_data.py", COMPILE_SCRIPT_HINT)

    def test_download_hint_only_for_compile(self) -> None:
        self.assertIn("github.com", SOURCE_DOWNLOAD_HINT)


class _StubEmbeddingHandler(BaseHTTPRequestHandler):
    """最小 OpenAI 兼容 /v1/embeddings 桩服务，供编译脚本端到端用例使用。"""

    protocol_version = "HTTP/1.1"

    def do_POST(self) -> None:  # noqa: N802 - BaseHTTPRequestHandler 约定命名
        length = int(self.headers.get("Content-Length", "0"))
        payload = json.loads(self.rfile.read(length) or b"{}")
        inputs = cast(List[str], payload.get("input", []))
        body = json.dumps(
            {
                "object": "list",
                "data": [
                    {
                        "object": "embedding",
                        "index": i,
                        "embedding": [float(len(text) % 5) + 1.0] * 4,
                    }
                    for i, text in enumerate(inputs)
                ],
            }
        ).encode()
        self.send_response(200)
        self.send_header("Content-Type", "application/json")
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        self.wfile.write(body)

    def log_message(self, format: str, *args: Any) -> None:
        return


@contextmanager
def stub_embedding_server() -> Generator[str, None, None]:
    """启动桩嵌入服务并产出 `<base>#apiKey=&model=stub&timeoutMs=5000` 端点。"""
    server = ThreadingHTTPServer(("127.0.0.1", 0), _StubEmbeddingHandler)
    thread = threading.Thread(target=server.serve_forever, daemon=True)
    thread.start()
    try:
        host, port = cast(Tuple[str, int], server.server_address[:2])
        yield f"http://{host}:{port}#apiKey=&model=stub&timeoutMs=5000"
    finally:
        server.shutdown()
        server.server_close()


@contextmanager
def minimal_source_dir(root: Path) -> Generator[Path, None, None]:
    """在 root 下写入最小源数据（一条 tags + 空共现 parquet）。"""
    import csv as csv_mod
    import pyarrow as pa  # pyright: ignore[reportMissingTypeStubs]
    import pyarrow.parquet as pq  # pyright: ignore[reportMissingTypeStubs]

    pa_mod = cast(Any, pa)
    pq_mod = cast(Any, pq)
    root.mkdir()
    with open(root / "tags_enhanced.csv", "w", encoding="utf-8", newline="") as f:
        writer = csv_mod.DictWriter(
            f,
            fieldnames=["name", "cn_name", "wiki", "post_count", "category", "nsfw"],
        )
        writer.writeheader()
        writer.writerow(
            {
                "name": "1girl",
                "cn_name": "一个女孩",
                "wiki": "",
                "post_count": "10",
                "category": "0",
                "nsfw": "0",
            }
        )
    table = pa_mod.table(
        {
            "tag_a": pa_mod.array([], type=pa_mod.string()),
            "tag_b": pa_mod.array([], type=pa_mod.string()),
            "count": pa_mod.array([], type=pa_mod.int32()),
        }
    )
    pq_mod.write_table(table, root / "cooccurrence_clean.parquet")
    yield root


class TestCompileScriptMain(unittest.TestCase):
    """compile_danbooru_data.py 入口：源目录必填、产物写入补全默认路径。"""

    def setUp(self) -> None:
        self.script = Path(__file__).resolve().parents[1] / "compile_danbooru_data.py"

    def _run(self, args: list[str], env: dict[str, str]) -> Any:
        import subprocess
        import sys

        return cast(
            Any,
            subprocess.run(
                [sys.executable, str(self.script), *args],
                capture_output=True,
                encoding="utf-8",
                errors="replace",
                env=env,
                timeout=180,
            ),
        )

    def test_missing_source_exits_nonzero_with_download_urls(self) -> None:
        with tempfile.TemporaryDirectory() as source_dir:
            proc = self._run([source_dir], dict(os.environ))
        self.assertNotEqual(proc.returncode, 0)
        err = cast(str, proc.stderr) or ""
        self.assertIn("github.com", err)
        self.assertIn("huggingface.co", err)

    def test_missing_source_dir_argument_exits_nonzero(self) -> None:
        proc = self._run([], dict(os.environ))
        self.assertNotEqual(proc.returncode, 0)

    def test_output_goes_to_image_funnel_default_not_source(self) -> None:
        """参数是源目录；产物写入 ${IMAGE_FUNNEL_DATA_DIR}/danbooru。"""
        with tempfile.TemporaryDirectory() as tmp:
            source_dir = Path(tmp) / "source"
            env = dict(os.environ)
            image_funnel_root = str(Path(tmp) / "if-root")
            env["IMAGE_FUNNEL_DATA_DIR"] = image_funnel_root
            env.pop("DANBOORU_DATA_DIR", None)

            with minimal_source_dir(source_dir), stub_embedding_server() as url:
                proc = self._run(
                    [str(source_dir), "--embedding-provider-url", url], env
                )
            self.assertEqual(proc.returncode, 0, proc.stderr)
            out_dir = Path(image_funnel_root) / "danbooru"
            self.assertTrue((out_dir / COMPILED_TAGS_FILENAME).is_file())
            self.assertTrue((out_dir / COMPILED_COOC_FILENAME).is_file())
            self.assertTrue((out_dir / COMPILED_EMBEDDINGS_FILENAME).is_file())
            # 源目录不写产物
            self.assertFalse((source_dir / COMPILED_TAGS_FILENAME).is_file())

    def test_unreachable_embedding_endpoint_fails_without_artifacts(self) -> None:
        """嵌入端点不可达时快速失败中止编译，不产出半成品，并给出两条可选出路。"""
        with tempfile.TemporaryDirectory() as tmp:
            source_dir = Path(tmp) / "source"
            env = dict(os.environ)
            image_funnel_root = str(Path(tmp) / "if-root")
            env["IMAGE_FUNNEL_DATA_DIR"] = image_funnel_root
            env.pop("DANBOORU_DATA_DIR", None)

            with minimal_source_dir(source_dir):
                # 端口 1 必然拒绝连接，快速失败而非长时间挂起
                proc = self._run(
                    [
                        str(source_dir),
                        "--embedding-provider-url",
                        "http://127.0.0.1:1#apiKey=&model=stub&timeoutMs=300",
                    ],
                    env,
                )
            self.assertNotEqual(proc.returncode, 0)
            err = cast(str, proc.stderr) or ""
            # 失败原因 + 两条出路（配置服务 / --no-embedding）
            self.assertIn("标签向量生成失败", err)
            self.assertIn(EMBEDDING_PROVIDER_URL_ENV, err)
            self.assertIn("--no-embedding", err)
            out_dir = Path(image_funnel_root) / "danbooru"
            self.assertFalse((out_dir / COMPILED_TAGS_FILENAME).exists())
            self.assertFalse((out_dir / COMPILED_EMBEDDINGS_FILENAME).exists())

    def test_no_embedding_compiles_literal_dataset_without_endpoint(self) -> None:
        """--no-embedding：没有嵌入服务也能编译出字面匹配产物，且提示语义层仍需环境变量。"""
        with tempfile.TemporaryDirectory() as tmp:
            source_dir = Path(tmp) / "source"
            env = dict(os.environ)
            image_funnel_root = str(Path(tmp) / "if-root")
            env["IMAGE_FUNNEL_DATA_DIR"] = image_funnel_root
            env.pop("DANBOORU_DATA_DIR", None)
            # 端点必然不可达：--no-embedding 下不应被访问
            env[EMBEDDING_PROVIDER_URL_ENV] = "http://127.0.0.1:1#model=stub"

            with minimal_source_dir(source_dir):
                proc = self._run([str(source_dir), "--no-embedding"], env)
            self.assertEqual(proc.returncode, 0, proc.stderr)
            out_dir = Path(image_funnel_root) / "danbooru"
            self.assertTrue((out_dir / COMPILED_TAGS_FILENAME).is_file())
            self.assertTrue((out_dir / COMPILED_COOC_FILENAME).is_file())
            self.assertFalse((out_dir / COMPILED_EMBEDDINGS_FILENAME).exists())
            # 字面链路可用
            self.assertTrue(has_compiled_dataset(out_dir))
            out = cast(str, proc.stdout) or ""
            self.assertIn("--no-embedding", out)
            self.assertIn("仅字面匹配", out)
            self.assertNotIn(EMBEDDING_PROVIDER_URL_ENV, out)

    def test_malformed_embedding_url_exits_with_clean_message(self) -> None:
        """URL 配置错误：只打印可读消息，不叠 traceback 把提示埋掉。"""
        with tempfile.TemporaryDirectory() as tmp:
            source_dir = Path(tmp) / "source"
            env = dict(os.environ)
            env["IMAGE_FUNNEL_DATA_DIR"] = str(Path(tmp) / "if-root")
            env.pop("DANBOORU_DATA_DIR", None)

            with minimal_source_dir(source_dir):
                proc = self._run(
                    [
                        str(source_dir),
                        "--embedding-provider-url",
                        '"http://localhost:1234#apiKey=&model=stub&timeoutMs=3000"',
                    ],
                    env,
                )
            self.assertNotEqual(proc.returncode, 0)
            err = cast(str, proc.stderr) or ""
            self.assertIn("嵌入服务 URL 配置错误", err)
            self.assertIn("多余的成对引号", err)
            self.assertNotIn("Traceback", err)

    def test_successful_compile_reports_semantic_layer_needs_env(self) -> None:
        """编译成功 ≠ 语义层已启用：产物齐备后仍要提示设置环境变量。"""
        with tempfile.TemporaryDirectory() as tmp:
            source_dir = Path(tmp) / "source"
            env = dict(os.environ)
            env["IMAGE_FUNNEL_DATA_DIR"] = str(Path(tmp) / "if-root")
            env.pop("DANBOORU_DATA_DIR", None)

            with minimal_source_dir(source_dir), stub_embedding_server() as url:
                proc = self._run(
                    [str(source_dir), "--embedding-provider-url", url], env
                )
            self.assertEqual(proc.returncode, 0, proc.stderr)
            out = cast(str, proc.stdout) or ""
            self.assertIn(EMBEDDING_PROVIDER_URL_ENV, out)
            self.assertIn("无需重新编译", out)
            self.assertNotIn("--no-embedding", out)


class TestEmbeddingPromotion(unittest.TestCase):
    """向量产物：暂存写入 → 原子重命名接管；被占用时保留成果、不改动其他产物。"""

    def setUp(self) -> None:
        self.tmp_dir = Path(tempfile.mkdtemp())
        self.source = self.tmp_dir / "source"
        self.output = self.tmp_dir / "out"
        self.source.mkdir()
        write_file_fixture(
            str(self.source),
            [
                {
                    "name": "1girl",
                    "cn_name": "一个女孩",
                    "wiki": "A girl.",
                    "post_count": "10",
                    "category": "0",
                    "nsfw": "0",
                }
            ],
            [],
        )
        for name in (
            COMPILED_TAGS_FILENAME,
            COMPILED_COOC_FILENAME,
            COMPILED_EMBEDDINGS_FILENAME,
        ):
            (self.source / name).unlink()

    def tearDown(self) -> None:
        shutil.rmtree(self.tmp_dir, ignore_errors=True)

    def _existing_tags_bytes(self) -> bytes:
        """先成功编译一次，用它的标签产物作为「上一次编译」的基准。"""
        compile_dataset(self.source, self.output, FakeTagEmbeddingSource())
        return (self.output / COMPILED_TAGS_FILENAME).read_bytes()

    def test_promote_renames_staging_into_place(self) -> None:
        baseline = self._existing_tags_bytes()
        compiled = compile_dataset(self.source, self.output, FakeTagEmbeddingSource())
        assert compiled.embeddings is not None
        self.assertTrue(compiled.embeddings.is_file())
        # 暂存文件在成功接管后不应残留
        self.assertFalse(staged_embeddings_path(self.output).exists())
        self.assertEqual((self.output / COMPILED_TAGS_FILENAME).read_bytes(), baseline)

    def test_occupied_target_keeps_generated_vectors(self) -> None:
        """正式产物被占用：向量完整保留在暂存文件，且不改动 tags/cooc。"""
        baseline_tags = self._existing_tags_bytes()
        baseline_cooc = (self.output / COMPILED_COOC_FILENAME).read_bytes()
        staging = staged_embeddings_path(self.output)

        def refuse(src: str, dst: str) -> None:
            raise PermissionError(13, "used by another process")

        with patch("comfyui.danbooru_data.os.replace", side_effect=refuse):
            with self.assertRaises(PermissionError) as ctx:
                compile_dataset(self.source, self.output, FakeTagEmbeddingSource())

        message = str(ctx.exception)
        # 成果没丢：暂存文件在，且报错点名了它与手动重命名命令
        self.assertTrue(staging.is_file(), "生成的向量应保留在暂存文件")
        self.assertIn(str(staging), message)
        self.assertIn("move", message)
        # 其他产物保持上一次编译的状态，不产生「新 tags + 旧向量」错位
        self.assertEqual(
            (self.output / COMPILED_TAGS_FILENAME).read_bytes(), baseline_tags
        )
        self.assertEqual(
            (self.output / COMPILED_COOC_FILENAME).read_bytes(), baseline_cooc
        )

    def test_existing_staging_is_not_clobbered(self) -> None:
        """已有未接管的向量产物时拒绝覆盖：那是上一次编译的成果。"""
        self._existing_tags_bytes()
        staging = staged_embeddings_path(self.output)
        staging.write_bytes(b"previous-run-result")

        with self.assertRaises(FileExistsError) as ctx:
            compile_dataset(self.source, self.output, FakeTagEmbeddingSource())
        message = str(ctx.exception)
        self.assertIn("未接管", message)
        self.assertIn(str(staging), message)
        self.assertEqual(staging.read_bytes(), b"previous-run-result")

    def test_failed_vector_write_cleans_up_partial_staging(self) -> None:
        """写入中途失败时清掉半截暂存文件：它不是成果，只会让下次编译误判。"""
        self._existing_tags_bytes()

        class FailingEmbeddingSource:
            def build(
                self, views: Sequence[Tuple[str, str, str]]
            ) -> Optional[TagEmbeddingMatrix]:
                raise EmbeddingError("写入前失败")

        staging = staged_embeddings_path(self.output)
        with self.assertRaises(EmbeddingError):
            compile_dataset(
                self.source, self.output, cast(Any, FailingEmbeddingSource())
            )
        self.assertFalse(staging.exists())

    def test_manual_rename_recovers_generated_vectors(self) -> None:
        """释放占用后手动重命名即可接管，无需重新生成。"""
        self._existing_tags_bytes()
        staging = staged_embeddings_path(self.output)

        def refuse(src: str, dst: str) -> None:
            raise PermissionError(13, "used by another process")

        with patch("comfyui.danbooru_data.os.replace", side_effect=refuse):
            with self.assertRaises(PermissionError):
                compile_dataset(self.source, self.output, FakeTagEmbeddingSource())
        self.assertTrue(staging.is_file())

        # 用户释放占用后手动重命名
        os.replace(staging, self.output / COMPILED_EMBEDDINGS_FILENAME)
        self.assertTrue((self.output / COMPILED_EMBEDDINGS_FILENAME).is_file())
        self.assertFalse(staging.exists())
        self.assertTrue(has_compiled_dataset(self.output))


def _write_compile_source(
    root: Path,
    tags: List[dict[str, str]],
    cooc: List[Tuple[str, str, int]],
) -> None:
    """写入编译脚本读取的最小源数据（tags CSV + 共现 parquet）。"""
    import csv as csv_mod
    import pyarrow as pa  # pyright: ignore[reportMissingTypeStubs]
    import pyarrow.parquet as pq  # pyright: ignore[reportMissingTypeStubs]

    pa_mod = cast(Any, pa)
    pq_mod = cast(Any, pq)
    fieldnames = ["name", "cn_name", "wiki", "post_count", "category", "nsfw"]
    with open(root / "tags_enhanced.csv", "w", encoding="utf-8", newline="") as f:
        writer = csv_mod.DictWriter(f, fieldnames=fieldnames)
        writer.writeheader()
        writer.writerows(tags)
    table = pa_mod.table(
        {
            "tag_a": pa_mod.array([a for a, _, _ in cooc], type=pa_mod.string()),
            "tag_b": pa_mod.array([b for _, b, _ in cooc], type=pa_mod.string()),
            "count": pa_mod.array([c for _, _, c in cooc], type=pa_mod.int32()),
        }
    )
    pq_mod.write_table(table, root / "cooccurrence_clean.parquet")


class TestOpenVectorCacheAlignment(unittest.TestCase):
    """行文本索引的选择：旧 tags 与向量不同次编译时不得被信任。"""

    def setUp(self) -> None:
        self.tmp_dir = Path(tempfile.mkdtemp())
        self.source = self.tmp_dir / "source"
        self.source.mkdir()
        self.out = self.tmp_dir / "out"
        self.rows_v1 = [
            {
                "name": "1girl",
                "cn_name": "一个女孩",
                "wiki": "A girl.",
                "post_count": "10",
                "category": "0",
                "nsfw": "0",
            },
            {
                "name": "white_hair",
                "cn_name": "白发",
                "wiki": "White hair.",
                "post_count": "5",
                "category": "0",
                "nsfw": "0",
            },
        ]
        # 新源只是换序，行数不变；旧 tags 行数会与手动接管的新向量一致
        self.rows_v2 = [self.rows_v1[1], self.rows_v1[0]]
        _write_compile_source(self.source, self.rows_v1, [])
        compile_dataset(self.source, self.out, FakeTagEmbeddingSource())
        self.tags_path = self.out / COMPILED_TAGS_FILENAME
        self.embeddings_path = self.out / COMPILED_EMBEDDINGS_FILENAME
        csv_path = self.source / "tags_enhanced.csv"
        self.views_v1 = tag_text_views(read_source_tags(csv_path))
        _write_compile_source(self.source, self.rows_v2, [])
        self.views_v2 = tag_text_views(read_source_tags(csv_path))

    def tearDown(self) -> None:
        shutil.rmtree(self.tmp_dir, ignore_errors=True)

    def _source(self, mtime_ns: int) -> SourceTagViews:
        return SourceTagViews(self.views_v2, mtime_ns)

    def _set_times(self, tags_mtime_ns: int) -> None:
        base = 1_700_000_000_000_000_000
        os.utime(self.embeddings_path, ns=(base, base))
        os.utime(self.tags_path, ns=(tags_mtime_ns, tags_mtime_ns))

    def test_same_compile_tags_are_trusted(self) -> None:
        base = 1_700_000_000_000_000_000
        # 正常编译先写向量再写 tags：tags 不早于向量，是同一批产物
        self._set_times(base + 1_000_000)
        cache = open_vector_cache(self.out, self._source(base - 1_000_000))
        assert cache is not None
        self.assertEqual(cache.views, self.views_v1)

    def test_stale_tags_with_same_row_count_are_not_trusted(self) -> None:
        base = 1_700_000_000_000_000_000
        # 手动接管后 tags 还是上一版：行数碰巧相等，但修改时间早于向量
        self._set_times(base - 1_000_000)
        cache = open_vector_cache(self.out, self._source(base - 1_000_000))
        assert cache is not None
        self.assertEqual(cache.views, self.views_v2)

    def test_source_newer_than_vectors_is_not_trusted(self) -> None:
        base = 1_700_000_000_000_000_000
        self._set_times(base - 1_000_000)
        cache = open_vector_cache(self.out, self._source(base + 1_000_000))
        self.assertIsNone(cache)

    def test_zero_source_mtime_is_not_trusted(self) -> None:
        base = 1_700_000_000_000_000_000
        self._set_times(base - 1_000_000)
        cache = open_vector_cache(self.out, self._source(0))
        self.assertIsNone(cache)


class TestRerunAfterManualVectorPromotion(unittest.TestCase):
    """手动接管向量产物后重跑：应复用已有向量，并把标签与共现产物同步到新源。"""

    def setUp(self) -> None:
        self.tmp_dir = Path(tempfile.mkdtemp())
        self.source = self.tmp_dir / "source"
        self.source.mkdir()
        self.data_root = self.tmp_dir / "if-root"
        self.out = self.data_root / "danbooru"
        self.script = Path(__file__).resolve().parents[1] / "compile_danbooru_data.py"
        env = dict(os.environ)
        env["IMAGE_FUNNEL_DATA_DIR"] = str(self.data_root)
        env.pop("DANBOORU_DATA_DIR", None)
        self.env = env

    def tearDown(self) -> None:
        shutil.rmtree(self.tmp_dir, ignore_errors=True)

    def _write_source(
        self,
        tags: List[dict[str, str]],
        cooc: List[Tuple[str, str, int]],
    ) -> None:
        _write_compile_source(self.source, tags, cooc)

    def _run(self, embedding_url: str) -> Any:
        import subprocess
        import sys

        return cast(
            Any,
            subprocess.run(
                [
                    sys.executable,
                    str(self.script),
                    str(self.source),
                    "--embedding-provider-url",
                    embedding_url,
                ],
                capture_output=True,
                encoding="utf-8",
                errors="replace",
                env=self.env,
                timeout=180,
            ),
        )

    def test_rerun_reuses_vectors_when_tags_lags_behind_embeddings(self) -> None:
        """接管失败后旧 tags 与手动替换的新 embeddings 行数不同，重跑仍应复用向量。"""
        v1 = [
            {
                "name": "1girl",
                "cn_name": "一个女孩",
                "wiki": "A girl.",
                "post_count": "10",
                "category": "0",
                "nsfw": "0",
            },
            {
                "name": "white_hair",
                "cn_name": "白发",
                "wiki": "White hair.",
                "post_count": "5",
                "category": "0",
                "nsfw": "0",
            },
        ]
        v2 = v1 + [
            {
                "name": "solo",
                "cn_name": "单人",
                "wiki": "Solo.",
                "post_count": "3",
                "category": "0",
                "nsfw": "0",
            }
        ]
        with stub_embedding_server() as url:
            self._write_source(v1, [("1girl", "white_hair", 2)])
            first = self._run(url)
            self.assertEqual(first.returncode, 0, first.stderr)
            old_tags_bytes = (self.out / COMPILED_TAGS_FILENAME).read_bytes()
            old_cooc_bytes = (self.out / COMPILED_COOC_FILENAME).read_bytes()

            # 源新增 solo：这次编译产出的 embeddings 是新源的，但 tags/cooc 仍旧
            self._write_source(
                v2,
                [("1girl", "white_hair", 2), ("1girl", "solo", 1)],
            )
            second = self._run(url)
            self.assertEqual(second.returncode, 0, second.stderr)
            # 模拟「接管失败 → 用户手动删除旧 embeddings.bin 并重命名 .new」后的磁盘状态
            (self.out / COMPILED_TAGS_FILENAME).write_bytes(old_tags_bytes)
            (self.out / COMPILED_COOC_FILENAME).write_bytes(old_cooc_bytes)
            # 源文件早于向量产物，说明 embeddings 是在当前源版本上生成的
            os.utime(
                self.source / "tags_enhanced.csv",
                (1_700_000_000, 1_700_000_000),
            )

            third = self._run(url)
        self.assertEqual(third.returncode, 0, third.stderr)
        out = (cast(str, third.stdout) or "") + (cast(str, third.stderr) or "")
        self.assertIn("复用旧向量", out)
        # 不得重新走全量视图生成或逐条补生成
        self.assertNotIn("标签向量 tag 视图进度", out)
        self.assertNotIn("标签向量 tag 视图新增进度", out)
        self.assertFalse(staged_embeddings_path(self.out).exists())

        records = load_compiled_tags(self.out / COMPILED_TAGS_FILENAME)
        self.assertEqual([r.tag for r in records], ["1girl", "white_hair", "solo"])
        cooc = load_compiled_cooc(self.out / COMPILED_COOC_FILENAME)
        self.assertEqual(cooc.n_nodes, 3)
        # 新源的共现边（solo 与 1girl）已进入产物
        self.assertEqual(cooc.aggregate({0}), {1: 2, 2: 1})

    def test_rerun_refuses_source_newer_than_vectors(self) -> None:
        """源在向量生成后又被改动时无法确认行文本对齐：不得复用旧向量。"""
        v1 = [
            {
                "name": "1girl",
                "cn_name": "一个女孩",
                "wiki": "A girl.",
                "post_count": "10",
                "category": "0",
                "nsfw": "0",
            }
        ]
        v2 = v1 + [
            {
                "name": "white_hair",
                "cn_name": "白发",
                "wiki": "White hair.",
                "post_count": "5",
                "category": "0",
                "nsfw": "0",
            }
        ]
        with stub_embedding_server() as url:
            self._write_source(v1, [])
            first = self._run(url)
            self.assertEqual(first.returncode, 0, first.stderr)
            old_tags_bytes = (self.out / COMPILED_TAGS_FILENAME).read_bytes()
            # 先让新向量按 v2 生成（2 行），再让 tags.bin 退回上一次的旧版本（1 行）
            self._write_source(v2, [])
            second = self._run(url)
            self.assertEqual(second.returncode, 0, second.stderr)
            (self.out / COMPILED_TAGS_FILENAME).write_bytes(old_tags_bytes)
            # 随后源文本再次更新（行数仍为 2 但 wiki 变了）
            v3 = [dict(v2[0], wiki="A girl with new wiki."), v2[1]]
            self._write_source(v3, [])
            source_path = self.source / "tags_enhanced.csv"
            os.utime(source_path, (1_800_000_000, 1_800_000_000))
            os.utime(
                self.out / COMPILED_EMBEDDINGS_FILENAME,
                (1_700_000_000, 1_700_000_000),
            )
            third = self._run(url)
        self.assertEqual(third.returncode, 0, third.stderr)
        out = (cast(str, third.stdout) or "") + (cast(str, third.stderr) or "")
        self.assertNotIn("复用旧向量", out)
        self.assertIn("标签向量 tag 视图进度", out)


if __name__ == "__main__":
    unittest.main()
