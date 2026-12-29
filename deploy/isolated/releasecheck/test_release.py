"""Offline release fixtures. The builder gets a private PATH with a fake Docker
command. The installer uses an in-memory engine and never spawns a process.
"""
import hashlib
import io
import json
import os
from pathlib import Path
import shlex
import shutil
import subprocess
import sys
import tarfile
import tempfile
import types
import unittest

ISOLATED = Path(__file__).resolve().parents[1]
VERSION = "test-1"
ROLES = ("egress", "kernel", "fileonly")
OLD = {r: "sha256:" + c * 64 for r, c in zip(ROLES, "abc")}
NEW = {r: "sha256:" + c * 64 for r, c in zip(ROLES, "def")}
REFS = {"argus-" + r + ":release-" + VERSION: NEW[r] for r in ROLES}
PINS = "".join(f"ARGUS_{key}_IPV4=1.1.1.1\n" for key in ("GITHUB", "API", "OPENAI", "AUTH"))
EXTRA = "ARGUS_HEIMDALLM_IPV4=8.8.8.8\n"


def archive(path, refs, extra=None):
    files = {"manifest.json": [{"RepoTags": [tag]} for tag in refs],
             "index.json": {"manifests": [{"annotations": {"io.containerd.image.name": "docker.io/library/" + tag,
                                                               "org.opencontainers.image.ref.name": "release-" + VERSION}}
                                            for tag in refs]}}
    files.update(extra or {})
    with tarfile.open(path, "w") as tar:
        for name, value in files.items():
            data = json.dumps(value).encode()
            item = tarfile.TarInfo(name)
            item.size = len(data)
            tar.addfile(item, io.BytesIO(data))


def builder(args):
    if args[:2] == ["context", "inspect"]:
        print("unix:///synthetic")
    elif args[0] == "version" or args[:2] == ["image", "ls"]:
        return
    elif args[0] == "build":
        assert args[args.index("-t") + 1] in REFS and "linux/amd64" in args and "--load" in args
        assert ("--target" in args) != ("kernel" in args[args.index("-t") + 1])
    elif args[:2] == ["image", "inspect"]:
        print(REFS[args[-1]])
    elif args[:3] == ["image", "save", "--output"]:
        assert args[4:] == list(REFS)
        archive(args[3], REFS)
    else:
        raise AssertionError("unexpected builder operation")


def installer_module():
    code = (ISOLATED / "release-install.sh").read_text().split("<<'PY'\n")[1].rsplit("\nPY", 1)[0]
    compile(code, "release-install.sh", "exec")
    env = {}
    exec(code.split("\ntry:\n    main(")[0], env)
    env["subprocess"] = types.SimpleNamespace()  # No real subprocess fallback.
    return types.SimpleNamespace(**env)


