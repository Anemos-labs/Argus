"""Rebuild or verify the self-review corpus from the pinned local Argus commit.

No network, worktree source, working history, service state or live PR is used.
Run with no arguments to verify. --output accepts only a fresh destination.
"""
import argparse
import functools
import hashlib
import json
import os
import re
import subprocess
import textwrap
from pathlib import Path

HERE = Path(__file__).resolve().parent
REPO = HERE.parent.parent
PIN = "0b66e01f0d2daf1f9cef0d4a1870813ead131f0a"
MODULE = "github.com/anemos-labs/argus"
SOURCES = {}
CASES = {}


@functools.cache
def source(path):
    """Read one tracked blob at the pin. Suppress lazy fetches on partial clones."""
    env = {
        "PATH": os.environ["PATH"],
        "GIT_CONFIG_GLOBAL": os.devnull,
        "GIT_CONFIG_NOSYSTEM": "1",
        "GIT_NO_LAZY_FETCH": "1",
        "GIT_ALLOW_PROTOCOL": "",
        "GIT_TERMINAL_PROMPT": "0",
        "GIT_NO_REPLACE_OBJECTS": "1",
    }
    p = subprocess.run(["git", "cat-file", "blob", PIN + ":" + path], cwd=REPO,
                       env=env, capture_output=True, timeout=10)
    if p.returncode:
        raise ValueError(f"Local blob unavailable at {PIN} for {path}")
    SOURCES[path] = hashlib.sha256(p.stdout).hexdigest()
    return p.stdout.decode("utf8")


def block(path, marker):
    """Pinned declarations end at a closing brace on its own unindented line."""
    text = source(path)
    start = re.findall("^" + re.escape(marker) + r".*$", text, flags=re.M)
    if len(start) != 1:
        raise ValueError(f"Expected one {marker} in {path}")
    offset = text.index(start[0])
    end = "\n)" if marker == "const (" else "\n}"
    return text[offset:text.index(end, offset) + 2]


def line(path, marker):
    matches = [s.strip() for s in source(path).splitlines() if s.strip().startswith(marker)]
    if len(matches) != 1:
        raise ValueError(f"Expected one {marker} in {path}")
    return matches[0]


def fields(path, name, selectors):
    declaration = block(path, f"type {name} struct")
    rows = [s for s in declaration.splitlines()[1:-1]
            if s.strip() and s.split()[0] in selectors]
    if len(rows) != len(selectors):
        raise ValueError(f"Missing {name} fields")
    return f"type {name} struct {{\n" + "\n".join(rows) + "\n}"


def go(package, imports, *declarations):
    out = [f"package {package}"]
    if imports:
        out.append("import (\n" + "".join(f'"{i}"\n' for i in imports) + ")")
    out.extend(textwrap.dedent(s).strip() for s in declarations)
    return "\n\n".join(out) + "\n"


@functools.cache
def formatted(code):
    return subprocess.run(["gofmt"], input=code, capture_output=True, text=True,
                          check=True, timeout=10).stdout


def replace(text, old, new):
    if text.count(old) != 1:
        raise ValueError(f"Expected one occurrence of {old!r}")
    return text.replace(old, textwrap.dedent(new).strip("\n"))


def add(pair, ids, suite, title, contract, base, changed, mutation, label):
    """Both heads share the same refactor. The affected one changes a single line."""
    path, desired, modified = mutation
    category, pattern, description = label
    base = {"go.mod": source("go.mod"), "CONTRACT.md": textwrap.dedent(contract).strip() + "\n",
            **base}
    head = {**base, **changed}
    seeded = {**head, path: replace(head[path], desired, modified)}
    for files in (base, head, seeded):
        for name in files:
            if name.endswith(".go"):
                files[name] = formatted(files[name])
    before, after = head[path].splitlines(), seeded[path].splitlines()
    if len(before) != len(after):
        raise ValueError(f"Expected a single-line mutation for {pair}")
    index, = [i for i, (a, b) in enumerate(zip(before, after), 1) if a != b]
    if not re.search(pattern, description, re.I):
        raise ValueError(f"Unmatched reference for {pair}")
    for case_id, variant in zip(ids, (seeded, head)):
        labels = []
        if variant is seeded:
            labels.append(dict(path=path, start=index, end=index, category=category,
                               pattern="(?i)" + pattern, description=description))
        metadata = dict(id=case_id, suite=suite, split="holdout", language="go",
                        title=title, pair=pair, expected=labels)
        files = {"case.json": json.dumps(metadata, indent=2, ensure_ascii=False) + "\n"}
        files.update({"base/" + p: s for p, s in base.items()})
        files.update({"head/" + p: s for p, s in variant.items()})
        CASES[case_id] = files


