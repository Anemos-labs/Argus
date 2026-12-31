"""Offline checks for the public replay tooling. No network or inference."""

import copy
import json
from pathlib import Path
import runpy
import tempfile
from types import SimpleNamespace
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


class NavigationTest(unittest.TestCase):
    def setUp(self):
        self.nav = runpy.run_path(str(Path(__file__).with_name("navigation.py")))

    def test_selection_from_pinned_blobs_only(self):
        # Repeat a blob with a new name, then try a symlink and a large file.
        study = self.nav["STUDY"]
        first, large = b"a" * 40, b"b" * 40
        def git(repo, cmd, *args):
            if cmd == "diff-tree":
                return b"".join(b":100644 " + mode + b" " + first + b" " + oid + b" M\0" + path + b"\0"
                                for mode, oid, path in [
                                    (b"100644", first, b"menu.ts"), (b"100755", first, b"copied.ts"),
                                    (b"120000", b"c" * 40, b"link.py"), (b"100644", large, b"big.ts"),
                                    (b"100644", b"d" * 40, b"data.txt")])
            self.assertEqual(cmd, "cat-file")
            if args == ("-s", large):
                return b"300001"
            self.assertEqual(args[1], first)
            return b"4" if args[0] == "-s" else b"text"
        cases = {"example": {"base": "1" * 40, "head": "2" * 40}}
        verify = Mock()
        with patch.dict(study, git=git, verify_snapshot=verify, load_cases=lambda *_: cases):
            self.assertEqual(list(self.nav["blobs"](Path("study"), ["dev"])), [("ts", b"text")])
        verify.assert_called_once_with(Path("study/mirrors/example"), cases["example"])

    def test_names_and_calls_are_different_labels(self):
        def node(kind, start, end, children=(), **fields):
            return SimpleNamespace(type=kind, start_byte=start, end_byte=end, text=b"openMenu",
                                   child_by_field_name=fields.get, named_children=children)
        call = node("call_expression", 49, 59, function=node("identifier", 49, 57))
        func = node("method_definition", 10, 70, [call], name=node("property_identifier", 10, 18))
        self.assertEqual(self.nav["positions"](func, "typescript"), ([(10, 18, 70)], [(49, 57)]))


