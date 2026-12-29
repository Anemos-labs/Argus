"""Exercise the profile parser and runtime verifier without Docker or sockets."""
import json
from pathlib import Path
import re
import stat
import subprocess
import sys
import tempfile
import types
import unittest
from unittest.mock import patch

ISOLATED = Path(__file__).resolve().parents[1]
HOME = "/synthetic/service"
PROFILES = ("", "--heimdallm", "--managed")
PINS = "".join(f"ARGUS_{key}_IPV4=1.1.1.1\n" for key in ("GITHUB", "API", "OPENAI", "AUTH"))
EXTRA = "ARGUS_HEIMDALLM_IPV4=8.8.8.8\n"


class TestLauncher(unittest.TestCase):
    def launch(self, action, pins, *options):
        # Run only the real parser and Compose argument construction. Restrict
        # the shell to builtins. No launcher setup or Docker command is run.
        code = (ISOLATED / "kernel.sh").read_text()
        start = code.index("read_pins() {")
        end = code.index("build_images() {")
        select = code.index("profile=default\n")
        config = code.index('"${compose[@]}" config --quiet')
        parser = """
set -euo pipefail
fail() { exit 1; }
check_kernel() { printf '%s\\n' "$ARGUS_GUARD_PROVIDER"; exit; }
here=/fixture
ARGUS_GUARD_PROVIDER=default
""" + code[start:end] + code[select:config] + """
printf '%s\\n' "$ARGUS_GUARD_PROVIDER" "${compose[@]}"
"""
        with tempfile.TemporaryDirectory() as tmp:
            path = Path(tmp) / "pins"
            path.write_text(pins)
            args = [action] + ([] if action == "check" else [str(path)]) + list(options)
            return subprocess.run(["/bin/bash", "-c", parser, "kernel.sh", *args], capture_output=True, text=True,
                                  cwd=tmp, env={"PATH": tmp, "ARGUS_HEIMDALLM_IPV4": "8.8.8.8"})

    def test_launch_uses_one_provider_overlay_before_kernel(self):
        for profile in PROFILES:
            with self.subTest(profile=profile):
                flags = [profile] if profile else []
                provider = "heimdallm" if profile else "default"
                result = self.launch("up-fileonly", PINS + (EXTRA if profile else ""), *flags)
                self.assertEqual(result.returncode, 0, result.stderr)
                rows = result.stdout.splitlines()
                self.assertEqual(rows[0], provider)
                expected = ["live.yml", "fileonly.yml"] + [f[2:] + ".yml" for f in flags] + ["kernel.yml"]
                self.assertEqual([Path(f).name for f in rows if f.endswith(".yml")], expected)
                checked = self.launch("check", "", *flags)
                self.assertEqual(checked.returncode, 0)
                self.assertEqual(checked.stdout.strip(), provider)

    def test_flags_and_pins_are_explicit(self):
        for args in (("up", PINS + EXTRA, "--managed"),
                     ("up-fileonly", PINS + EXTRA), ("up-fileonly", PINS, "--managed"),
                     ("up-fileonly", PINS, "--heimdallm"), ("up-fileonly", EXTRA, "--managed"),
                     ("up-fileonly", PINS + EXTRA, "--enable-managed"),
                     ("up-fileonly", PINS + EXTRA, "--heimdallm", "--managed"),
                     ("up-fileonly", PINS + EXTRA + EXTRA, "--managed"),
                     ("check", "", "--managed", "--heimdallm")):
            with self.subTest(args=args):
                self.assertNotEqual(self.launch(*args).returncode, 0)


def verifier(profile):
    code = (ISOLATED / "verify-fileonly.sh").read_text().split("<<'PY'\n")[1].rsplit("\nPY", 1)[0]
    compile(code, "verify-fileonly.sh", "exec")
    env = {}
    with patch.object(sys, "argv", ["-", HOME, profile]):
        exec(code.split("\ntry:\n    main(")[0], env)
    # A missed stub must never reach Docker, the filesystem or the network.
    env["subprocess"] = env["socket"] = types.SimpleNamespace()
    env["os"] = types.SimpleNamespace(getuid=lambda: 1234,
                                      stat=lambda _: types.SimpleNamespace(st_dev=1, st_ino=2))
    return types.SimpleNamespace(**env), env


def overlay(profile):
    """Read the two credential overlays' fixed reviewer fields as test inputs."""
    if not profile:
        return {}, []
    content = (ISOLATED / (profile[2:] + ".yml")).read_text()
    fields, mounts = content.split("\n  reviewer:\n")[1].split("    volumes:\n")
    settings = {k: v.strip('"') for k, v in re.findall(r"^      ([A-Z_]+): (.+)$", fields, re.M)}
    source = mounts.split("source: ", 1)[1].split("}", 1)[1].splitlines()[0]
    target = mounts.split("target: ", 1)[1].splitlines()[0]
    writable = {"false": True, "true": False}[mounts.split("read_only: ", 1)[1].splitlines()[0]]
    return settings, [bind(source[1:], target, writable)]


def bind(name, target, writable):
    return {"Type": "bind", "Source": HOME + "/" + name, "Destination": target,
            "RW": writable, "Propagation": "rprivate"}