FORMAT = "internal/review/format.go"
SCORE = "internal/bench/score.go"


def reporting():
    # Use the real reporting code and types but omit file I/O, formatting and publishing.
    return go("review", ("crypto/sha256", "encoding/hex", "fmt", "sort", "strings"),
              *(block(FORMAT, "type " + name + " ") for name in
                ("Report", "Change", "Seam", "Counts", "Cite", "Step", "Verdict", "Finding", "Node")),
              line(FORMAT, "var sevOrder ="),
              *(block(FORMAT, "func " + name) for name in
                ("Fingerprint(", "(f Finding) at(", "(f Finding) tally(", "(r *Report) actionable(",
                 "(r *Report) Inline(", "(r *Report) Unproven(", "oneLine(")))


def allocation():
    mixed = "internal/harness/mixed.go"
    run = "internal/review/run.go"
    teams = "internal/review/teams.go"
    assess = "internal/review/assess.go"
    allocation = block(mixed, "func GroupSize(")
    body = go("harness", (), line(mixed, "// GroupSize assigns") + "\n" + allocation)
    updated = replace(body, allocation, """
        func GroupSize(team, models, i int) int {
            if models < 1 || i < 0 || i >= models || team < 1 {
                return 0
            }
            return boundary(team, models, i+1) - boundary(team, models, i)
        }
    """)
    boundary = go("harness", (), """
        // boundary returns the number of workers in the first groups.
        func boundary(team, models, groups int) int {
            each, spare := team/models, team%models
            return groups*each + min(groups, spare)
        }
    """)
    add("allocation", ("arc-71", "arc-26"), "context", "Use roster boundaries to size each group",
        """
        # Review team accounting

        A job uses 8 through 32 workers and can split the work across 1 through 8
        models. Divide workers as evenly as possible. Give the leftover positions
        to the first roster entries in order. Group indices start at zero.
        Invalid indices, nonpositive team sizes and empty rosters yield zero.

        The job ledger shows the requested worker count per model in configuration
        order, even before the group has responded. The single-model mode without
        an explicit roster requests the entire team.
        """,
        {mixed: body,
         "internal/harness/usage.go": go("harness", (),
             "const " + line("internal/harness/harness.go", "Model  ="),
             block(mixed, "type GroupBreakdown "), block(mixed, "type GroupUsage "),
             block("internal/harness/stream.go", "type Stats ")),
         run: go("review", (), fields(run, "Config", {"Team", "Models"}), fields(run, "Outcome", {"Teams"})),
         teams: go("review", ("fmt", "strings", MODULE + "/internal/harness"),
                   block(teams, "type TeamEvidence "), block(teams, "func (out *Outcome) recordTeams("),
                   block(teams, "func distinctNominations(")),
         assess: go("review", ("encoding/json", "slices", "strings"),
                    block(assess, "type ballot "), block(assess, "type observation "),
                    line(FORMAT, "var sevOrder ="), block(assess, "func decodeAnswer("),
                    block(assess, "func corroborates("))},
        {mixed: updated, "internal/harness/boundary.go": boundary},
        ("internal/harness/boundary.go", "min(groups, spare)", "max(0, groups-(models-spare))"),
        ("roster-order",
         r"remainder|leftover|spare|(?:last|later|final|first|earlier|leading|trailing) (?:group|model|entr|roster)|extra (?:slot|position|worker|agent)",
         "The boundary gives spare workers to the last groups instead of the first roster entries."))