class StudyTest(unittest.TestCase):
    def test_suite(self):
        suite = STUDY["SUITE"]
        self.assertEqual(list(suite), ["dev", "holdout", "context"])
        self.assertEqual([len(v) for v in suite.values()], [16, 16, 16])
        keys = [key for group in suite.values() for key in group]
        self.assertEqual(len(set(keys)), 48)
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
            self.assertEqual(stats["targetDiffOnly"], 1)
            self.assertEqual(stats["foundDiffOnly"], 0)
            self.assertEqual(stats["targetRelatedFiles"], 1)
            self.assertEqual(stats["foundRelatedFiles"], 1)
            self.assertEqual(stats["targetProjectContext"], 0)
            self.assertEqual(stats["foundProjectContext"], 0)
            self.assertEqual(stats["prsWithMatches"], 1)
            self.assertEqual(stats["prsWithContextMatches"], 1)
            self.assertEqual(stats["partial"], 1)
            self.assertEqual(stats["matchesRejected"], int(not confirmed_only))
        for bad in (["3"], [1], ["1", "1"], "1", None):
            sheet[next(iter(rows))]["matches"] = bad
            with self.assertRaises(ValueError):
                STUDY["decisions"](rows, sheet)

    def test_context_scores_count_distinct_issues_after_matching(self):
        _, refs, run = fixture()
        refs["task"]["1"]["context_required"] = "broader-project-context"
        issue = run["task"]["claims"][0]
        run["task"]["claims"].append(dict(issue))
        run["task"]["confirmed"] += 1
        sheet = STUDY["blind"]({"a": run}, refs, split="context")
        self.assertNotIn("context_required", json.dumps(sheet))
        self.assertNotIn("broader-project-context", json.dumps(sheet))
        key, _ = STUDY["candidate"]("task", issue)
        stats = STUDY["summarize"](run, refs, {key: {"1"}}, True, split="context")
        self.assertEqual(stats["found"], 1)
        self.assertEqual(stats["foundProjectContext"], 1)
        self.assertEqual(stats["foundBeyondDiff"], 1)
        self.assertEqual(stats["prsWithContextMatches"], 1)
        for missing in (False, True):
            with self.subTest(missing=missing):
                if missing:
                    del refs["task"]["1"]["context_required"]
                else:
                    refs["task"]["1"]["context_required"] = "unrecognized"
                with self.assertRaisesRegex(ValueError, "Unknown context label"):
                    STUDY["summarize"](run, refs, {key: {"1"}}, True, split="context")

    def test_alternating_pairs(self):
        jobs = list(STUDY["schedule"](["one", "two"], "v1", "paired"))
        self.assertEqual(jobs, [("one", "v1-diff", "diff"),
                                ("one", "v1-repository", "repository"),
                                ("two", "v1-repository", "repository"),
                                ("two", "v1-diff", "diff")])

    def test_resume_checks_both_builds_and_all_arms_first(self):
        cases, _, runs = fixture()
        cases["next"] = dict(cases["task"], head="f" * 40)
        jobs = list(STUDY["schedule"](cases, "study", "paired"))
        args = SimpleNamespace(live=True, binary=Path("review"), team=32, depth="deep", models="test")
        first = dict(runs["task"], protocol="argus-replay/v2", claimsEnabled=True,
                     timeoutNs=600_000_000_000, budgetUsd=5, status="failed",
                     claims=[], confirmed=0, unconfirmed=0, context="diff",
                     binarySha256="1"*64, workerSha256="2"*64)
        def binary(path):
            return ("1" if path == args.binary else "2")*64

        pending = STUDY["pending"]
        with tempfile.TemporaryDirectory() as tmp, patch.dict(pending.__globals__, fingerprint=binary):
            root = Path(tmp)
            for arm in ["study-diff", "study-repository"]:
                (root / arm).mkdir()
            STUDY["save"](root / "study-diff" / "task.json", first)
            self.assertEqual(pending(args, root, cases, jobs), jobs[1:])
            second = dict(first, context="repository")
            path = root / "study-repository" / "task.json"
            for field, value in (("binarySha256", "3"*64), ("workerSha256", "4"*64),
                                 ("budgetUsd", 6), ("timeoutNs", 10), ("team", 16),
                                 ("models", ["other"]), ("context", "diff"), ("base", "c"*40)):
                path.write_text(json.dumps(dict(second, **{field: value})))
                with self.assertRaises(ValueError, msg=field):
                    pending(args, root, cases, jobs)
            path.write_text(json.dumps(second))
            self.assertEqual(pending(args, root, cases, jobs), jobs[2:])
            path.unlink()
            path.symlink_to(root / "study-diff" / "task.json")
            with self.assertRaises(ValueError):
                pending(args, root, cases, jobs)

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

    def test_build_and_budget_must_be_consistent_within_a_run(self):
        cases, _, run = fixture()
        first = dict(run["task"], protocol="argus-replay/v2", binarySha256="a" * 64,
                     workerSha256="c" * 64, timeoutNs=12000000000, budgetUsd=1.5, claimsEnabled=True)
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            cases["second"] = cases["task"]
            STUDY["save"](root / "task.json", first)
            path = root / "second.json"
            STUDY["save"](path, first)
            self.assertEqual(len(STUDY["trials"](root, cases)), 2)
            for other in (dict(first, binarySha256="b" * 64), dict(first, timeoutNs=1),
                          dict(first, workerSha256="d" * 64), dict(first, budgetUsd=2), run["task"]):
                path.write_text(json.dumps(other))
                with self.assertRaises(ValueError):
                    STUDY["trials"](root, cases)
        for invalid in (dict(first, binarySha256="bad"), dict(first, timeoutNs=True),
                        dict(first, claimsEnabled=False), dict(first, budgetUsd=float("inf")),
                        dict(first, timeoutNs=0), dict(first, protocol="argus-replay/v1")):
            with self.assertRaises(ValueError):
                STUDY["identity"](invalid)

    def test_interactions_are_separate_from_coverage_and_issue_matches(self):
        _, refs, run = fixture()
        trial = run["task"]
        trial.update(claims=[], confirmed=0, unconfirmed=0,
                     sources={"files": {"source": 5, "tests": 1},
                              "lookups": 3, "includedLookups": 2,
                              "citations": {"edits": 3, "source": 2, "tests": 1}})
        stats = STUDY["summarize"](run, refs, {}, True)
        self.assertNotIn("sourceCited", stats)
        trial["protocol"] = "argus-replay/v2"
        stats = STUDY["summarize"](run, refs, {}, True)
        self.assertEqual([stats[k] for k in ("found", "verified", "sourceSupplied", "sourceCited",
                          "docsCited", "editsCitingContext", "prsWithCitations", "includedLookups")],
                         [0, 0, 5, 2, 0, 3, 1, 2])