class Engine:
    def __init__(self, module, home, extra, failure):
        self.module, self.home, self.failure = module, home, failure
        self.flags = ("--heimdallm",) if extra else ()
        self.tags = {module.LOCAL[r]: OLD[r] for r in ROLES}
        self.events, self.generation = [], 0
        self.activate()

    def activate(self):
        self.generation += 1
        self.ids = {name: format(self.generation * 16 + i, "064x") for i, name in enumerate(self.module.SERVICES)}
        self.live = {r: self.tags[self.module.LOCAL[r]] for r in ROLES}

    def error(self):
        raise self.module.Refuse("synthetic failure")

    def command(self, *a, settings=None):
        if a[:3] == ("docker", "image", "inspect"):
            ref = a[-1]
            entry = "/usr/local/bin/reviewer" if ref.startswith("argus-fileonly:") else "/argus-egress"
            label = " " + VERSION if "revision" in a[-2] else ""
            return f"{self.tags[ref]} linux amd64 65532:65532 [{entry}]{label}"
        if a[:3] == ("docker", "image", "ls"):
            return self.tags.get(a[-1], "")
        if a[:3] == ("docker", "image", "load"):
            self.events.append("load")
            self.tags.update(REFS)
            if self.failure == "mismatched_id":
                self.tags[next(iter(REFS))] = OLD["egress"]
        elif a[:3] == ("docker", "image", "tag"):
            assert a[-2] in self.tags.values()
            self.tags[a[-1]] = a[-2]
        elif a[:3] == ("docker", "container", "ls"):
            assert "label=com.docker.compose.project=argus-guarded" in a
            owner = "/different-home" if self.failure == "wrong_owner" else self.home
            return "\n".join(f"{cid} {role} {owner}" for role, cid in self.ids.items())
        elif a[:3] == ("docker", "container", "inspect"):
            role = next(k for k, v in self.ids.items() if v == a[-1])
            if a[-2] == "{{.State.Running}}":
                return "false" if self.failure == "partial_stop" else "true"
            running = "false" if self.live == NEW and self.failure == "exited" else "true"
            return self.live[self.module.SERVICES[role]] + " " + running
        elif a[:2] == ("docker", "compose"):
            assert a[-2:] == ("config", "--quiet") and bool(self.flags) == ("heimdallm.yml" in a)
            assert "ARGUS_OPENAI_IPV4" in settings
            if self.failure == "compose":
                self.error()
        elif a[:2] == ("docker", "run"):
            assert a[-2:] == (NEW["fileonly"], "check") and a[a.index("--network") + 1] == "none"
            assert "--mount" not in a and "-v" not in a and "--privileged" not in a
            self.events.append("worker")
            if self.failure == "worker":
                self.error()
            return "file-only isolation verified"
        elif a[:2] == ("bash", "./verify-fileonly.sh"):
            assert a[2:] == self.flags
            if self.failure == "profile":
                self.error()
            if self.live == NEW and self.failure == "replaced":
                self.ids["reviewer"] = "f" * 64
                self.error()
            if self.live == NEW and self.failure == "health":
                self.error()
            self.events.append("verified")
        elif a == ("bash", "./kernel.sh", "check"):
            assert self.live == OLD and self.tags[self.module.LOCAL["kernel"]] == NEW["kernel"]
            self.events.append("policy")
            if self.failure == "policy":
                self.error()
        elif a == ("bash", "./kernel.sh", "down"):
            assert "policy" in self.events and "worker" in self.events
            self.events.append("down")
            if self.failure == "partial_stop" and self.events.count("down") == 1:
                self.error()
            self.ids = {}
            self.live = {}
        elif a[:3] == ("bash", "./kernel.sh", "up-fileonly"):
            assert a[4:] == self.flags and not self.ids
            assert Path(a[3]).read_text() == PINS + (EXTRA if self.flags else "")
            self.events.append("up")
            if self.failure == "startup" and self.tags[self.module.LOCAL["fileonly"]] == NEW["fileonly"]:
                self.error()
            self.activate()
        else:
            raise AssertionError("unexpected installer operation")
        return ""


