#!/usr/bin/env bash
# Authenticate this installer with the builder's manifest before executing it.
set -euo pipefail
umask 077
here=$(cd -- "$(dirname -- "$0")" && pwd -P)
exec python3 -I -S - "$here" "$@" <<'PY'
import hashlib
import ipaddress
import json
import os
from pathlib import Path
import re
import stat
import subprocess
import sys
import tarfile
import tempfile

FILES = ("images.tar", "images.txt", "release-install.sh", "common.sh", "kernel.sh",
         "verify-fileonly.sh", "live.yml", "fileonly.yml", "heimdallm.yml", "managed.yml", "kernel.yml")
ROLES = ("egress", "kernel", "fileonly")
SERVICES = {"broker": "egress", "bridge": "egress", "reviewer": "fileonly"}
LOCAL = {r: "argus-" + r + ":local" for r in ROLES}
PROXIES = ("HTTPS_PROXY", "HTTP_PROXY", "NO_PROXY", "FTP_PROXY", "ALL_PROXY")
PROFILES = {(): ("default", "default"),
            ("--heimdallm",): ("heimdallm", "heimdallm"),
            ("--managed",): ("managed", "managed"),
            ("--enable-managed",): ("default", "managed")}


class Refuse(Exception):
    pass


def require(ok, reason):
    if not ok:
        raise Refuse(reason)


def flags(profile):
    return () if profile == "default" else ("--" + profile,)


def regular(path, maximum=None):
    info = path.lstat()
    require(stat.S_ISREG(info.st_mode) and info.st_nlink == 1 and not info.st_mode & 0o022
            and (maximum is None or info.st_size <= maximum), "unsafe or oversized input file")
    return path


def digest(path):
    result = hashlib.sha256()
    with regular(path).open("rb") as f:
        for block in iter(lambda: f.read(1024 * 1024), b""):
            result.update(block)
    return result.hexdigest()


def bundle(folder, expected):
    manifest = regular(folder / "SHA256SUMS", 4096)
    require(re.fullmatch("[0-9a-f]{64}", expected) and digest(manifest) == expected,
            "release manifest does not match the trusted digest")
    rows = manifest.read_text("ascii").splitlines()
    require(len(rows) == len(FILES), "unexpected release manifest")
    for filename, row in zip(FILES, rows):
        require(row == digest(folder / filename) + "  " + filename, "release checksum mismatch for " + filename)
    images, refs, versions = {}, {}, set()
    for row in regular(folder / "images.txt", 1024).read_text("ascii").splitlines():
        match = re.fullmatch(r"argus-(egress|kernel|fileonly):release-([a-z0-9][a-z0-9._-]{0,63}) (sha256:[0-9a-f]{64})", row)
        require(match and match[1] not in refs, "invalid release image record")
        role, version, image = match.groups()
        refs[role] = row.split(" ")[0]
        images[role] = image
        versions.add(version)
    require(len(refs) == len(ROLES) and len(versions) == 1 and len(set(images.values())) == 3,
            "expected three distinct images for one release")
    archive_tags(folder / "images.tar", set(refs.values()))
    return versions.pop(), refs, images


def archive_tags(path, allowed):
    # No extraction. Prevent docker load from moving live or unrelated tags.
    def canonical(name):
        prefix = "docker.io/library/"
        return name[len(prefix):] if name.startswith(prefix) else name

    with tarfile.open(path, "r:") as archive:
        records = {}
        for item in archive:
            if item.name not in ("manifest.json", "repositories", "index.json"):
                continue
            require(item.name not in records and item.isfile() and item.size <= 1024 * 1024,
                    "invalid image archive metadata")
            records[item.name] = json.load(archive.extractfile(item))
    manifest = records.get("manifest.json", [])
    tags = [canonical(tag) for entry in manifest for tag in entry["RepoTags"]]
    require(len(manifest) == len(tags) == len(allowed) and set(tags) == allowed,
            "archive must contain only the three release tags")
    for repo, names in records.get("repositories", {}).items():
        for name in names:
            require(canonical(repo + ":" + name) in allowed, "unexpected legacy image tag")
    for entry in records.get("index.json", {}).get("manifests", []):
        annotations = entry.get("annotations", {})
        full = canonical(annotations.get("io.containerd.image.name", ""))
        ref = canonical(annotations.get("org.opencontainers.image.ref.name", ""))
        require((not full or full in allowed) and
                (not ref or ref in allowed or (full and ref == full.split(":")[-1])),
                "unexpected OCI image tag")