class ContrastTest(unittest.TestCase):
    def test_repeatability_tracks_references_not_rewording_or_duplicate_votes(self):
        cases, refs, fixture_run = fixture()
        trial = dict(fixture_run["task"], protocol="argus-replay/v2", binarySha256="0"*64,
                     workerSha256="1"*64, timeoutNs=1234, budgetUsd=3.0, claimsEnabled=True)
        issue = trial["claims"][0]
        same = dict(issue, title="Another phrasing", confirmed=False)
        additional = dict(issue, file="consumer.ts", title="Lost output")
        matches = {STUDY["candidate"]("task", c)[0]: {k}
                   for c, k in ((issue, "1"), (same, "1"), (additional, "3"))}
        runs = {name: {"task": dict(trial, claims=cs, status=s)} for name, cs, s in (
            ("a", [issue, issue, additional], "complete"), ("b", [same, additional], "complete"),
            ("c", [additional], "partial"))}
        repeat = STUDY["repeatability"]
        result = repeat(cases, runs, refs, matches)
        self.assertEqual(result["confirmed"]["targetsByRunCount"], [0, 1, 0, 1])
        self.assertEqual(result["all"]["targetsByRunCount"], [0, 0, 1, 1])
        self.assertEqual(result["all"]["foundPerRun"], {"a": 2, "b": 2, "c": 1})
        self.assertEqual(result["alwaysComplete"], 0)
        self.assertNotIn(issue["title"], json.dumps(result))
        runs["c"]["task"].update(claims=[], status="failed")
        self.assertEqual(repeat(cases, runs, refs, matches)["all"]["targetsByRunCount"], [0, 0, 2, 0])
        for change in (dict(head="a"*40), dict(workerSha256="2"*64), dict(team=64),
                       dict(binarySha256="3"*64), dict(protocol="argus-replay/v1")):
            with self.assertRaises(ValueError):
                repeat(cases, {**runs, "c": {"task": dict(trial, **change)}}, refs, matches)
        with self.assertRaises(ValueError):
            repeat(cases, {"a": runs["a"]}, refs, matches)

    def test_tail_latency_and_reported_usage_include_failures(self):
        cases, refs, runs = fixture()
        trial = dict(runs["task"], claims=[], confirmed=0, unconfirmed=0,
                     status="failed", costUsd=.002, reasoningTokens=8)
        trials = {str(n): dict(trial, durationMs=n*100) for n in range(1, 11)}
        labels = {k: refs["task"] for k in trials}
        stats = STUDY["summarize"](trials, labels, {}, True)
        self.assertEqual((stats["medianMs"], stats["p90Ms"]), (550, 900))
        self.assertEqual(stats["reportedReasoningTokens"], 80)
        self.assertEqual(stats["reportedCostUsd"], .02)
        del trials["3"]["costUsd"]
        self.assertNotIn("reportedCostUsd", STUDY["summarize"](trials, labels, {}, True))
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for bad in (dict(costUsd=-1), dict(reasoningTokens=12), dict(reasoningTokens=True)):
                (root / "task.json").write_text(json.dumps(dict(trial, **bad)))
                with self.assertRaises(ValueError):
                    STUDY["trials"](root, cases)

    def test_paired_references_and_projects(self):
        _, example, trial = fixture()
        issue, other = trial["task"]["claims"]
        issue2 = dict(issue, file="consumer.ts", title="Lost output")
        cases = {k: {"nwo": name} for k, name in zip("abcd", ("org/X", "org/x", "org/Y", "org/Z"))}
        refs = {k: example["task"] for k in cases}
        before = {"a": [], "b": [], "c": [issue, issue], "d": [issue2]}
        after = {"a": [issue, issue, other], "b": [issue], "c": [issue2], "d": []}
        runs = {n: {k: {"claims": rows[k], "durationMs": ms}
                    for k, ms in zip(cases, durations)}
                for n, rows, durations in (("prior", before, (4, 7, 10, 40)),
                                           ("next", after, (8, 7, 8, 50)))}
        matches = {STUDY["candidate"](k, claim)[0]: {target} for k in cases
                   for claim, target in ((issue, "1"), (other, "2"), (issue2, "3"))}
        stats = STUDY["contrast"](cases, runs, refs, matches)
        self.assertEqual(stats["baseline"], "prior")
        pair = stats["comparisons"]["next"]
        self.assertEqual(pair["medianPairedMs"], 2)
        # c has a gain and a loss even though its total is unchanged.
        self.assertEqual(pair["confirmed"], dict(gained=3, lost=2, both=0, more=2,
                         tied=1, fewer=1, net=1, netWithoutOneProject=[-1, 2]))
        self.assertEqual(pair["all"], pair["confirmed"])
        human = STUDY["contrast"](cases, runs, refs, matches, split="swe")
        self.assertEqual(human["unit"], "human comments")
        self.assertEqual(human["comparisons"]["next"]["all"]["gained"], 4)
        self.assertNotIn(issue["title"], json.dumps(stats))
        del runs["next"]["a"]
        with self.assertRaises(ValueError):
            STUDY["contrast"](cases, runs, refs, matches)

    def test_complete_pairs_required(self):
        _, refs, run = fixture()
        cases = {"task": {"nwo": "demo/one"}}
        for trial in run.values():
            trial["claims"] = []
        with self.assertRaises(ValueError):
            STUDY["contrast"](cases, {"a": run}, refs, {})
        result = STUDY["contrast"](cases, {"a": run, "b": run}, refs, {})
        self.assertNotIn("netWithoutOneProject", result["comparisons"]["b"]["all"])
        self.assertFalse(result["comparisons"]["b"]["buildsRecorded"])
        alt = {"task": dict(run["task"], context="diff", models=["alternative"])}
        result = STUDY["contrast"](cases, {"a": run, "b": alt}, refs, {})
        self.assertEqual(result["comparisons"]["b"]["differentSettings"], ["models", "context"])
        self.assertNotIn("alternative", json.dumps(result))


