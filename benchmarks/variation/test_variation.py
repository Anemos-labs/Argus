"""Fast structural and failure-path tests. No fixture programs run here."""

import argparse
import copy
import importlib.util
import json
import tempfile
import unittest
from pathlib import Path
from unittest.mock import patch

spec = importlib.util.spec_from_file_location("variation", Path(__file__).with_name("generate.py"))
v = importlib.util.module_from_spec(spec)
spec.loader.exec_module(v)


class VariationTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.inputs = v.trusted_inputs()

    def test_position_and_path_axes_are_independent(self):
        hashes = set()
        for seed in (271828, 314159):
            positions, paths, both = (v.layouts(seed, mode) for mode in v.MODES)
            self.assertCountEqual((p.lines for p in both.values()), v.OFFSETS)
            for pair, layout in both.items():
                self.assertEqual(positions[pair].lines, layout.lines)
                self.assertEqual(paths[pair].lines, 0)
                self.assertEqual(positions[pair].root, "")
                self.assertEqual(paths[pair].root, layout.root)
                self.assertEqual(paths[pair].names, layout.names)
                for name in layout.names:
                    self.assertEqual(positions[pair].path(name), name)
                    self.assertNotEqual(paths[pair].path(name), name)
                    self.assertEqual(Path(name).suffix, Path(layout.path(name)).suffix)
            for plan in (positions, paths, both):
                generated = v.build(self.inputs, plan)
                self.assertEqual(generated, v.build(self.inputs, plan))
                hashes.add(v.digest(generated))
        self.assertEqual(len(hashes), 6)
        first, second = (v.layouts(n, "both") for n in (271828, 314159))
        for pair in first:
            self.assertNotEqual(first[pair].root, second[pair].root)
            self.assertNotEqual(first[pair].lines, second[pair].lines)

    def test_every_source_and_label_round_trips(self):
        for mode in v.MODES:
            plan = v.layouts(271828, mode)
            output = v.build(self.inputs, plan)
            for pair, (language, cases, files) in v.SOURCES.items():
                layout = plan[pair]
                bases, changed = [], []
                for case_id in cases:
                    path = f"{case_id}/case.json"
                    old, new = json.loads(self.inputs[path]), json.loads(output[path])
                    self.assertEqual(new["split"], "dev")
                    undo = {layout.path(name): name for name in files.split()}
                    self.assertEqual(len(undo), len(files.split()))
                    for label in new["expected"]:
                        label["path"] = undo[label["path"]]
                        label["start"] -= layout.lines
                        label["end"] -= layout.lines
                    self.assertEqual(old, new)
                    changed.append(bool(new["expected"]))
                    for state in ("base", "head"):
                        prefix = f"{case_id}/{state}/"
                        tree = {}
                        for name in files.split():
                            data = output[prefix + layout.path(name)]
                            lines = layout.lines if name.endswith(v.EXTENSION[language]) else 0
                            self.assertEqual(data, b"\n" * lines + self.inputs[prefix + name])
                            tree[layout.path(name)] = data
                        if state == "base":
                            bases.append(tree)
                self.assertCountEqual(changed, [False, True])
                self.assertEqual(*bases)

    def test_reject_invalid_seed_and_mode(self):
        for seed in (-1, v.MAX_SEED + 1, 1.5, True):
            with self.assertRaises(ValueError):
                v.layouts(seed, "both")
        for value in ("-1", "4294967296", "+2", "1e3", " 4", "5.2", "0" * 11):
            with self.assertRaises(argparse.ArgumentTypeError):
                v.seed_number(value)
        for value in ("0", "4294967295"):
            self.assertEqual(v.seed_number(value), int(value))
        with self.assertRaises(ValueError):
            v.layouts(0, "external")

    def test_reject_ambiguous_paths_and_bad_references(self):
        for name in ("", "..", "/file", "../file", "p/../file", "p//file", "p/./file", "p\\file",
                     ".git/config", "AGENTS.md", "x/CLAUDE.md", "x/\x00", "y" * 121, "a/" * 130):
            with self.assertRaises(ValueError):
                v.safe_path(name)
        case = {"expected": [{"path": "a.py", "start": 2, "end": 2}]}
        layout = v.Layout("box/", 2, {"a.py": "a.py"})
        original = {"base": {"a.py": b"one\ntwo\n"}, "head": {"a.py": b"one\nthree\n"}}
        generated = {"base": {"box/a.py": b"\n\none\ntwo\n"},
                     "head": {"box/a.py": b"\n\none\nthree\n"}}
        self.assertEqual(v.relocate(case, layout, original, generated)["expected"][0]["start"], 4)
        for first in (0, 1, 3):
            bad = copy.deepcopy(case)
            bad["expected"][0].update(start=first, end=first)
            with self.assertRaises(ValueError):
                v.relocate(bad, layout, original, generated)
        generated["head"]["box/a.py"] = b"\n\none\nfour\n"
        with self.assertRaisesRegex(ValueError, "reference text"):
            v.relocate(case, layout, original, generated)

    def test_partial_or_linked_projection_fails(self):
        plan = v.layouts(7, "both")
        files = v.build(self.inputs, plan)
        with tempfile.TemporaryDirectory() as tmp:
            stage = Path(tmp)
            v.write_files(stage, files)
            damaged = stage / next(iter(files))
            damaged.write_bytes(b"")
            with self.assertRaisesRegex(ValueError, "incomplete"):
                v.projection(stage, self.inputs, plan, files)
            damaged.unlink()
            with self.assertRaisesRegex(ValueError, "incomplete"):
                v.projection(stage, self.inputs, plan, files)
            damaged.symlink_to(stage / "absent")
            with self.assertRaisesRegex(ValueError, "linked"):
                v.projection(stage, self.inputs, plan, files)

    def test_unpinned_sources_are_never_executed(self):
        with tempfile.TemporaryDirectory() as tmp:
            core = Path(tmp) / "fixtures"
            v.write_files(core, self.inputs)
            with patch.object(v, "CORE", core), patch.object(v, "verify") as verifier:
                self.assertEqual(v.trusted_inputs(), self.inputs)
                for name in ("verify.py", ".proofs/kite.go", "amber-23/head/wall.py", "salt-33/case.json"):
                    path = core / name
                    path.write_bytes(self.inputs[name] + b"\n")
                    with self.assertRaisesRegex(ValueError, "pin"):
                        v.generate(Path(tmp) / "new", 1, "position")
                    path.write_bytes(self.inputs[name])
                (core / "amber-23/head/extra").write_bytes(b"")
                with self.assertRaisesRegex(ValueError, "inventory"):
                    v.trusted_inputs()
                (core / "amber-23/head/extra").unlink()
                path = core / ".proofs/kite.go"
                path.unlink()
                path.symlink_to(core / ".proofs/ink.go")
                with self.assertRaisesRegex(ValueError, "regular"):
                    v.trusted_inputs()
                verifier.assert_not_called()

    def test_refuse_existing_or_unsafe_output(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            (root / "existing").mkdir()
            (root / "linked").symlink_to(root / "existing")
            (root / "dangling").symlink_to(root / "absent")
            for name in (root / "existing", root / "linked", root / "linked/new", root / "dangling",
                         root / "existing/../other", root / "absent/new", v.CORE / "output"):
                with self.assertRaises(ValueError):
                    v.destination(name)
            self.assertEqual(v.destination(root / "fresh"), root / "fresh")

    def test_failed_verification_publishes_nothing(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            with patch.object(v, "verify", side_effect=ValueError("wrong result")):
                with self.assertRaisesRegex(ValueError, "wrong result"):
                    v.generate(root / "output", 7, "both")
            self.assertEqual(list(root.iterdir()), [])

            def another_writer(*args):
                (root / "output").mkdir()
                (root / "output/keep").write_bytes(b"existing")
                return 1, 1

            with patch.object(v, "verify", side_effect=another_writer):
                with self.assertRaisesRegex(ValueError, "already exists"):
                    v.generate(root / "output", 7, "both")
            self.assertEqual(list((root / "output").iterdir()), [root / "output/keep"])
            self.assertEqual((root / "output/keep").read_bytes(), b"existing")


if __name__ == "__main__":
    unittest.main()