def destinations(path, extra):
    expected = {"ARGUS_" + key + "_IPV4" for key in ("GITHUB", "API", "OPENAI", "AUTH")}
    if extra:
        expected.add("ARGUS_HEIMDALLM_IPV4")
    # Also exclude special-use prefixes that some Python versions classify as global.
    special = tuple(map(ipaddress.ip_network, ("192.0.0.0/24", "192.31.196.0/24", "192.52.193.0/24",
                                               "192.88.99.0/24", "192.175.48.0/24", "224.0.0.0/3")))
    pins = {}
    for line in regular(path, 4096).read_text("ascii").splitlines():
        key, _, raw = line.partition("=")
        require(key in expected and key not in pins and len(raw.split(",")) <= 16, "invalid pin set for profile")
        for item in raw.split(","):
            addr = ipaddress.IPv4Address(item)
            require(str(addr) == item and addr.is_global and not any(addr in block for block in special),
                    "expected canonical public IPv4 pins")
        pins[key] = raw
    require(pins.keys() == expected, "missing destination pins")
    return pins


class Upgrade:
    def __init__(self, folder, home, options):
        self.folder, self.home = folder, home
        require(options in PROFILES, "unsupported profile change")
        self.previous, self.target = PROFILES[options]
        self.marker = home / ".guarded-upgrade"
        self.env = {k: os.environ[k] for k in ("PATH", "HOME", "DOCKER_HOST", "DOCKER_CONTEXT") if k in os.environ}
        self.env["ARGUS_HOME"] = str(home)
        self.uid, self.gid = str(os.getuid()), str(os.getgid())

    def run(self, *args, settings=None):
        env = self.env.copy()
        env.update(settings or {})
        proc = subprocess.run(args, cwd=self.folder, env=env, stdin=subprocess.DEVNULL,
                              stdout=subprocess.PIPE, stderr=subprocess.DEVNULL, text=True)
        command = args[:3] if args[0] == "bash" else args[:2]
        require(proc.returncode == 0, "failed " + " ".join(command))
        return proc.stdout.strip()

    def local(self):
        endpoint = self.env.get("DOCKER_HOST")
        if not endpoint or self.env.get("DOCKER_CONTEXT"):
            endpoint = self.run("docker", "context", "inspect", "--format", "{{.Endpoints.docker.Host}}")
        require(endpoint.startswith("unix:///"), "use only a local Docker Engine")
        self.env.pop("DOCKER_CONTEXT", None)
        self.env["DOCKER_HOST"] = endpoint

    def image(self, role, ref, version=None):
        query = "{{.Id}} {{.Os}} {{.Architecture}} {{.Config.User}} {{.Config.Entrypoint}}"
        entry = "/usr/local/bin/reviewer" if role == "fileonly" else "/argus-egress"
        expected = f"linux amd64 65532:65532 [{entry}]"
        if version and role == "fileonly":
            query += ' {{index .Config.Labels "org.opencontainers.image.revision"}}'
            expected += " " + version
        row = self.run("docker", "image", "inspect", "--format", query, ref)
        image, _, info = row.partition(" ")
        require(re.fullmatch("sha256:[0-9a-f]{64}", image) and info == expected, "unexpected " + role + " image")
        return image

    def tags(self):
        return {role: self.image(role, LOCAL[role]) for role in ROLES}

    def reserve(self, role, ref, image):
        if self.run("docker", "image", "ls", "--no-trunc", "--quiet", ref):
            require(self.image(role, ref) == image, "refusing to replace an unrelated image tag")

    def select(self, images):
        for role in ROLES:
            self.run("docker", "image", "tag", images[role], LOCAL[role])
        require(self.tags() == images, "active image tags do not match the requested release")

    def stack(self):
        # Read only project labels first. Never inspect or stop a foreign home.
        rows = self.run("docker", "container", "ls", "--all", "--no-trunc", "--filter",
                        "label=com.docker.compose.project=argus-guarded", "--format",
                        '{{.ID}} {{.Label "com.docker.compose.service"}} {{.Label "io.anemos.argus.home"}}')
        result = {}
        for line in rows.splitlines():
            parts = line.split(" ")
            require(len(parts) == 3 and parts[2] == str(self.home) and parts[1] in SERVICES and
                    parts[1] not in result and re.fullmatch("[0-9a-f]{64}", parts[0]),
                    "ambiguous guarded project or service owner")
            result[parts[1]] = parts[0]
        return result

    def deployment(self, images, require_running=True):
        ids = self.stack()
        require(ids.keys() == SERVICES.keys() and len(set(ids.values())) == 3, "expected a complete guarded stack")
        for role, cid in ids.items():
            actual = self.run("docker", "container", "inspect", "--format", "{{.Image}} {{.State.Running}}", cid)
            image, _, running = actual.partition(" ")
            require(image == images[SERVICES[role]] and (running == "true" or (not require_running and running == "false")),
                    "running image or state does not match its tag")
        return ids

    def verify(self, ids, images, profile):
        self.run("bash", "./verify-fileonly.sh", *flags(profile))
        require(self.deployment(images) == ids and self.tags() == images, "deployment changed during verification")

    def compose_config(self, profile, pins):
        args = ["docker", "compose", "--env-file", "/dev/null", "-p", "argus-guarded", "-f", "live.yml", "-f", "fileonly.yml"]
        if profile != "default":
            args += ["-f", profile + ".yml"]
        settings = dict(pins, ARGUS_UID=self.uid, ARGUS_GID=self.gid, ARGUS_GUARD_PROVIDER="heimdallm" if profile != "default" else "default",
                        ARGUS_GUARD_PARENT="1:1", ARGUS_GUARD_ID="0" * 32, ARGUS_SANDBOX_IMAGE="unused-file-only",
                        ARGUS_EGRESS_NETWORK="unused-guarded-network")
        self.run(*args, "-f", "kernel.yml", "config", "--quiet", settings=settings)

    def preflight(self, version, refs, images, pins, previous_pins):
        if self.target == "managed":
            providers = self.home / "providers"
            try:
                providers.mkdir(mode=0o700)
            except FileExistsError:
                pass
            info = providers.lstat()
            require(info.st_uid == os.getuid() and info.st_mode == stat.S_IFDIR | 0o700,
                    "expected a private service-owned providers directory")
        if self.previous != self.target:
            self.compose_config(self.previous, previous_pins)
        self.compose_config(self.target, pins)
        for role in ROLES:
            self.reserve(role, refs[role], images[role])
        self.run("docker", "image", "load", "--input", "images.tar")
        for role in ROLES:
            require(self.image(role, refs[role], version) == images[role], "loaded image ID mismatch")
        empty = [item for key in PROXIES for item in ("-e", key + "=", "-e", key.lower() + "=")]
        status = self.run("docker", "run", "--rm", "--pull", "never", "--network", "none", "--ipc", "none",
                          "--user", self.uid + ":" + self.gid, "--cap-drop", "ALL", "--read-only",
                          "--security-opt", "no-new-privileges=true", "--memory", "512m", "--memory-swap", "512m",
                          "--cpus", "1", "--pids-limit", "96", "--ulimit", "core=0:0",
                          "--tmpfs", "/tmp:rw,noexec,nosuid,nodev,size=256m,mode=1777", *empty,
                          "--entrypoint", "/usr/local/bin/argus-fileonly", images["fileonly"], "check")
        require(status == "file-only isolation verified", "candidate worker failed isolation check")

    def restore(self, before, candidate, old, known, pinfile, stopping):
        tags = self.tags()
        require(all(tags[r] in (before[r], candidate[r]) for r in ROLES), "an image tag changed outside the upgrade")
        active = self.stack()
        require(active == old or (stopping and active.items() <= known.items()),
                "refusing to stop unrecognized containers during rollback")
        restart = active != old
        if stopping and not restart:
            # Compose can stop the original processes before failing to remove them.
            restart = any(self.run("docker", "container", "inspect", "--format", "{{.State.Running}}", cid) != "true"
                          for cid in active.values())
        if active and restart:
            self.run("bash", "./kernel.sh", "down")
            require(not self.stack(), "could not stop the failed release")
        self.select(before)
        if restart:
            self.run("bash", "./kernel.sh", "up-fileonly", str(pinfile), *flags(self.previous))
            old = self.deployment(before)
        self.verify(old, before, self.previous)

    def install(self, version, refs, images, pinpath):
        # Snapshot the reviewed addresses once. The four-host rollback must
        # never inherit the additional destination of a managed transition.
        pins = destinations(pinpath, self.target != "default")
        previous_pins = pins.copy()
        if self.previous == "default":
            previous_pins.pop("ARGUS_HEIMDALLM_IPV4", None)
        with tempfile.TemporaryDirectory(prefix="argus-release-", dir="/tmp") as tmp:
            pinfile, rollback = Path(tmp) / "pins", Path(tmp) / "rollback"
            for path, addresses in ((pinfile, pins), (rollback, previous_pins)):
                with path.open("x", encoding="ascii") as output:
                    output.writelines(k + "=" + v + "\n" for k, v in addresses.items())
            self.apply(version, refs, images, pins, previous_pins, pinfile, rollback)

    def apply(self, version, refs, images, pins, previous_pins, pinfile, rollback):
        require(not os.path.lexists(self.marker), "unfinished upgrade requires operator recovery")
        self.local()
        before = self.tags()
        old = self.deployment(before)
        self.verify(old, before, self.previous)
        self.preflight(version, refs, images, pins, previous_pins)
        self.verify(old, before, self.previous)
        for role, image in before.items():
            ref = "argus-" + role + ":rollback-" + image.split(":")[1]
            self.reserve(role, ref, image)
            self.run("docker", "image", "tag", image, ref)
            require(self.image(role, ref) == image, "could not preserve previous images")
        # O_EXCL also prevents a second installer from switching tags. The marker
        # is outside all container mounts. Keep it on interruption or ambiguity.
        with self.marker.open("x", encoding="ascii") as f:
            json.dump({"before": before, "candidate": images, "heimdallm": self.previous != "default",
                       "before_profile": self.previous, "candidate_profile": self.target}, f, sort_keys=True)
            f.flush()
            os.fsync(f.fileno())
            marker_stat = os.fstat(f.fileno())
        known, stopping = old, False
        failed = None
        try:
            require(self.tags() == before and self.deployment(before) == old, "preflight snapshot changed")
            self.select(images)
            # kernel.sh check uses the candidate tags in disposable namespaces.
            # The original services remain running on their old image IDs.
            self.run("bash", "./kernel.sh", "check", *flags(self.target))
            require(self.tags() == images and self.deployment(before) == old, "deployment changed during preflight")
            print("Verified release, live service, worker and namespace policy. Restarting Argus.", flush=True)
            stopping = True
            self.run("bash", "./kernel.sh", "down")
            require(not self.stack(), "guarded project is still in use")
            self.run("bash", "./kernel.sh", "up-fileonly", str(pinfile), *flags(self.target))
            # Capture image ownership before asking for health. A reviewer
            # that exits immediately after startup still belongs to this run.
            known = self.deployment(images, require_running=False)
            self.verify(known, images, self.target)
        except (OSError, Refuse) as error:
            failed = error
            try:
                self.restore(before, images, old, known, rollback, stopping)
            except (OSError, Refuse):
                raise Refuse("automatic recovery could not be verified. Keep .guarded-upgrade for manual recovery")
        require(os.path.samestat(marker_stat, self.marker.lstat()), "upgrade marker replaced")
        self.marker.unlink()
        if failed is not None:
            reason = str(failed) if isinstance(failed, Refuse) else "host I/O error"
            raise Refuse(reason + ". Previous release verified and running")
        print("Verified Argus file-only release " + version + ".")