class VerifiedTest(unittest.TestCase):
    def test_pinned_pr_inventory_includes_binary_changes(self):
        adapter = STUDY["VERIFIED"]
        cases = STUDY["load_cases"](None, "verified")
        self.assertEqual(len(cases), 16)
        self.assertEqual(len({t["nwo"] for t in cases.values()}), 8)
        self.assertEqual(len({t["row"] for t in cases.values()}), 16)
        for key, task in cases.items():
            self.assertEqual(key, task["nwo"].replace("/", "_") + "__" + str(task["number"]))
            for field in ("base", "head"):
                self.assertRegex(task[field], "^[0-9a-f]{40}$")
            for field in ("paths", "reference"):
                self.assertRegex(task[field], "^[0-9a-f]{64}$")
        task = dict(files=2, paths=adapter["digest"](["a.py", "b.png"]), added=1, removed=2)
        data = b"-\t-\tb.png\0" b"1\t2\ta.py\0"
        adapter["verify_delta"](task, data)
        for wrong in (data + data, data.replace(b"b.png", b"a.py"),
                      data.replace(b"a.py", b"c.py"), data.replace(b"2", b"3")):
            with self.assertRaises(ValueError):
                adapter["verify_delta"](task, wrong)

    def test_missing_rows_cannot_replace_pinned_references(self):
        adapter = STUDY["VERIFIED"]
        label = dict(repo="sample/catalog", bug_origin_pr=5,
                     bug_description="Total ignores discounts", correct_fix="Apply discount")
        task = dict(row=0, nwo="sample/catalog", number=5, reference=adapter["digest"](label))
        item = dict(row_idx=0, truncated_cells=[], row=label)
        page = dict(partial=False, num_rows_total=174, rows=[item])
        with tempfile.TemporaryDirectory() as d, patch("urllib.request.urlopen") as get:
            resp = get.return_value.__enter__.return_value
            resp.getheader.return_value = adapter["REVISION"]
            for bad in (dict(page, partial=True), dict(page, rows=[]),
                        dict(page, rows=[dict(item, truncated_cells=["correct_fix"])]),
                        dict(page, rows=[dict(item, row=dict(label, correct_fix="Other"))])):
                resp.read.return_value = json.dumps(bad).encode()
                with self.assertRaises(ValueError):
                    adapter["references"](Path(d), {"task": task}, download=True)
            resp.getheader.return_value = "unrelated"
            resp.read.return_value = json.dumps(page).encode()
            with self.assertRaises(ValueError):
                adapter["references"](Path(d), {"task": task}, download=True)
            resp.getheader.return_value = adapter["REVISION"]
            refs = adapter["references"](Path(d), {"task": task}, download=True)
            get.reset_mock()
            self.assertEqual(refs, adapter["references"](Path(d), {"task": task}))
            get.assert_not_called()
            with self.assertRaises(ValueError):
                adapter["references"](Path(d), {"task": dict(task, number=6)})

    def test_one_target_per_originating_pr_even_for_repeated_findings(self):
        _, _, run = fixture()
        refs = {"task": {"0": {"defect": "Broken discount", "laterFix": "Update consumer"}}}
        rows = STUDY["blind"]({"test": run}, refs, split="verified")
        self.assertEqual(len(rows), 2)
        for row in rows.values():
            self.assertEqual(row["compare"], refs["task"])
            row["matches"] = ["0"]
        matches = STUDY["decisions"](STUDY["blind"]({"test": run}, refs, split="verified"), rows)
        for confirmed in (True, False):
            stats = STUDY["summarize"](run, refs, matches, confirmed, split="verified")
            self.assertEqual(stats["knownDefects"], 1)
            self.assertEqual(stats["detectedDefects"], 1)
            self.assertEqual(stats["reportsMatchingDefect"], 1 if confirmed else 2)
            self.assertNotIn("foundBeyondDiff", stats)
            self.assertNotIn("laterFix", json.dumps(stats))
        run["task"].update(status="failed", claims=[], confirmed=0, unconfirmed=0)
        missed = STUDY["summarize"](run, refs, {}, False, split="verified")
        self.assertEqual((missed["knownDefects"], missed["detectedDefects"]), (1, 0))