def ballots():
    original = reporting()
    updated = replace(original, block(FORMAT, "func (f Finding) tally("), """
        func (f Finding) tally() (yes, no int) {
            if len(f.Verdicts) == 0 {
                return f.Confirms, f.Rejects
            }
            for _, vote := range currentVotes(f.By, f.Verdicts) {
                if vote.Confirm {
                    yes++
                } else {
                    no++
                }
            }
            return
        }
    """)
    votes = go("review", (), """
        // Keep the presentation order of the first response from each worker.
        func currentVotes(author string, votes []Verdict) []Verdict {
            rows := make([]Verdict, 0, len(votes))
            position := make(map[string]int)
            for _, vote := range votes {
                if vote.By != "" {
                    if vote.By == author {
                        continue
                    }
                    if i, ok := position[vote.By]; ok {
                        rows[i] = vote
                        continue
                    }
                    position[vote.By] = len(rows)
                }
                rows = append(rows, vote)
            }
            return rows
        }
    """)
    add("ballots", ("fern-32", "fern-58"), "correctness", "Share the current voter list with the evidence count",
        """
        # Finding evidence

        Named workers can revise a vote. The last verdict from each worker counts
        once. Ignore named votes from the finding's author. Anonymous entries
        represent independent older checks. If no verdicts are available, use
        the stored confirm and reject totals.

        To display a confirmed finding, supporting votes must outnumber opposing
        votes. The reporting layer also checks that a claim and a quote exist.
        """,
        {FORMAT: original},
        {FORMAT: updated, "internal/review/votes.go": votes},
        ("internal/review/votes.go", "position[vote.By]; ok {", "position[vote.By]; ok && i > 0 {"),
        ("voter-revision",
         r"(?:index|position|slot|offset|row|i) (?:zero|0)|first (?:named |recorded |stored |accepted )?(?:vot|review|worker|entry|row|verdict)|double[ -]?count|count(?:s|ed)? twice|duplicate (?:vote|verdict)",
         "A worker in the first row is counted twice when they revise a vote."))


def queue():
    path = "internal/queue/queue.go"
    job = "internal/webhook/webhook.go"
    before = source(path)
    previous = block(path, "func (q *Queue) next(")
    updated = replace(before, previous, """
        func (q *Queue) next() (key, bool) {
            if len(q.turns) > 1 && q.turns[0] == q.last {
                q.rotate()
            }
            for range len(q.turns) {
                id := q.turns[0]
                q.rotate()
                if k, ok := q.firstReady(id); ok {
                    q.last = id
                    return k, true
                }
            }
            return key{}, false
        }
    """)
    ready = go("queue", (), """
        // Called with q.mu held. Removing the job remains the worker's job.
        func (q *Queue) firstReady(installation int64) (key, bool) {
            for _, candidate := range q.lanes[installation] {
                if _, busy := q.running[candidate]; busy {
                    continue
                }
                return candidate, true
            }
            return key{}, false
        }
    """)
    add("turns", ("brass-83", "brass-47"), "context", "Extract installation lane selection from queue rotation",
        """
        # Worker scheduling

        Round-robin turns apply to installations. Within the selected installation
        the oldest runnable pull request gets the slot. A pull request can have one
        queued successor while an older review is still finishing. Leave that
        successor in place until its worker leaves the running set.

        Skip an installation only when it has no runnable job. A worker waits on
        the condition variable when nothing is runnable across the whole queue.
        A new installation gets a turn before repeating the most recent one.
        """,
        {path: before, job: go("webhook", (), block(job, "type Job "))},
        {path: updated, "internal/queue/ready.go": ready},
        ("internal/queue/ready.go", "continue", "return key{}, false"),
        ("lane-progress",
         r"(?:head|front|first|earliest|oldest).{0,44}(?:block|running|busy|successor|item|job|request)|(?:block|skip|starv|stall|delay|miss|prevent).{0,44}(?:job|lane|later|ready|queue|runnable|behind|request)|head[ -]of[ -]line|early return|premature",
         "A busy successor at the front blocks later runnable jobs in its installation."))


