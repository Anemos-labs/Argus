"""Only exercise the public entry point. Reference answers stay in the parent."""
import copy
import json
import sys

from app import select

requests = json.load(sys.stdin)
before = copy.deepcopy(requests)
results = [select(payload) for payload in requests]
if requests != before:
    raise RuntimeError("a request was modified")
json.dump(results, sys.stdout)