class ValidationTest(unittest.TestCase):
    def test_pinned_projects_and_source_totals(self):
        cases = STUDY["load_cases"](None, "validation")
        self.assertEqual(len(cases), 18)
        self.assertEqual(len({t["nwo"] for t in cases.values()}), len(cases))
        self.assertEqual([sum(t[m] for t in cases.values()) for m in ("files", "added", "removed")],
                         [62, 1322, 268])
        for key, task in cases.items():
            self.assertEqual(key, task["nwo"].replace("/", "_") + "_" + str(task["number"]))
            self.assertRegex(task["paths"], r"^[a-f0-9]{64}$")
            for field in ("base", "head"):
                self.assertRegex(task[field], r"^[a-f0-9]{40}$")
            self.assertNotIn("bugs", task)

    def test_data_digest_revisions_and_no_partial_download(self):
        import hashlib

        task = dict(nwo="sample/catalog", number=11, base="a" * 40, head="b" * 40, files=2)
        key = "sample_catalog_11"
        row = dict(repo=task["nwo"], pr=11, merge_base_sha=task["base"], head_sha=task["head"],
                   changed_files=2, bugs=[dict(description="Wrong total", locations=[], source="later-fix")])
        cases = {key: task}
        adapter = STUDY["VALIDATION"]
        check = adapter["checked"]
        data = json.dumps(row).encode() + b"\n"
        fingerprint = hashlib.sha256(data).hexdigest()
        with tempfile.TemporaryDirectory() as d, patch("urllib.request.urlopen") as get, \
                patch.dict(check.__globals__, DIGEST=fingerprint):
            resp = get.return_value.__enter__.return_value
            resp.read.return_value = data[:-1]
            directory = Path(d) / "study"
            with self.assertRaises(ValueError):
                adapter["references"](directory, cases, download=True)
            self.assertFalse(list(directory.iterdir()))
            resp.read.return_value = data
            refs = adapter["references"](directory, cases, download=True)
            self.assertTrue(refs[key]["0"]["laterFix"])
            get.reset_mock()
            self.assertEqual(adapter["references"](directory, cases), refs)
            get.assert_not_called()
            for invalid in (dict(number=7), dict(files=1), dict(base=task["head"]),
                            dict(head=task["base"]), dict(nwo="unrelated/catalog")):
                with self.assertRaises(ValueError):
                    check(data, {key: dict(task, **invalid)})
            with self.assertRaisesRegex(ValueError, "Missing"):
                check(data, {"unknown": task})
            for bad in (data + data, json.dumps(dict(row, bugs=[])).encode()):
                with patch.dict(check.__globals__, DIGEST=hashlib.sha256(bad).hexdigest()):
                    with self.assertRaises(ValueError):
                        check(bad, cases)

    def test_matches_bugs_across_files_and_hides_provenance(self):
        _, _, run = fixture()
        refs = {"task": {
            "0": dict(defect="Bad output", laterFix=True, locations=[{"file": "other.ts"}]),
            "1": dict(defect="Bad default", laterFix=False, locations=[]),
            "2": dict(defect="Missing field", laterFix=True, locations=[]),
        }}
        sheet = STUDY["blind"]({"review": run}, refs, split="validation")
        self.assertNotIn("laterFix", json.dumps(sheet))
        for row in sheet.values():
            self.assertEqual(set(row["compare"]), {"0", "1", "2"})
            self.assertEqual(row["compare"]["0"]["locations"][0]["file"], "other.ts")
            row["matches"] = ["0"] if row["issue"]["claim"] == "Display is reset" else ["0", "1"]
        pristine = STUDY["blind"]({"review": run}, refs, split="validation")
        decisions = STUDY["decisions"](pristine, sheet)
        for confirmed in (True, False):
            stats = STUDY["summarize"](run, refs, decisions, confirmed, split="validation")
            self.assertEqual(stats["knownDefects"], 3)
            self.assertEqual(stats["detectedDefects"], 1 if confirmed else 2)
            self.assertEqual((stats["laterFixed"], stats["detectedLaterFixed"]), (2, 1))
            self.assertEqual(stats["reportsMatchingDefect"], 1 if confirmed else 2)
        run["task"].update(status="failed", claims=[], confirmed=0, unconfirmed=0)
        stats = STUDY["summarize"](run, refs, {}, False, split="validation")
        self.assertEqual((stats["knownDefects"], stats["detectedDefects"]), (3, 0))
        self.assertEqual((stats["laterFixed"], stats["detectedLaterFixed"]), (2, 0))