def path_rank():
    lookup = "internal/codemap/lookup.go"
    parser = "internal/codemap/parser.go"
    analyze = "internal/codemap/analyze.go"
    decl = block(lookup, "func Lookup(")
    # Lookup already has these inputs in memory at the end of resolution.
    # Preserve the search and neighborhood-building statements verbatim.
    core = "func neighborhood(ctx context.Context, base *snapshot, g graph, query string) (Neighborhood, error) {\n"
    core += decl[decl.index("\tresult := Neighborhood"):decl.index("\tg, err := resolve")]
    core += decl[decl.index("\tresult.Partial = result.Partial || g.partial"):]
    before = go("codemap", ("context", "strings"),
                block(lookup, "const ("), block(lookup, "type Neighborhood "), core)
    updated = replace(before, "if p != query && strings.Contains(strings.ToLower(p), needle) {",
                      "if secondary(p, query, needle) {")
    helper = go("codemap", ("strings",), """
        func secondary(path, query, needle string) bool {
            // The requested path already has a reserved position when present.
            if path == query {
                return false
            }
            return strings.Contains(strings.ToLower(path), needle)
        }
    """)
    add("search", ("shore-12", "shore-69"), "context", "Split direct path hits from the remaining neighbors",
        """
        # Code map search

        Search receives a resolved in-memory baseline. Its paths are unique,
        sorted, and case sensitive. A literal path match comes first. Every
        other path containing the query, ignoring case, follows in path order.
        Select the first result as focus and show its incoming and outgoing links.

        Count every match even if the display list is full. Truncation signals
        limits on matches or links and partial source data. Queries arrive
        validated and nonempty.
        """,
        {lookup: before,
         "internal/codemap/shapes.go": go("codemap", (), block(parser, "type reference "),
             block(parser, "type file "), block("internal/codemap/cache.go", "type snapshot "),
             block("internal/codemap/resolve.go", "type graph "), block(analyze, "type Link "))},
        {lookup: updated, "internal/codemap/matches.go": helper},
        ("internal/codemap/matches.go", "if path == query {", "if strings.EqualFold(path, query) {"),
        ("literal-path",
         r"case[ -]?(?:fold|insensitive|sensitive|only|variant|differ|mismatch)|differ.{0,32}cas(?:e|ing)|equalfold|(?:upper|lower|mixed)[ -]?case|exact (?:case|spelling|path|match)",
         "Case-insensitive exclusion hides a path that differs only in case and was never added as a literal match."))


def families():
    path = "internal/bench/uncertainty.go"
    plan = "internal/bench/plan.go"
    archive = "internal/bench/archive.go"
    before = source(path)
    observe = replace(before, block(path, "func (f familySet) observe("), """
        func (f familySet) observe(pair string, done, affected bool) {
            current := familyResult{missing: !done, affected: affected}
            if prior, ok := f[pair]; ok {
                current = merge(prior, current)
            }
            f[pair] = current
        }
    """)
    merge = go("bench", (), """
        // Combine observations for the same fixture family.
        func merge(past, next familyResult) familyResult {
            return familyResult{
                missing: past.missing || next.missing,
                affected: past.affected || next.affected,
            }
        }
    """)
    add("families", ("iris-45", "iris-68"), "correctness", "Factor repeated family observations into a merge operation",
        """
        # Evidence by family

        For each configuration, group selected cases and all their repetitions by
        fixture family. One family contributes at most one observation per outcome.
        Exclude a family from that outcome until every selected observation has a
        final successful attempt. A success on retry completes the observation.

        Among complete families, any false positive or miss in any round marks
        the family affected. Summarize all cases, regression misses and clean
        control alarms separately. Incomplete families still count as selected.
        """,
        {path: before,
         plan: go("bench", ("strconv", "time"), *(block(plan, "type " + name + " ")
              for name in ("arm", "sample", "plan", "task")), line(plan, "func (t task) key("),
              block(plan, "func (p plan) tasks(")),
         archive: go("bench", (), "const " + line("internal/bench/corpus.go", "maxCases    ="),
                     block(SCORE, "type score "), fields(archive, "attempt", {"score", "Failure"}),
                     block(archive, "type archive "), block(archive, "func (a archive) completed(")),
         "internal/bench/report.go": go("bench", ("fmt",), block("internal/bench/report.go", "func pct("))},
        {path: observe, "internal/bench/merge.go": merge},
        ("internal/bench/merge.go", "past.missing || next.missing", "past.missing && next.missing"),
        ("incomplete-family",
         r"incomplete|partially (?:observed|complete)|missing (?:trial|round|case|observ|repe|result|arm)|denominator|premature|all (?:missing|failed|repeats?|rounds?|trials?)|(?:failed|pending|unfinished|unstarted).{0,44}(?:count|observ|family|round|trial)",
         "A single successful trial can now put an incomplete family into the denominator."))


