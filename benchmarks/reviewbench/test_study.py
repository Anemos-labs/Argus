"""Offline checks for the public replay tooling. No network or inference."""

import copy
import json
from pathlib import Path
import runpy
import tempfile
import unittest
from unittest.mock import Mock, patch

STUDY = runpy.run_path(str(Path(__file__).with_name("study.py")))


def fixture():
    task = {"base": "a" * 40, "head": "b" * 40}
    meta = dict(file="flags.ts", start_line=17, end_line=18)
    refs = {"task": {
        "1": dict(meta, message="Consumer loses the selected option", tp_fp="tp",
                  context_required="diff-plus-related-files"),
        "2": dict(meta, message="Default is dropped", tp_fp="fp", context_required="diff-only"),
        "3": dict(meta, file="consumer.ts", message="Lost output", tp_fp="tp",
                  context_required="diff-only"),
    }}
    issue = dict(file="flags.ts", line=16, title="Lost selection", claim="Display is reset",
                 confirmed=True, votes=6)
    result = dict(task, protocol="argus-replay/v1", models=["test"], context="repository",
                  depth="deep", team=32, status="partial", confirmed=1, unconfirmed=1,
                  claims=[issue, dict(issue, confirmed=False, votes=1, claim="Missing default")],
                  withheld=0, durationMs=10, inputTokens=100, outputTokens=11, providerTurns=3, cutoffs=0)
    return {"task": task}, refs, {"task": result}


class StudyTest(unittest.TestCase):
    def test_suite(self):
        suite = STUDY["SUITE"]
        self.assertEqual(list(suite), ["dev", "holdout"])
        self.assertEqual([len(v) for v in suite.values()], [16, 16])
        keys = suite["dev"] + suite["holdout"]
        self.assertEqual(len(set(keys)), 32)
        self.assertEqual(len({k.rsplit("_", 1)[0] for k in keys}), len(keys))

    def test_blind_and_score(self):
        _, refs, run = fixture()
        alt = copy.deepcopy(run)
        alt["task"]["models"] = ["other"]
        alt["task"]["claims"][0]["votes"] = 2
        rows = STUDY["blind"]({"a": run, "b": alt}, refs)
        self.assertEqual(len(rows), 2)
        for term in ("tp_fp", "models", "votes", "confirmed", "consumer.ts"):
            self.assertNotIn(term, json.dumps(rows))
        sheet = copy.deepcopy(rows)
        with self.assertRaises(ValueError):
            STUDY["decisions"](rows, sheet)
        for row in sheet.values():
            row["matches"] = ["2" if row["issue"]["claim"] == "Missing default" else "1"]
        results = STUDY["decisions"](rows, sheet)
        for confirmed_only in (True, False):
            stats = STUDY["summarize"](run, refs, results, confirmed_only)
            self.assertEqual(stats["target"], 2)
            self.assertEqual(stats["found"], 1)
            self.assertEqual(stats["foundBeyondDiff"], 1)
            self.assertEqual(stats["partial"], 1)
            self.assertEqual(stats["matchesRejected"], int(not confirmed_only))
        for bad in (["3"], [1], ["1", "1"], "1", None):
            sheet[next(iter(rows))]["matches"] = bad
            with self.assertRaises(ValueError):
                STUDY["decisions"](rows, sheet)

    def test_alternating_pairs(self):
        jobs = list(STUDY["schedule"](["one", "two"], "v1", "paired"))
        self.assertEqual(jobs, [("one", "v1-diff", "diff"),
                                ("one", "v1-repository", "repository"),
                                ("two", "v1-repository", "repository"),
                                ("two", "v1-diff", "diff")])

    def test_duplicate_coverage_and_missing_trials(self):
        cases, refs, run = fixture()
        t = run["task"]
        t["claims"][1] = t["claims"][0]
        t["confirmed"], t["unconfirmed"] = 2, 0
        match_id, _ = STUDY["candidate"]("task", t["claims"][0])
        stats = STUDY["summarize"](run, refs, {match_id: {"1"}}, True)
        self.assertEqual(stats["found"], 1)
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            with self.assertRaises(ValueError):
                STUDY["trials"](root, cases)
            path = root / "task.json"
            STUDY["save"](path, t)
            self.assertEqual(STUDY["trials"](root, cases), run)
            with self.assertRaises(FileExistsError):
                STUDY["save"](path, t)
            for bad in (dict(t, status="planned"), dict(t, head="a" * 40),
                        dict(t, confirmed=3), dict(t, claims=[]), dict(t, withheld=-1),
                        dict(t, status="complete", coverage={"verified": 0, "paths": 1})):
                path.write_text(json.dumps(bad))
                with self.assertRaises(ValueError):
                    STUDY["trials"](root, cases)

    def test_clean_and_failed_reviews_do_not_erase_misses(self):
        _, refs, run = fixture()
        for status in ("complete", "failed"):
            run["task"].update(claims=[], status=status, confirmed=0, unconfirmed=0)
            stats = STUDY["summarize"](run, refs, {}, False)
            self.assertEqual(stats[status], 1)
            self.assertEqual(stats["found"], 0)
            self.assertEqual(stats["target"], 2)
            self.assertEqual(stats["inputTokens"], 100)


