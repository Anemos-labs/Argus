"""Offline checks for the public replay tooling. No network or inference."""

import copy
import json
from pathlib import Path
import runpy
import tempfile
import unittest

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


if __name__ == "__main__":
    unittest.main()