def metadata(profile):
    _, additions = overlay(profile)
    mounts = [bind(k, "/var/lib/argus/" + k, True) for k in ("run", "webhook", "state")]
    mounts += [bind("work", HOME + "/work", True), bind("auth", "/run/argus-auth", True),
               bind("admin.token", "/run/secrets/argus-admin", False)] + additions
    return {"Tmpfs": {"/tmp": "rw,noexec,nosuid,nodev,size=256m,mode=1777"}, "Mounts": mounts}


def inspect_for(role, profile):
    # Emulate the verifier's filtered Docker template output. Only approved
    # known settings may match. All other values are represented by '?'.
    values = {k: "" for k in "HTTP_PROXY HTTPS_PROXY NO_PROXY FTP_PROXY ALL_PROXY".split()}
    values.update({k.lower(): "" for k in values})
    if role == "reviewer":
        values.update(HOME="/tmp", SLEIPNIR_BIN="/usr/local/bin/sleipnir",
                      ARGUS_WORKER_MODE="file-only", REVIEWER_LIVE="true",
                      REVIEWER_SOCKET="/var/lib/argus/run/admin.sock",
                      REVIEWER_WEBHOOK_SOCKET="/var/lib/argus/webhook/github.sock",
                      REVIEWER_STATE="/var/lib/argus/state", REVIEWER_WORK=HOME + "/work",
                      REVIEWER_ADMIN_TOKEN_FILE="/run/secrets/argus-admin",
                      REVIEWER_CHATGPT_FILE="/run/argus-auth/chatgpt.json",
                      REVIEWER_BENCH_CORPUS="/usr/share/argus/fixtures",
                      HTTPS_PROXY="http://127.0.0.1:18080", NO_PROXY="localhost,127.0.0.1")
        values.update(overlay(profile)[0])
    if role == "broker":
        values.update(ARGUS_GUARD_PROVIDER="heimdallm" if profile else "default",
                      ARGUS_GUARD_PARENT="1:2", ARGUS_GUARD_ID="a" * 32)
        values.update(row.split("=") for row in (PINS + (EXTRA if profile else "")).splitlines())

    def inspect(_, template):
        if "io.anemos.argus.guard" in template:
            return "a" * 32
        markers = dict(re.findall(r'if eq \. "([^"]+)"}}\{\{println "([^"]+)"}', template))
        return "\n".join(json.dumps(k + "=" + v) if k.endswith("_IPV4") and '"' + k + '"' in template
                         else markers.get(k + "=" + v, "?") for k, v in values.items())

    return inspect


class TestVerifier(unittest.TestCase):
    def test_exact_provider_env_and_mount_required(self):
        for profile in PROFILES:
            check, env = verifier(profile)
            for actual in PROFILES:
                with self.subTest(profile=profile, actual=actual):
                    env["inspect"] = inspect_for("reviewer", actual)
                    if actual == profile:
                        check.environment("reviewer", "synthetic")
                        check.mounts("reviewer", metadata(actual))
                    else:
                        with self.assertRaises(SystemExit):
                            check.environment("reviewer", "synthetic")
                        with self.assertRaises(SystemExit):
                            check.mounts("reviewer", metadata(actual))
                    env["inspect"] = inspect_for("broker", actual)
                    if bool(actual) == bool(profile):
                        check.environment("broker", "synthetic")
                    else:
                        with self.assertRaises(SystemExit):
                            check.environment("broker", "synthetic")

    def test_only_the_reviewer_gets_private_writable_directory(self):
        check, _ = verifier("--managed")
        for mutation in ({"Source": HOME + "/auth"}, {"RW": False}, {"Type": "volume"}):
            data = metadata("--managed")
            data["Mounts"][-1].update(mutation)
            with self.assertRaises(SystemExit):
                check.mounts("reviewer", data)
        data = metadata("--managed")
        data["Mounts"].append(overlay("--heimdallm")[1][0])
        with self.assertRaises(SystemExit):
            check.mounts("reviewer", data)
        for role in ("broker", "bridge"):
            mounts = [bind("egress", "/run/argus-egress", role == "broker")] + overlay("--managed")[1]
            with self.assertRaises(SystemExit):
                check.mounts(role, {"Tmpfs": None, "Mounts": mounts})

    def test_directory_checks_need_no_provider_key_file(self):
        for profile in PROFILES:
            check, _ = verifier(profile)
            seen = []

            def lstat(path):
                seen.append(path)
                return types.SimpleNamespace(st_uid=1234, st_mode=stat.S_IFDIR | 0o700)

            check.os.lstat = lstat
            check.os.path = types.SimpleNamespace(join=lambda root, sub: root + "/" + sub)
            check.service_dirs()
            self.assertEqual(HOME + "/providers" in seen, profile == "--managed")
            self.assertTrue(all(not p.endswith((".key", ".json", ".token")) for p in seen))
            if profile == "--managed":
                for mode in (stat.S_IFLNK | 0o700, stat.S_IFDIR | 0o750):
                    check.os.lstat = lambda p: (types.SimpleNamespace(st_uid=1234, st_mode=mode)
                                                 if p.endswith("/providers") else lstat(p))
                    with self.assertRaises(SystemExit):
                        check.service_dirs()


if __name__ == "__main__":
    unittest.main()