class HumanFeedbackTest(unittest.TestCase):
    def test_pins_and_mirror_names(self):
        pins = STUDY["SWE"]["PINS"]
        self.assertEqual(len(pins), 25)
        self.assertEqual(len(set(pins.values())), 25)
        for key, digest in pins.items():
            self.assertRegex(key, r"^[\w.-]+__[0-9]+$")
            self.assertRegex(digest, r"^[0-9a-f]{64}$")
        with tempfile.TemporaryDirectory() as root:
            for name in ("", "a", "a/b/c", "../b", "a/.git", "ssh://example.invalid", "a/b?"):
                with self.assertRaises(ValueError):
                    STUDY["mirror"](Path(root) / "mirror", name, "a" * 40)

    def test_partial_fetch_can_be_retried(self):
        mirror = STUDY["mirror"]
        with tempfile.TemporaryDirectory() as root:
            dest = Path(root) / "mirrors" / "case"
            fetch = Mock(side_effect=[b"", OSError("interrupted")])
            with patch.dict(mirror.__globals__, git=fetch), self.assertRaises(OSError):
                mirror(dest, "sample/drawing", "a" * 40)
            self.assertEqual(list(dest.parent.iterdir()), [])
            with patch.dict(mirror.__globals__, git=Mock(return_value=b"commit\n")):
                mirror(dest, "sample/drawing", "a" * 40)
                self.assertTrue(dest.is_dir())
                with self.assertRaises(ValueError):
                    mirror(dest, "sample/drawing", "a" * 40)

    def test_snapshot_checks_paths_modes_and_both_objects(self):
        swe = STUDY["SWE"]
        patch = ("diff --git a/lib.ts b/lib.ts\nold mode 100644\nnew mode 100755\n"
                 "index 1234567..abcdef0\n--- a/lib.ts\n+++ b/lib.ts\n"
                 "diff --git a/added.py b/added.py\nnew file mode 100644\n"
                 "index 0000000..dddcccb\n--- /dev/null\n+++ b/added.py\n")
        task = {"edits": swe["deltas"](patch, ["added.py", "lib.ts"])}
        full = patch
        for prefix in ("0000000", "1234567", "abcdef0", "dddcccb"):
            full = full.replace(prefix, prefix.ljust(40, "0"))
        swe["verify_delta"](task, full.encode())
        for bad in (full.replace("1234567", "2234567"), full.replace("dddcccb", "dddcccc"),
                    full.replace("755", "644"), full.replace("lib.ts", "other.ts"),
                    full + "diff --git a/extra.py b/extra.py\n", full.split("diff --git a/added")[0]):
            with self.assertRaises(ValueError):
                swe["verify_delta"](task, bad.encode())

    def test_manifest_read_offline_and_tamper_check(self):
        swe = STUDY["SWE"]
        with tempfile.TemporaryDirectory() as folder:
            root = Path(folder)
            with self.assertRaises(FileNotFoundError):
                swe["load_cases"](root)
            manifest = root / "swe-reference" / swe["EVAL"]
            manifest.parent.mkdir(parents=True)
            manifest.write_text("[]")
            with self.assertRaisesRegex(ValueError, "Unexpected dataset file"):
                swe["load_cases"](root)

    def test_same_cause_across_files_without_replies_or_names(self):
        swe = STUDY["SWE"]
        task = {"nwo": "sample/drawing", "number": 5}
        human = dict(file="toolbar.ts", line=None, body="Lost display", comment_id="10",
                     reviewer="private-name")
        meta = dict(task_id="task", repo=task["nwo"], pr_number=5, substantive_comment_ids=["10"],
                    comments=[human, dict(human, comment_id="11", body="A reply")],
                    substantive_comment_count=1)
        comments = swe["comments"]("task", task, meta)
        self.assertEqual(comments, {"0": dict(file="toolbar.ts", line=None, message="Lost display")})
        for change in (dict(pr_number=6), dict(task_id="else"), dict(repo="other/drawing"),
                       dict(substantive_comment_ids=["10", "10"]),
                       dict(comments=[human, human]), dict(comments=[])):
            with self.assertRaises(ValueError):
                swe["comments"]("task", task, dict(meta, **change))
        _, _, run = fixture()
        refs = {"task": comments}
        sheet = STUDY["blind"]({"arm1": run}, refs, human=True)
        for term in ("private-name", "A reply", "confirmed", "votes", "arm1"):
            self.assertNotIn(term, json.dumps(sheet))
        for row in sheet.values():
            self.assertEqual(row["compare"], comments)
            row["matches"] = ["0"]
        matches = STUDY["decisions"](STUDY["blind"]({"arm1": run}, refs, human=True), sheet)
        for only in (True, False):
            stats = STUDY["summarize"](run, refs, matches, only, human=True)
            self.assertEqual(stats["humanComments"], 1)
            self.assertEqual(stats["matchedComments"], 1)
            self.assertEqual(stats["prsWithMatches"], 1)
            self.assertEqual(stats["reportsMatchingHumans"], 1 if only else 2)
            self.assertNotIn("matchesRejected", stats)
            self.assertNotIn("foundBeyondDiff", stats)
        run["task"].update(status="failed", claims=[], confirmed=0, unconfirmed=0)
        misses = STUDY["summarize"](run, refs, {}, True, human=True)
        self.assertEqual(misses["humanComments"], 1)
        self.assertEqual(misses["matchedComments"], 0)


if __name__ == "__main__":
    unittest.main()