class RepairTest(unittest.TestCase):
    def test_fix_stays_in_the_index_and_is_reproducible(self):
        git = STUDY["git"]
        apply = STUDY["REPAIRS"]["apply_fix"]
        with tempfile.TemporaryDirectory() as d:
            root = Path(d)
            git(root, "init", "-qb", "main", "--template=")
            text = git(root, "hash-object", "-w", "--stdin", payload=b"old\n")
            tree = git(root, "mktree", payload=b"100644 blob " + text.strip() + b"\tui.js\n")
            who = b"Test <test@example.invalid> 1600000000 +0000\n"
            commit = b"tree " + tree + b"author " + who + b"committer " + who + b"\nTest\n"
            head = git(root, "hash-object", "-t", "commit", "-w", "--stdin",
                       payload=commit).strip().decode()
            git(root, "update-ref", "--no-deref", "HEAD", head)
            patch_text = "--- a/ui.js\n+++ b/ui.js\n@@ -1 +1 @@\n-old\n+new\n"
            repaired = apply(git, root, head, patch_text)
            self.assertEqual(apply(git, root, head, patch_text), repaired)
            self.assertEqual(git(root, "cat-file", "blob", repaired + ":ui.js"), b"new\n")
            self.assertEqual(git(root, "cat-file", "blob", "HEAD:ui.js"), b"old\n")
            self.assertEqual(list(root.iterdir()), [root / ".git"])
            with self.assertRaises(ValueError):
                apply(git, root, repaired, patch_text)
            with self.assertRaises(STUDY["subprocess"].CalledProcessError):
                apply(git, root, head, patch_text.replace("-old", "-unknown"))
            with self.assertRaises(ValueError):
                apply(git, root, head, patch_text.replace("+new", "+old"))

    def test_paired_outcomes_require_two_complete_visible_results(self):
        cases = STUDY["load_cases"](None, "repairs")
        self.assertEqual(len(cases), 14)
        _, _, fixture_run = fixture()
        results, refs, answers = {}, {}, {}
        # alternate which side comes first in each consecutive pair
        for i, (key, task) in enumerate(cases.items()):
            original = STUDY["VERIFIED"]["PINS"][task["origin"]]
            self.assertEqual(original["base"], task["base"])
            self.assertEqual(original["head"] == task["head"], (i // 2) % 2 == i % 2)
            row = dict(fixture_run["task"], base=task["base"], head=task["head"],
                       status="complete", coverage={"paths": 1, "verified": 1})
            if i == 8:
                row.update(status="failed", stoppedAt="search")
            if i == 11:
                row.update(status="partial", stoppedAt="arbitrary message")
            if i == 13:
                row.update(claims=[], withheld=2)
            results[key] = row
            refs[key] = {"0": {"defect": "old", "laterFix": "change"}}
            for c in row["claims"]:
                answer = i in (0, 2, 3, 5, 8, 10, 12) or not c["confirmed"]
                answers[STUDY["candidate"](key, c)[0]] = {"0"} if answer else set()
        for confirmed in (True, False):
            tally = STUDY["summarize"](results, refs, answers, confirmed, split="repairs")
            self.assertEqual(tally["snapshots"], 14)
            self.assertEqual(tally["pairs"], 7)
            self.assertEqual(tally["incompletePairs"], 3)
            self.assertEqual(tally["stoppedAtSearch"], 1)
            self.assertNotIn("arbitrary", str(tally).lower())
            self.assertNotIn("detectedDefects", tally)
            self.assertEqual([tally[m] for m in ("beforeOnly", "both", "afterOnly", "neither")],
                             [1, 1, 1, 1] if confirmed else [0, 4, 0, 0])
        with self.assertRaises(ValueError):
            STUDY["contrast"](cases, {"a": results, "b": results}, refs, answers, split="repairs")
        with self.assertRaises(ValueError):
            STUDY["repeatability"](cases, {"a": results, "b": results}, refs, answers, split="repairs")
        rows = STUDY["blind"]({"x": results}, refs, split="repairs")
        for row in rows.values():
            self.assertNotIn("origin", str(row))
            self.assertNotIn("confirmed", str(row))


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
        sheet = STUDY["blind"]({"arm1": run}, refs, split="swe")
        for term in ("private-name", "A reply", "confirmed", "votes", "arm1"):
            self.assertNotIn(term, json.dumps(sheet))
        for row in sheet.values():
            self.assertEqual(row["compare"], comments)
            row["matches"] = ["0"]
        matches = STUDY["decisions"](STUDY["blind"]({"arm1": run}, refs, split="swe"), sheet)
        for only in (True, False):
            stats = STUDY["summarize"](run, refs, matches, only, split="swe")
            self.assertEqual(stats["humanComments"], 1)
            self.assertEqual(stats["matchedComments"], 1)
            self.assertEqual(stats["prsWithMatches"], 1)
            self.assertEqual(stats["reportsMatchingHumans"], 1 if only else 2)
            self.assertNotIn("matchesRejected", stats)
            self.assertNotIn("foundBeyondDiff", stats)
        run["task"].update(status="failed", claims=[], confirmed=0, unconfirmed=0)
        misses = STUDY["summarize"](run, refs, {}, True, split="swe")
        self.assertEqual(misses["humanComments"], 1)
        self.assertEqual(misses["matchedComments"], 0)


if __name__ == "__main__":
    unittest.main()