class TestRelease(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        cls.module = installer_module()
        cls.tmp = tempfile.TemporaryDirectory()
        cls.addClassCleanup(cls.tmp.cleanup)
        root = Path(cls.tmp.name)
        cls.output = root / "release"
        tools = root / "tools"
        tools.mkdir()
        for name in ("dirname", "realpath", "mkdir", "install", "sha256sum"):
            (tools / name).symlink_to(shutil.which(name))
        for name, command in (("docker", f"exec {shlex.quote(sys.executable)} -I -S -B "
                                        f"{shlex.quote(str(Path(__file__).resolve()))} --builder \"$@\""),
                              ("id", "echo 1000")):
            (tools / name).write_text("#!/bin/sh\n" + command + "\n")
            (tools / name).chmod(0o700)
        result = subprocess.run(["/bin/bash", str(ISOLATED / "release-build.sh"), VERSION, str(cls.output)],
                                env={"HOME": str(root), "PATH": str(tools)}, check=True, capture_output=True, text=True)
        cls.digest = result.stdout.splitlines()[-1].split()[0]

    def setUp(self):
        self.tmpdir = tempfile.TemporaryDirectory()
        self.addCleanup(self.tmpdir.cleanup)
        self.folder = Path(self.tmpdir.name) / "bundle"
        shutil.copytree(self.output, self.folder)
        self.home = self.folder.parent / "service"
        self.home.mkdir(mode=0o700)
        self.pinfile = self.folder.parent / "pins"
        self.marker = self.home / ".guarded-upgrade"

    def install(self, failure=None, extra=False):
        version, refs, images = self.module.bundle(self.folder, self.digest)
        self.pinfile.write_text(PINS + (EXTRA if extra else ""))
        self.pinfile.chmod(0o600)
        pins = self.module.destinations(self.pinfile, extra)
        process = self.module.Upgrade(self.folder, self.home, extra)
        process.env = {"DOCKER_HOST": "unix:///synthetic"}
        self.engine = Engine(self.module, self.home, extra, failure)
        process.run = self.engine.command
        process.install(version, refs, images, pins, self.pinfile)

    def test_explicit_bundle_and_both_profiles(self):
        self.assertEqual({p.name for p in self.folder.iterdir()}, set(self.module.FILES) | {"SHA256SUMS"})
        self.assertEqual(hashlib.sha256((self.folder / "SHA256SUMS").read_bytes()).hexdigest(), self.digest)
        for extra in (False, True):
            self.install(extra=extra)
            self.assertEqual(self.engine.live, NEW)
            self.assertEqual(self.engine.events[-3:], ["down", "up", "verified"])
            self.assertFalse(self.marker.exists())

    def test_damage_is_rejected(self):
        with self.assertRaises(self.module.Refuse):
            self.module.bundle(self.folder, "a" * 64)
        for name in self.module.FILES:
            path = self.folder / name
            original = path.read_bytes()
            path.write_bytes(original + b"corrupt")
            with self.assertRaises(self.module.Refuse):
                self.module.bundle(self.folder, self.digest)
            path.write_bytes(original)

    def test_unexpected_tags(self):
        for extra in ({"repositories": {"foreign": {"latest": "id"}}},
                      {"index.json": {"manifests": [{"annotations": {"io.containerd.image.name": "foreign:latest"}}]}},
                      {"manifest.json": [{"RepoTags": ["argus-fileonly:local"]}]}):
            path = self.folder / "test.tar"
            archive(path, REFS, extra)
            with self.assertRaises(self.module.Refuse):
                self.module.archive_tags(path, set(REFS))

    def test_pins_must_match_profile(self):
        for text in ("", PINS + EXTRA, PINS + PINS, PINS.replace("OPENAI", "CHATGPT"),
                     PINS.replace("1.1.1.1", "127.0.0.1"), PINS.replace("1.1.1.1", "0.0.0.0")):
            self.pinfile.write_text(text)
            self.pinfile.chmod(0o600)
            with self.assertRaises((self.module.Refuse, ValueError)):
                self.module.destinations(self.pinfile, False)

    def test_ambiguous_or_failed_preflight_preserves_running_service(self):
        for failure in ("wrong_owner", "profile", "mismatched_id", "worker", "compose", "policy"):
            with self.subTest(failure=failure), self.assertRaises(self.module.Refuse):
                self.install(failure)
            self.assertEqual(self.engine.live, OLD)
            self.assertNotIn("down", self.engine.events)
            self.assertFalse(self.marker.exists())
            for role in ROLES:
                self.assertEqual(self.engine.tags[self.module.LOCAL[role]], OLD[role])

    def test_rollback(self):
        for failure in ("partial_stop", "startup", "health", "exited"):
            with self.subTest(failure=failure), self.assertRaisesRegex(self.module.Refuse, "Previous release verified"):
                self.install(failure, extra=True)
            self.assertEqual(self.engine.live, OLD)
            self.assertEqual(self.engine.events[-2:], ["up", "verified"])
            self.assertFalse(self.marker.exists())

    def test_concurrent_replacement_requires_manual_recovery(self):
        with self.assertRaisesRegex(self.module.Refuse, "manual recovery"):
            self.install("replaced")
        self.assertEqual(self.engine.events.count("down"), 1)
        self.assertEqual(json.loads(self.marker.read_text())["before"], OLD)
        with self.assertRaisesRegex(self.module.Refuse, "unfinished upgrade"):
            self.install()
        self.assertEqual(self.engine.events, [])


if __name__ == "__main__":
    if sys.argv[1:2] == ["--builder"]:
        builder(sys.argv[2:])
    else:
        unittest.main()
