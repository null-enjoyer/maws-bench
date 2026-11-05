import importlib.util
from pathlib import Path
import subprocess
import tempfile
import unittest
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("builder", Path(__file__).with_name("build.py"))
builder = importlib.util.module_from_spec(spec)
spec.loader.exec_module(builder)


class BuildTests(unittest.TestCase):
    def test_snapshot_includes_untracked_source(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            subprocess.run(["git", "init", "-q", root], check=True)
            (root / "go.mod").write_text("module example.com/test\n")
            subprocess.run(["git", "add", "."], cwd=root, check=True)
            subprocess.run(["git", "-c", "user.name=Test", "-c", "user.email=test@example.invalid", "-c", "commit.gpgsign=false", "commit", "-qm", "test"], cwd=root, check=True)
            before = builder.source_snapshot(root)
            (root / "new.go").write_text("package test\n")
            after = builder.source_snapshot(root)
            self.assertEqual(before["revision"], after["revision"])
            self.assertFalse(before["dirty"])
            self.assertTrue(after["dirty"])
            self.assertNotEqual(before["sha256"], after["sha256"])

    def test_changed_source_does_not_replace_executable(self):
        with tempfile.TemporaryDirectory() as temp:
            root = Path(temp)
            destination = root / "bench"
            destination.write_bytes(b"previous executable")
            module = '{"Dir":"/unused","Replace":{"Path":"../maws"}}'
            def compile_command(args, **kwargs):
                Path(args[args.index("-o") + 1]).write_bytes(b"new executable")
            with patch.object(builder, "ROOT", root), patch.object(builder, "output", return_value=module), patch.object(builder, "source_snapshot", side_effect=[{"sha256":"before"},{"sha256":"after"}]), patch.object(builder.subprocess, "run", side_effect=compile_command):
                with self.assertRaisesRegex(RuntimeError, "source changed"):
                    builder.build(destination)
            self.assertEqual(destination.read_bytes(), b"previous executable")


if __name__ == "__main__":
    unittest.main()
