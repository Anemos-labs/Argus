# Can Argus find the code around an edit?

A developer changes `return 42` in a pricing method. The diff may never
mention the method’s name. Can Argus identify it and find the checkout
code that calls it?

In a [test with a small repository](../internal/briefing/methods_test.go),
Argus follows that edit into the caller at line 607 and the unchanged
test at line 602. A method with the same name and a comment near the
top of the file are both distractions. This tests excerpt selection
without asking a model to judge the change.

## What we measured

We also checked the [107 public PRs](reviewbench.md) on 2026-12-31.
We used [Tree-sitter](https://tree-sitter.github.io/tree-sitter/4-code-navigation.html)
to identify functions and calls in 402 changed files, then compared
the same locations with Argus before and after the search change.

| Question | Before (`d549750`) | With method search |
| --- | ---: | ---: |
| Did Argus recognize the name at a function or method definition? | 9,330 / 11,275 | 11,262 / 11,275 |
| Did Argus mistake the name at a call for a definition? Fewer is better. | 0 / 84,711 | 0 / 84,711 |
| Did Argus find the right function name near a line inside it? | 7,810 / 10,515 | 10,145 / 10,515 |

Java went from 0 of 601 method names recognized to 601. C# went from
0 of 354 to 353. TypeScript went from 163 of 759 to 752. The larger
Python sample already recognized all 8,019 definitions. Finding the
surrounding Python function improved from 6,851 to 7,176 of 7,490 probes.

**These numbers measure navigation.** A reviewer can receive the right
code and still miss the bug. See the [AI review results](review-results.md)
for bug detection. We used examples from these projects during development.
The counts describe this sample and aren't a prediction for a new project.

## Why was a file still unverified?

Argus read a file and received eight usable reviews. The final reviewer
reported no issues but named a different file. Argus couldn’t tell
which file the reviewer had assessed.

We replayed the same public PR four times. For the affected file we
kept the evidence and initial reviews fixed within each replay. We asked
Qwen to check them four times per instruction, rotating the order.

| Final check on one assigned file | Returned the right path |
| --- | ---: |
| Generic `"path"` placeholder | 9 of 16 |
| Also ask for the full path with all directories | 13 of 16 |
| Put the actual path in the `checked` example | 15 of 16 |

The diagnostic build was `bf6de0dcf623` with worker `a96230524720`.
These are repeated checks of one tricky file. They don’t measure
the frequency of this error across projects. Live reviews can now
show the exact path in the example and [ask once for a corrected
answer](evidence.md#when-a-final-answer-fails). The answer still has
to name the assigned path. Argus never substitutes a similar name.

In the [16-PR development sample](review-results.md), Qwen confirmed
3 of 58 known issues before the navigation change and 1 after it.
Both runs fully verified 72 of 73 files. The binaries were `93a088df7b55`
and `a994c8d10418`, with the same worker and settings as the
[mixed model comparison](review-results.md#does-combining-models-help).
The second build also changed how Argus recognizes an explicit withdrawal.
Neither run used the new path example. We saw no bug detection gain
in this pair.

### What if the path is right but the line is wrong?

A reviewer might cite the old version of a line or the blank line
beside an edit. Argus can read the file and still reject the citation.
We tried giving the final reviewer a short [guide to valid lines](evidence.md).
We kept the source and reader answers fixed within each PR, alternated
the two final checks and used the same verification rules.

| ReviewBench sample | Without guide | With guide |
| --- | ---: | ---: |
| Held out · valid final checks | 23 / 26 | 24 / 26 |
| Held out · confirmed reference matches | 6 / 77 | 5 / 77 |
| Context · valid final checks | 30 / 32 | 32 / 32 |
| Context · confirmed reference matches | 1 / 75 | 2 / 75 |

**Fewer unusable answers. No clear improvement in bug detection.**
We counted five invalid citations without the guide and one with it.
The two settings produced 11 confirmed findings each. Seven findings
matched a reference without the guide and six did with it. One of
the six described two problems, stale announcements and updates after a
component was removed. That counted as one finding and two reference
matches. Other findings need further assessment.

This comparison used Qwen in deep repository mode, diagnostic build
`c5586f458084` and worker `a96230524720`. A check covers one group of
edits. We counted the first final answers before any retry. The guide
fit in 56 of the 58 checks. We kept both remaining pairs in the counts.
One assistant [matched the claims](reviewbench.md#match-issues-then-score)
with the setting and confirmation count hidden. We’ve used these
projects before. A single paired run on each PR can't predict the
result on another project.

## Repeat the check

Use [uv](https://docs.astral.sh/uv/) with Python 3.12 and binary wheels. The parser
packages are for this offline study only. They are optional and stay
out of Argus, its containers and normal CI. Run from the Argus checkout.

```sh
umask 077
work=$(mktemp -d)
study=benchmarks/reviewbench
uv venv --python 3.12 "$work/env"
uv pip install --python "$work/env/bin/python" --only-binary=:all: --no-deps \
  -r "$study/requirements-navigation.txt"
python3 -ISB "$study/study.py" "$work" prepare
"$work/env/bin/python" -IB "$study/navigation.py" "$work"
```

That checks the 16 development PRs. Our run included 53 files and 666 definitions. Reuse prepared mirrors if available.
To reproduce the full sample, prepare the five additional splits once.
Preparation downloads public data. Navigation uses no provider or GitHub
installation and sends no code.

```sh
for split in holdout context swe validation verified
do
  python3 -ISB "$study/study.py" "$work" --split "$split" prepare
done
"$work/env/bin/python" -IB "$study/navigation.py" "$work" \
  --split dev --split holdout --split context \
  --split swe --split validation --split verified
```

The [driver](../benchmarks/reviewbench/navigation.py) verifies each pair,
then reads regular Git blobs on the PR side of the diff. It never checks out
or executes a benchmark project. It skips duplicate blobs, files larger
than 300,000 bytes, unsupported languages, binary or invalid UTF-8 files,
and trees with parse errors. Files need at least one eligible name.
The source and offsets go through a pipe to an [Argus test](../internal/briefing/navigation_test.go).
The terminal shows aggregate counts only.

- Definitions and calls use selected syntax nodes with simple ASCII names
  between 2 and 96 bytes. The comparison checks how Argus classifies
  each exact offset. A call can still refer to an unrelated method.
  Comments, strings and other expressions can also fool the search.
- For each function, take the midpoint in bytes between the end of the
  name and the end of the declaration. Ask for the enclosing name at
  the start of that line. Skip very short spans, probes on the name's
  line and midpoints inside another labeled function.
- Each location counts once. Large files and common languages have a
  greater influence. The study checks the search heuristics directly.
  Live reviews also apply privacy screening, ranking and excerpt limits.
