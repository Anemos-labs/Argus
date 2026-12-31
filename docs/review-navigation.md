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