def main(args):
    options = tuple(args[3:])
    require(len(args) >= 3 and options in PROFILES,
            "usage: release-install.sh MANIFEST_SHA256 PINS [--heimdallm | --managed | --enable-managed]")
    folder, pinpath = Path(args[0]), Path(args[2])
    home = Path(os.environ.get("ARGUS_HOME", str(Path.home() / ".local/share/argus")))
    require(os.getuid() and os.getgid() and re.fullmatch(r"/[a-zA-Z0-9_./-]{1,89}", str(home)),
            "use the non-root service account with the original ARGUS_HOME")
    for directory in (folder, home):
        info = directory.lstat()
        require(directory.resolve() == directory and info.st_uid == os.getuid() and info.st_mode == stat.S_IFDIR | 0o700,
                "expected private canonical release and service directories")
    require(pinpath.resolve() == pinpath and all(home != p and home not in p.parents for p in (folder, pinpath))
            and folder not in pinpath.parents and folder not in home.parents,
            "keep the release, service data and absolute pin path separate")
    version, refs, images = bundle(folder, args[1])
    Upgrade(folder, home, options).install(version, refs, images, pinpath)


try:
    main(sys.argv[1:])
except Refuse as error:
    sys.exit("Argus: " + str(error))
except (OSError, ValueError, TypeError, AttributeError, KeyError, tarfile.TarError):
    sys.exit("Argus: unreadable or malformed release, pins or host metadata")
PY
