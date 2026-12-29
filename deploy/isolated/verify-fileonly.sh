#!/usr/bin/env bash
# Verify the running kernel.sh up-fileonly stack without provider requests.
set -euo pipefail
# shellcheck source=deploy/isolated/common.sh
source "$(dirname -- "$0")/common.sh"
[[ $# == 0 || ( $# == 1 && ( "$1" == --heimdallm || "$1" == --managed ) ) ]] ||
    fail 'usage: verify-fileonly.sh [--heimdallm | --managed]'
[[ "$(uname -s)" == Linux ]] || fail 'use the Linux Docker host'
command -v python3 >/dev/null || fail 'Python 3 is required'
local_docker
# Do not race a launcher or read anything in the service directory.
exec 9< "$ARGUS_HOME"
flock -sn 9 || fail 'a deployment is in progress'
python3 -I -S - "$ARGUS_HOME" "${1:-}" <<'PY'
import http.client
import ipaddress
import json
import os
import re
import socket
import stat
import struct
import subprocess
import sys

home = sys.argv[1]
managed = sys.argv[2] == "--managed"
extra = managed or sys.argv[2] == "--heimdallm"
identity = f"{os.getuid()}:{os.getgid()}"
project = "argus-guarded"
roles = {"broker", "bridge", "reviewer"}


def require(ok, reason):
    if not ok:
        sys.exit("Argus: " + reason)


def docker(*args):
    # Keep Docker errors, helper output and unexpected metadata out of logs.
    return subprocess.run(["docker", *args], stdin=subprocess.DEVNULL, stdout=subprocess.PIPE,
                          stderr=subprocess.DEVNULL, check=True, timeout=25, text=True).stdout.rstrip("\n")


def containers():
    rows = docker("container", "ls", "--all", "--no-trunc",
                  "--filter", "label=com.docker.compose.project=" + project,
                  "--filter", "label=io.anemos.argus.home=" + home,
                  "--format", '{{.ID}} {{.Label "com.docker.compose.project"}} '
                  '{{.Label "io.anemos.argus.home"}} {{.Label "com.docker.compose.service"}}')
    result = {}
    for row in rows.splitlines():
        parts = row.split(" ")
        require(len(parts) == 4 and parts[1:3] == [project, home] and
                re.fullmatch("[0-9a-f]{64}", parts[0]) and parts[3] in roles and parts[3] not in result,
                "unexpected or duplicate guarded service")
        result[parts[3]] = parts[0]
    require(result.keys() == roles and len(set(result.values())) == 3, "expected one guarded stack for ARGUS_HOME")
    return result


def inspect(cid, template):
    return docker("container", "inspect", "--format", template, cid)


def fields(cid, names):
    # Request individual fields. Never request .Config, .State or health logs.
    names = names.split()
    # Docker omits some empty fields such as HostConfig.Tmpfs. Map indexing
    # returns JSON null for these, while a dotted lookup can abort the query.
    query = []
    for name in names:
        parent, _, field = name.rpartition(".")
        query.append('{{json (index .' + parent + ' "' + field + '")}}' if parent else '{{json .' + field + '}}')
    lines = inspect(cid, "\n".join(query)).splitlines()
    require(len(lines) == len(names), "incomplete Docker metadata")
    return {n.split(".")[-1]: json.loads(line) for n, line in zip(names, lines)}


# Mirror deploy/isolated/egress/pins.go, including globally routed special-use blocks.
reserved = tuple(map(ipaddress.ip_network, """
0.0.0.0/8 10.0.0.0/8 100.64.0.0/10 127.0.0.0/8 169.254.0.0/16 172.16.0.0/12
192.0.0.0/24 192.0.2.0/24 192.31.196.0/24 192.52.193.0/24 192.88.99.0/24
192.168.0.0/16 192.175.48.0/24 198.18.0.0/15 198.51.100.0/24 203.0.113.0/24 224.0.0.0/3
""".split()))


def valid_pins(raw):
    values = raw.split(",")
    if len(values) > 16:
        return False
    for value in values:
        try:
            addr = ipaddress.IPv4Address(value)
        except ValueError:
            return False
        if str(addr) != value or any(addr in block for block in reserved):
            return False
    return True


def environment(role, cid):
    expected = {k: "" for k in "HTTP_PROXY HTTPS_PROXY NO_PROXY FTP_PROXY ALL_PROXY".split()}
    expected.update({k.lower(): "" for k in expected})
    pins = set()
    if role == "reviewer":
        expected.update(HOME="/tmp", SLEIPNIR_BIN="/usr/local/bin/sleipnir",
                        ARGUS_WORKER_MODE="file-only", REVIEWER_LIVE="true",
                        REVIEWER_SOCKET="/var/lib/argus/run/admin.sock",
                        REVIEWER_WEBHOOK_SOCKET="/var/lib/argus/webhook/github.sock",
                        REVIEWER_STATE="/var/lib/argus/state", REVIEWER_WORK=home + "/work",
                        REVIEWER_ADMIN_TOKEN_FILE="/run/secrets/argus-admin",
                        REVIEWER_CHATGPT_FILE="/run/argus-auth/chatgpt.json",
                        REVIEWER_BENCH_CORPUS="/usr/share/argus/fixtures",
                        HTTPS_PROXY="http://127.0.0.1:18080", NO_PROXY="localhost,127.0.0.1")
        if managed:
            expected.update(ARGUS_MANAGED_PROVIDERS="1", HEIMDALLM_API_KEY_FILE="/run/argus-providers/heimdallm.key")
        elif extra:
            expected["HEIMDALLM_API_KEY_FILE"] = "/run/secrets/heimdallm"
    if role == "broker":
        guard = inspect(cid, '{{index .Config.Labels "io.anemos.argus.guard"}}')
        require(re.fullmatch("[0-9a-f]{32}", guard), "invalid broker generation")
        ns = os.stat("/proc/self/ns/net")
        expected.update(ARGUS_GUARD_PARENT=f"{ns.st_dev}:{ns.st_ino}", ARGUS_GUARD_ID=guard,
                        ARGUS_GUARD_PROVIDER="heimdallm" if extra else "default")
        pins.update(["ARGUS_GITHUB_IPV4", "ARGUS_API_IPV4", "ARGUS_OPENAI_IPV4", "ARGUS_AUTH_IPV4"])
        if extra:
            pins.add("ARGUS_HEIMDALLM_IPV4")

    # Docker returns only a match marker for each known setting and the public
    # address lists. A wrong, additional or inline secret setting returns '?'.
    path = "PATH=/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin"
    template = '{{range .Config.Env}}{{if eq . "' + path + '"}}{{println "PATH"}}'
    for key, value in expected.items():
        template += '{{else if eq . "' + key + '=' + value + '"}}{{println "' + key + '"}}'
    for key in sorted(pins):
        template += '{{else if eq (index (split . "=") 0) "' + key + '"}}{{println (json .)}}'
    template += '{{else}}{{println "?"}}{{end}}{{end}}'
    seen = set()
    for line in inspect(cid, template).splitlines():
        key = line
        if line.startswith('"'):
            key, _, raw = json.loads(line).partition("=")
            require(key in pins and valid_pins(raw), "invalid public IPv4 destination list")
        require(key not in seen and key != "?", role + " has unexpected environment settings")
        seen.add(key)
    require(seen - {"PATH"} == set(expected) | pins, role + " settings or pins missing")


def mounts(role, data):
    expected = {"/run/argus-egress": ("egress", role == "broker")}
    if role == "reviewer":
        expected = {"/var/lib/argus/" + d: (d, True) for d in ("run", "webhook", "state")}
        expected.update({home + "/work": ("work", True), "/run/argus-auth": ("auth", True),
                         "/run/secrets/argus-admin": ("admin.token", False)})
        if managed:
            expected["/run/argus-providers"] = ("providers", True)
        elif extra:
            expected["/run/secrets/heimdallm"] = ("heimdallm.key", False)
        tmp = data["Tmpfs"] or {}
        require(set(tmp) == {"/tmp"} and sorted(tmp["/tmp"].split(",")) ==
                sorted("rw,noexec,nosuid,nodev,size=256m,mode=1777".split(",")), "unexpected temporary storage")
    else:
        require(not data["Tmpfs"], role + " has unexpected temporary storage")
    for mount in data["Mounts"]:
        dest = mount["Destination"]
        if mount["Type"] == "tmpfs" and dest == "/tmp" and role == "reviewer":
            continue
        require(mount["Type"] == "bind" and dest in expected and mount["Propagation"] == "rprivate",
                role + " has an unexpected mount")
        src, writable = expected.pop(dest)
        require(mount["Source"] == home + "/" + src and mount["RW"] is writable, role + " has an unsafe bind")
    require(not expected, role + " is missing a required bind")


def verify(role, cid, bridge):
    reviewer = role == "reviewer"
    data = fields(cid, """
        State.Running State.Paused State.Restarting State.StartedAt Config.Image Config.User
        Config.Entrypoint Config.Cmd HostConfig.NetworkMode HostConfig.PidMode HostConfig.UTSMode
        HostConfig.IpcMode HostConfig.Privileged HostConfig.ReadonlyRootfs HostConfig.SecurityOpt
        HostConfig.CapDrop HostConfig.CapAdd HostConfig.Devices HostConfig.DeviceRequests
        HostConfig.DeviceCgroupRules HostConfig.VolumesFrom HostConfig.Links HostConfig.Tmpfs Mounts
        HostConfig.PublishAllPorts HostConfig.PortBindings NetworkSettings.Ports NetworkSettings.SandboxID
        HostConfig.RestartPolicy.Name HostConfig.NanoCpus HostConfig.Memory HostConfig.MemorySwap
        HostConfig.PidsLimit HostConfig.Ulimits
    """)
    require(data["Running"] and not data["Paused"] and not data["Restarting"] and data["Name"] in ("", "no"),
            role + " must be up without automatic restart")
    require(data["User"] == identity and data["ReadonlyRootfs"] and data["IpcMode"] == "none" and
            data["SecurityOpt"] == ["no-new-privileges=true"] and data["CapDrop"] == ["ALL"] and
            not any(data[k] for k in ("Privileged", "CapAdd", "Devices", "DeviceRequests", "DeviceCgroupRules",
                                      "PidMode", "UTSMode", "VolumesFrom", "Links")), role + " is insufficiently confined")
    cpu, memory, pids = (4000000000, 4096, 512) if reviewer else (750000000, 192, 96)
    limits = {v["Name"]: (v["Soft"], v["Hard"]) for v in data["Ulimits"]}
    require(data["NanoCpus"] == cpu and data["Memory"] == data["MemorySwap"] == memory * 1024**2 and
            data["PidsLimit"] == pids and limits.get("core") == (0, 0) and limits.get("nofile") == (1024, 1024),
            role + " has unexpected resource limits")
    mode = {"reviewer": "container:" + bridge, "bridge": "none", "broker": "bridge"}[role]
    networks = inspect(cid, '{{range $k, $v := .NetworkSettings.Networks}}{{println $k}}{{end}}')
    require(data["NetworkMode"] == mode and networks == ("" if reviewer else mode) and
            not data["Ports"] and not data["PortBindings"] and not data["PublishAllPorts"],
            role + " has unexpected network access")
    if reviewer:
        require(data["Image"] == "argus-fileonly:local" and data["Entrypoint"] == ["/usr/local/bin/reviewer"]
                and not data["Cmd"], "unexpected reviewer image or command")
    else:
        require(data["Image"] == "argus-egress:local" and data["Entrypoint"] == ["/argus-egress"] and
                data["Cmd"] == ["bridge" if role == "bridge" else "guarded-broker"], "unexpected egress image or command")
    mounts(role, data)
    environment(role, cid)
    return data


def service_dirs():
    dirs = ["", "run", "webhook", "state", "work", "auth", "auth/locks", "egress"]
    if managed:
        dirs.append("providers")
    for sub in dirs:
        info = os.lstat(os.path.join(home, sub))
        require(info.st_uid == os.getuid() and info.st_mode == stat.S_IFDIR | 0o700, "unsafe service directory")


def sockets():
    service_dirs()
    admin = home + "/run/admin.sock"
    for path in (admin, home + "/webhook/github.sock", home + "/egress/proxy.sock"):
        info = os.lstat(path)
        require(info.st_uid == os.getuid() and info.st_mode == stat.S_IFSOCK | 0o600 and info.st_nlink == 1,
                "unsafe service socket")
    with socket.socket(socket.AF_UNIX, socket.SOCK_STREAM) as client:
        client.settimeout(2)
        client.connect(admin)
        _, uid, gid = struct.unpack("3i", client.getsockopt(socket.SOL_SOCKET, socket.SO_PEERCRED, 12))
        require(f"{uid}:{gid}" == identity, "unexpected admin socket peer")
        client.sendall(b"GET /healthz HTTP/1.1\r\nHost: 127.0.0.1\r\nConnection: close\r\n\r\n")
        with http.client.HTTPResponse(client) as response:
            response.begin()
            require(response.status == 200, "local admin health check failed")


def main():
    ids = containers()
    services = {role: verify(role, cid, ids["bridge"]) for role, cid in ids.items()}
    b, g = services["bridge"]["SandboxID"], services["broker"]["SandboxID"]
    require(b and g and b != g and services["reviewer"]["SandboxID"] in (None, "", b), "unexpected network namespace")
    require(inspect(ids["bridge"], "{{.Image}}") == inspect(ids["broker"], "{{.Image}}"), "different egress builds")
    bridge = fields(ids["bridge"], "Config.Healthcheck.Test State.Health.Status")
    require(bridge["Test"] == ["CMD", "/argus-egress", "ready"] and bridge["Status"] == "healthy",
            "private proxy bridge is unhealthy")
    sockets()
    try:
        status = docker("exec", "--user", identity, ids["reviewer"], "/usr/local/bin/argus-fileonly", "check")
    except subprocess.SubprocessError:
        status = ""
    require(status == "file-only isolation verified", "packaged worker readiness check failed")
    require(ids == containers(), "deployment changed during verification")
    for role, cid in ids.items():
        final = fields(cid, "State.Running State.StartedAt")
        require(final["Running"] and final["StartedAt"] == services[role]["StartedAt"], "service restarted during verification")
    print("Argus file-only checks passed for the guarded stack and packaged worker.")


try:
    main()
except (OSError, ValueError, TypeError, KeyError, subprocess.SubprocessError, http.client.HTTPException):
    sys.exit("Argus: could not verify the guarded deployment or packaged worker")
PY