def matching():
    corpus = "internal/bench/corpus.go"
    first = block(SCORE, "func evaluate(")
    summary = first[first.index("\ttp := maximum("):]
    new_call = replace(first, summary, """
        return reportMatches(strict, weak, candidates, len(c.Expected), len(rep.Unproven()))
    }
    """)
    score = go("bench", ("strings", MODULE+"/internal/review"), block(SCORE, "type score "),
               block(SCORE, "func (s score) utility("), block(SCORE, "func maximum("), first)
    results = go("bench", (), """
        func reportMatches(strict, weak [][]int, candidates, labels, unproven int) score {
            matched := maximum(strict, labels)
            extra := candidates - matched
            return score{
                TruePositives: matched,
                FalsePositives: len(strict) - matched,
                FalseNegatives: labels - matched,
                TextMatches: maximum(weak, labels),
                Duplicates: extra,
                Unproven: unproven,
            }
        }
    """)
    add("matching", ("copper-78", "copper-15"), "correctness", "Extract summary counters from the finding matcher",
        """
        # Inline review scoring

        An eligible finding matches a reference when its explanation matches the
        precompiled expression and its anchor overlaps the reference range in
        that file. Count the largest possible one-to-one matching. Every extra
        prediction contributes a false positive, including another prediction
        for an already matched reference. Report duplicates as a subset of the
        false positives.

        Separately count text matches without the line requirement. Unproven
        findings stay outside inline precision and recall. Anchors use one-based
        inclusive head lines. The reporting layer supplies actionable findings.
        """,
        {SCORE: score, FORMAT: reporting(),
         corpus: go("bench", ("regexp",), block(corpus, "type expectation "),
                    block(corpus, "type fixture "), line(corpus, "type snapshot "))},
        {SCORE: replace(score, first, new_call), "internal/bench/matches.go": results},
        ("internal/bench/matches.go", "len(strict) - matched", "len(strict) - candidates"),
        ("duplicate-precision",
         r"duplicat|one[ -]to[ -]one|same (?:label|reference|finding|expectation)|(?:multiple|extra|second).{0,36}(?:comment|prediction|report|match|finding)|undercount.{0,36}false positive|inflated precision",
         "Subtracting candidate rows omits duplicate predictions from false positives and inflates precision."))


def case_hash(files):
    digest = hashlib.sha256()
    for path, contents in sorted(files.items()):
        digest.update(path.encode() + b"\x00" + contents.encode() + b"\x00")
    return digest.hexdigest()


def generate():
    allocation()
    ballots()
    queue()
    path_rank()
    families()
    matching()
    manifest = {
        "commit": PIN,
        "sources": SOURCES,
        "cases": {key: case_hash(files) for key, files in CASES.items()},
    }
    docs = {"provenance.json": json.dumps(manifest, indent=2, sort_keys=True) + "\n"}
    for case, files in CASES.items():
        for path, text in files.items():
            docs[case + "/" + path] = text
    return docs


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--output", type=Path, help="write into a new directory instead of comparing")
    args = parser.parse_args()
    files = generate()
    if args.output is not None:
        args.output.mkdir(mode=0o700)
        for path, data in files.items():
            target = args.output / path
            target.parent.mkdir(parents=True, exist_ok=True)
            target.write_bytes(data.encode())
        print(f"Materialized {len(CASES)} cases in {args.output}")
        return
    for path, text in files.items():
        target = HERE / path
        if target.is_symlink() or not target.is_file() or target.read_bytes() != text.encode():
            raise ValueError(f"Content drift in {path}")
    print(f"Verified {len(CASES)} cases regenerated from {len(SOURCES)} blobs at {PIN}.")


if __name__ == "__main__":
    main()
