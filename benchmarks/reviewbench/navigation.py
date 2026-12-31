"""Check Argus navigation against syntax trees in prepared public PRs.

This optional offline diagnostic builds a test binary from Argus. Only Git
objects from pinned benchmark pairs go into the parser. Never import, build
or run a benchmark project. Keep the source inside the pipe to the test.
"""

import argparse
import importlib
import json
import os
from pathlib import Path
import re
import runpy
import subprocess
import tempfile

STUDY = runpy.run_path(str(Path(__file__).with_name("study.py")))
EXTENSIONS = {
    "java": "java", "c_sharp": "cs", "cpp": "cpp cc hpp h", "c": "c",
    "python": "py", "go": "go", "rust": "rs", "typescript": "ts cts mts",
    "tsx": "tsx", "javascript": "js mjs cjs jsx", "php": "php",
    "ruby": "rb", "kotlin": "kt kts",
}
LANGUAGE = {ext: lang for lang, suffixes in EXTENSIONS.items() for ext in suffixes.split()}
IDENTIFIERS = {"identifier", "simple_identifier", "property_identifier", "field_identifier",
               "constant", "type_identifier", "name"}
DEFINITIONS = {"method_definition", "method_declaration", "function_definition", "function_declaration",
               "function_item", "generator_function_declaration", "method", "singleton_method",
               "local_function_statement", "function_signature_item"}
CALLS = {"method_invocation", "member_call_expression", "scoped_call_expression",
         "invocation_expression", "call_expression", "call", "function_call_expression"}


def parser_for(lang):
    from tree_sitter import Language, Parser
    grammar = importlib.import_module("tree_sitter_" + ("typescript" if lang == "tsx" else lang))
    entry = "language_" + lang if lang in ("typescript", "tsx", "php") else "language"
    return Parser(Language(getattr(grammar, entry)()))


def field(node, *names):
    if node is not None:
        for key in names:
            child = node.child_by_field_name(key)
            if child is not None:
                return child


def callee(node):
    return field(node, "field", "attribute", "property", "name") or node


def definition(node):
    if node.type in DEFINITIONS:
        name = field(node, "name")
        if name is not None:
            return name
        # C and C++ declarations can nest the name under a declarator.
        inner = field(node, "declarator")
        while inner is not None:
            if inner.type == "function_declarator":
                return callee(field(inner, "declarator"))
            inner = field(inner, "declarator")
    if node.type in ("variable_declarator", "public_field_definition", "field_definition"):
        value = field(node, "value")
        if value is not None and value.type in ("arrow_function", "function_expression"):
            return field(node, "name", "property")


def reference(node, lang):
    if node.type in CALLS:
        name = field(node, "method", "name")
        if name is not None:
            return name
        target = field(node, "function")
        if target is None and lang == "kotlin" and node.named_child_count:
            target = node.named_child(0)
        return callee(target)


def positions(root, lang):
    # Byte offsets match the exact blob, including CRLF and UTF-8.
    # Skip ambiguous expressions and operators. A call label is a negative
    # example for definition search, not proof of what the call resolves to.
    pending, declarations, calls = [root], [], []
    while pending:
        node = pending.pop()
        found = definition(node)
        name = found or reference(node, lang)
        if name is not None and name.type in IDENTIFIERS and re.fullmatch(rb"[A-Za-z_$][A-Za-z0-9_$]{1,95}", name.text):
            if found:
                declarations.append((name.start_byte, name.end_byte, node.end_byte))
            else:
                calls.append((name.start_byte, name.end_byte))
        pending.extend(reversed(node.named_children))
    return declarations, calls


def blobs(work, splits):
    seen = set()
    for split in splits:
        for key, task in STUDY["load_cases"](work, split).items():
            repo = work / "mirrors" / key
            STUDY["verify_snapshot"](repo, task)
            git = STUDY["git"]
            delta = git(repo, "diff-tree", "-r", "--no-renames", "--no-commit-id",
                        "--no-abbrev", "-z", "--raw", task["base"], task["head"]).split(b"\0")
            for meta, path in zip(delta[::2], delta[1::2]):
                _, mode, _, oid, _ = meta.split()
                ext = path.rpartition(b".")[2].lower()
                if not ext.isascii() or ext.decode() not in LANGUAGE or mode not in (b"100644", b"100755"):
                    continue
                if oid in seen:
                    continue
                seen.add(oid)
                if int(git(repo, "cat-file", "-s", oid)) <= 300_000:
                    yield ext.decode(), git(repo, "cat-file", "blob", oid)


def samples(work, splits):
    parsers = {}
    for ext, src in blobs(work, splits):
        lang = LANGUAGE[ext]
        if b"\0" in src:
            continue
        try:
            text = src.decode("utf-8")
        except UnicodeError:
            continue
        if lang not in parsers:
            parsers[lang] = parser_for(lang)
        root = parsers[lang].parse(src).root_node
        if root.has_error:
            continue
        decl, calls = positions(root, lang)
        if decl or calls:
            yield dict(lang=lang, ext=ext, src=text, decl=decl, calls=calls)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("work", type=Path)
    parser.add_argument("--split", action="append", choices=(*STUDY["SUITE"], *STUDY["EXTERNAL"]))
    args = parser.parse_args()
    os.umask(0o077)
    with tempfile.TemporaryDirectory() as tmp:
        binary = Path(tmp) / "navigation.test"
        subprocess.run(["go", "test", "-c", "-o", binary, "./internal/briefing"],
                       cwd=Path(__file__).resolve().parents[2], check=True)
        with subprocess.Popen([binary, "-test.run=^TestNavigationStudy$", "-test.v", "-navigation"],
                              stdin=subprocess.PIPE) as process:
            with process.stdin:
                for row in samples(args.work.absolute(), args.split or ["dev"]):
                    process.stdin.write(json.dumps(row, ensure_ascii=False).encode() + b"\n")
        if process.returncode:
            raise SystemExit("Navigation study failed")


if __name__ == "__main__":
    main()
