#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-or-later
"""Linux Docker smoke test. Pass a static Linux cmesh binary for this host.

    python3 -I tests/container_smoke.py --profile-only
    python3 -I tests/container_smoke.py ./cmesh --preflight-only
    python3 -I tests/container_smoke.py ./cmesh

The profile is local and read-only. It does not require Docker or credentials,
contact other hosts, or claim that outbound TCP/UDP works. Null = unknown.
The Docker run checks the host, Docker daemon and binary before creating any
container, then verifies the receiver's cgroup memory, swap and CPU limits
rather than trusting Docker's configuration fields alone.

Uses a local Docker daemon, an ephemeral image and three private state
folders. Containers share the anchor's isolated loopback, never host ports.
The memory limit applies to the receiver, not the Go build or test runner.
"""
import argparse
import datetime
import hashlib
import io
import json
import math
import os
from pathlib import Path
import platform
import re
import secrets
import struct
import subprocess
import tarfile
import tempfile
import time
from contextlib import ExitStack

MIB = 1024 * 1024
ANCHOR_MIB = 256
SENDER_MIB = 256
HEADROOM_MIB = 128
MIN_DOCKER_DISK = 256 * MIB
MIN_TEMP_DISK = 128 * MIB
STATS_RE = re.compile(
    r'link=(\S+)\s+requested=(\d+)\s+established=(\d+)\s+used=(\d+)\s+'
    r'fallback=(true|false)\s+resume_from=(\d+)\s+restart=(true|false)')


def docker_result(*args, **kwargs):
    timeout = kwargs.pop('timeout', 40)
    result = subprocess.run(['docker', *args], stdout=subprocess.PIPE,
                            stderr=subprocess.PIPE, timeout=timeout, **kwargs)
    if result.returncode:
        # Don't include credentials, environment or a command line in reports.
        detail = result.stderr.decode(errors='replace').strip().splitlines()
        msg = detail[-1][:200] if detail else 'no diagnostic'
        msg = re.sub(r'cmesh1\.\S+', '[redacted]', msg)
        raise RuntimeError('docker {} rc={} {}'.format(args[0], result.returncode, msg))
    return result


def docker(*args, **kwargs):
    return docker_result(*args, **kwargs).stdout.decode().strip()


def read_text(path):
    try:
        with open(str(path), 'r', encoding='utf-8', errors='replace') as f:
            return f.read()
    except (OSError, IOError):
        return None


def read_int(path):
    text = read_text(path)
    if text is None:
        return None
    text = text.strip()
    if not text or text == 'max':
        return None
    try:
        return int(text)
    except ValueError:
        return None


def finite_limit(value):
    if value is None or value >= (1 << 60):
        return None
    return value


def meminfo():
    text = read_text('/proc/meminfo') or ''
    out = {}
    for line in text.splitlines():
        fields = line.split()
        if len(fields) >= 2 and fields[0].endswith(':'):
            try:
                out[fields[0][:-1]] = int(fields[1]) * 1024
            except ValueError:
                pass
    return out


def disk_free(path):
    if not hasattr(os, 'statvfs'):
        return None
    try:
        st = os.statvfs(str(path))
        return st.f_bavail * st.f_frsize
    except OSError:
        return None


def os_release():
    text = read_text('/etc/os-release')
    if not text:
        return None
    values = {}
    for line in text.splitlines():
        if '=' not in line:
            continue
        key, value = line.split('=', 1)
        values[key] = value.strip().strip('"').strip("'")
    return values.get('PRETTY_NAME') or values.get('NAME')


def cgroup_mounts():
    text = read_text('/proc/self/mountinfo') or ''
    mounts = []
    for line in text.splitlines():
        if ' - ' not in line:
            continue
        left, right = line.split(' - ', 1)
        lf = left.split()
        rf = right.split()
        if len(lf) < 5 or len(rf) < 2:
            continue
        mounts.append((lf[4], rf[0], rf[2] if len(rf) > 2 else ''))
    return mounts


def v1_mount(controller):
    for mount_point, fstype, superopts in cgroup_mounts():
        if fstype == 'cgroup' and controller in superopts.split(','):
            return mount_point
    candidates = ['/sys/fs/cgroup/' + controller]
    if controller == 'cpu':
        candidates += ['/sys/fs/cgroup/cpu,cpuacct', '/sys/fs/cgroup/cpu']
    if controller == 'memory':
        candidates += ['/sys/fs/cgroup/memory']
    for candidate in candidates:
        if os.path.isdir(candidate):
            return candidate
    return None


def v2_mount():
    for mount_point, fstype, _ in cgroup_mounts():
        if fstype == 'cgroup2':
            return mount_point
    if os.path.isdir('/sys/fs/cgroup'):
        return '/sys/fs/cgroup'
    return None


def proc_cgroup(pid):
    text = read_text('/proc/{}/cgroup'.format(pid))
    if text is None:
        return None
    v1 = {}
    v2 = None
    for line in text.splitlines():
        parts = line.split(':', 2)
        if len(parts) != 3:
            continue
        _, controllers, path = parts
        if controllers == '':
            v2 = path
        else:
            for controller in controllers.split(','):
                v1[controller] = path
    return v1, v2


def join_cgroup(mount_point, path):
    if not mount_point:
        return None
    if not path or path == '/':
        return mount_point if os.path.isdir(mount_point) else None
    candidate = os.path.join(mount_point, path.lstrip('/'))
    return candidate if os.path.isdir(candidate) else None


def cgroup_dir(pid, controller):
    parsed = proc_cgroup(pid)
    if parsed is None:
        return None
    v1, v2 = parsed
    if controller in v1:
        directory = join_cgroup(v1_mount(controller), v1[controller])
        if directory:
            return directory
    if v2 is not None:
        mount_point = v2_mount()
        directory = join_cgroup(mount_point, v2)
        if directory:
            return directory
    return None


def cgroup_version():
    mounts = cgroup_mounts()
    if any(fstype == 'cgroup2' for _, fstype, _ in mounts):
        return '2'
    if any(fstype == 'cgroup' for _, fstype, _ in mounts):
        return '1'
    if os.path.exists('/sys/fs/cgroup/cgroup.controllers'):
        return '2'
    if os.path.isdir('/sys/fs/cgroup/memory'):
        return '1'
    return None


def cgroup_limits(pid):
    out = {
        'memory_limit_bytes': None,
        'memory_swap_limit_bytes': None,
        'cpu_quota_us': None,
        'cpu_period_us': None,
        'cgroup_version': cgroup_version(),
    }
    mem_dir = cgroup_dir(pid, 'memory')
    if mem_dir:
        if os.path.exists(os.path.join(mem_dir, 'memory.max')):
            out['memory_limit_bytes'] = finite_limit(read_int(os.path.join(mem_dir, 'memory.max')))
            out['memory_swap_limit_bytes'] = finite_limit(
                read_int(os.path.join(mem_dir, 'memory.swap.max')))
        else:
            out['memory_limit_bytes'] = finite_limit(
                read_int(os.path.join(mem_dir, 'memory.limit_in_bytes')))
            out['memory_swap_limit_bytes'] = finite_limit(
                read_int(os.path.join(mem_dir, 'memory.memsw.limit_in_bytes')))
    cpu_dir = cgroup_dir(pid, 'cpu')
    if cpu_dir:
        if os.path.exists(os.path.join(cpu_dir, 'cpu.max')):
            fields = (read_text(os.path.join(cpu_dir, 'cpu.max')) or '').strip().split()
            if len(fields) == 2:
                out['cpu_quota_us'] = None if fields[0] == 'max' else int(fields[0])
                out['cpu_period_us'] = int(fields[1])
        else:
            quota = read_int(os.path.join(cpu_dir, 'cpu.cfs_quota_us'))
            out['cpu_quota_us'] = quota if quota is not None and quota >= 0 else None
            out['cpu_period_us'] = read_int(os.path.join(cpu_dir, 'cpu.cfs_period_us'))
    return out


def local_profile():
    info = meminfo()
    total = info.get('MemTotal')
    if total is None:
        try:
            total = os.sysconf('SC_PAGE_SIZE') * os.sysconf('SC_PHYS_PAGES')
        except (ValueError, OSError, AttributeError):
            total = None
    uid = os.geteuid() if hasattr(os, 'geteuid') else None
    limits = cgroup_limits('self')
    # procfs reports zero size even for a populated interface table.
    # This includes loopback and says nothing about outbound connectivity.
    records = read_text('/proc/net/if_inet6')
    ipv6 = None if records is None else bool(records.strip())
    return {
        'schema': 1,
        'kind': 'container-smoke-profile',
        'collected_utc': datetime.datetime.utcnow().replace(microsecond=0).isoformat() + 'Z',
        'os': platform.system(),
        'kernel_release': platform.release(),
        'arch': platform.machine(),
        'distro': os_release(),
        'uid': uid,
        'is_root': (uid == 0) if uid is not None else None,
        'cpu_count': os.cpu_count(),
        'cpu_quota_us': limits['cpu_quota_us'],
        'cpu_period_us': limits['cpu_period_us'],
        'memory_total_bytes': total,
        'memory_limit_bytes': limits['memory_limit_bytes'],
        'memory_swap_limit_bytes': limits['memory_swap_limit_bytes'],
        'cgroup_version': limits['cgroup_version'],
        'temp_free_bytes': disk_free(tempfile.gettempdir()),
        'root_free_bytes': disk_free('/'),
        'tun_present': Path('/dev/net/tun').exists(),
        'ipv6_present': ipv6,
        'docker_cli_present': bool(os.environ.get('PATH') and any(
            os.access(os.path.join(d, 'docker'), os.X_OK)
            for d in os.environ.get('PATH', '').split(os.pathsep) if d)),
        'network_probe': None,
        'notes': [
            'local read-only sample',
            'outbound TCP/UDP was not tested',
            'no credentials, keys or host addresses collected',
        ],
    }


def normalize_arch(name):
    name = (name or '').lower()
    mapping = {
        'x86_64': 'amd64', 'amd64': 'amd64',
        'aarch64': 'arm64', 'arm64': 'arm64',
        'riscv64': 'riscv64', 'ppc64le': 'ppc64le', 's390x': 's390x',
        'i386': 'x86', 'i686': 'x86', 'x86': 'x86',
        'armv7l': 'arm', 'armv6l': 'arm', 'arm': 'arm',
    }
    return mapping.get(name)


def elf_arch(binary):
    if len(binary) < 64 or binary[:4] != b'\x7fELF':
        raise RuntimeError('binary is not a Linux ELF executable; build with '
                           'CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" -o cmesh ./cmd/cm')
    if binary[4] != 2:
        raise RuntimeError('binary is not a 64-bit ELF executable; use a 64-bit cmesh build')
    if binary[5] == 1:
        endian = '<'
    elif binary[5] == 2:
        endian = '>'
    else:
        raise RuntimeError('invalid ELF endianness')
    machine = struct.unpack(endian + 'H', binary[18:20])[0]
    arch_map = {62: 'amd64', 183: 'arm64', 243: 'riscv64', 21: 'ppc64le', 22: 's390x', 40: 'arm'}
    if machine not in arch_map:
        raise RuntimeError('unsupported ELF architecture e_machine={}'.format(machine))
    phoff = struct.unpack(endian + 'Q', binary[32:40])[0]
    phentsize = struct.unpack(endian + 'H', binary[54:56])[0]
    phnum = struct.unpack(endian + 'H', binary[56:58])[0]
    if phentsize < 4 or phoff + phnum * phentsize > len(binary):
        raise RuntimeError('invalid ELF program headers')
    for index in range(phnum):
        offset = phoff + index * phentsize
        if struct.unpack(endian + 'I', binary[offset:offset + 4])[0] == 3:
            raise RuntimeError('binary is dynamically linked; the single-program container has no '
                               'libc; rebuild with CGO_ENABLED=0 go build -trimpath -ldflags "-s -w" '
                               '-o cmesh ./cmd/cm')
    return arch_map[machine]


def preflight(binary, limits, cpus):
    if platform.system() != 'Linux':
        raise RuntimeError('native Linux Docker is required; this script reads /proc for container '
                           'PIDs and does not support Docker Desktop on {}'.format(platform.system()))
    binary_arch = elf_arch(binary)
    host_arch = normalize_arch(platform.machine())
    if host_arch is None or host_arch != binary_arch:
        raise RuntimeError('binary architecture {} does not match host {}; build cmesh for this '
                           'host'.format(binary_arch, platform.machine()))
    try:
        info = json.loads(docker('info', '--format', '{{json .}}'))
    except (RuntimeError, ValueError) as exc:
        raise RuntimeError('Docker daemon unavailable ({}); start Docker (e.g. sudo systemctl start '
                           'docker) or run --profile-only'.format(exc))
    if info.get('OSType') != 'linux':
        raise RuntimeError('Docker daemon is not Linux (OSType={}); use native Linux Docker'.format(
            info.get('OSType')))
    docker_arch = normalize_arch(info.get('Architecture'))
    if docker_arch is None or docker_arch != host_arch:
        raise RuntimeError('Docker daemon architecture {} differs from host {}; use native Linux '
                           'Docker because this script reads /proc of container PIDs'.format(
                               info.get('Architecture'), platform.machine()))
    if docker_arch != binary_arch:
        raise RuntimeError('binary architecture {} does not match Docker architecture {}'.format(
            binary_arch, docker_arch))
    missing = [key for key in ('MemoryLimit', 'SwapLimit', 'CpuCfsQuota', 'CpuCfsPeriod', 'PidsLimit')
               if not info.get(key)]
    if missing:
        raise RuntimeError('Docker daemon lacks required limit support: {}; enable memory/swap '
                           'accounting, CPU CFS quota and pids limits in the daemon, or use a host '
                           'with those features'.format(', '.join(missing)))
    ncpu = int(info.get('NCPU') or os.cpu_count() or 0)
    if ncpu < 1:
        raise RuntimeError('Docker reports no CPUs; check the daemon')
    if not math.isfinite(cpus) or cpus <= 0 or cpus > ncpu:
        raise RuntimeError('--cpus must be > 0 and <= Docker host CPUs ({}); got {}'.format(ncpu, cpus))
    try:
        driver = docker('network', 'inspect', 'none', '--format', '{{.Driver}}')
    except RuntimeError as exc:
        raise RuntimeError("Docker 'none' network is unavailable ({}); restore it with "
                           "'docker network create --driver null none' or use a Docker daemon with "
                           'the default networks'.format(exc))
    if driver != 'null':
        raise RuntimeError("Docker 'none' network driver is {!r}, expected 'null'; restore the "
                           "default none network (driver null)".format(driver))
    cgroup_version_info = str(info.get('CgroupVersion') or '')
    if cgroup_version_info not in ('1', '2'):
        raise RuntimeError('Docker reports unsupported cgroup version {!r}; use cgroup v1 or v2'.format(
            info.get('CgroupVersion')))
    if cgroup_version_info == '1':
        mem_mount = v1_mount('memory')
        cpu_mount = v1_mount('cpu')
        if not mem_mount or not os.path.exists(os.path.join(mem_mount, 'memory.limit_in_bytes')):
            raise RuntimeError('cgroup v1 memory controller is not readable; mount /sys/fs/cgroup '
                               'with the memory controller or run where cgroup v1 limits are visible')
        if not cpu_mount or not os.path.exists(os.path.join(cpu_mount, 'cpu.cfs_quota_us')):
            raise RuntimeError('cgroup v1 CPU controller is not readable; mount /sys/fs/cgroup '
                               'with the cpu controller or run where cgroup v1 limits are visible')
    else:
        mount_point = v2_mount()
        # The unified hierarchy root has no memory.max or cpu.max. Check
        # available controllers here and the receiver's actual limits later.
        controllers = read_text(os.path.join(mount_point, 'cgroup.controllers')) if mount_point else None
        if not {'memory', 'cpu'}.issubset((controllers or '').split()):
            raise RuntimeError('cgroup v2 requires memory and cpu in cgroup.controllers')
    info_mem = meminfo()
    mem_total = info_mem.get('MemTotal') or int(info.get('MemTotal') or 0)
    mem_available = info_mem.get('MemAvailable')
    required = (ANCHOR_MIB + SENDER_MIB + max(limits) + HEADROOM_MIB) * MIB
    if mem_total < required:
        raise RuntimeError('Docker host has {} MiB total memory; three containers need at least '
                           '{} MiB (anchor 256 + sender 256 + receiver {} + {} headroom); use '
                           '--limits 128 or a larger host'.format(
                               mem_total // MIB, required // MIB, max(limits), HEADROOM_MIB))
    if mem_available is not None and mem_available < required:
        raise RuntimeError('Docker host has {} MiB available memory; three containers need at '
                           'least {} MiB; free memory or use --limits 128'.format(
                               mem_available // MIB, required // MIB))
    docker_root = info.get('DockerRootDir') or '/var/lib/docker'
    root_free = disk_free(docker_root)
    if root_free is None or root_free < MIN_DOCKER_DISK:
        raise RuntimeError('Docker root {} has {} free bytes; need at least {} MiB; free disk '
                           'space or move Docker root'.format(
                               docker_root, root_free, MIN_DOCKER_DISK // MIB))
    temp_dir = tempfile.gettempdir()
    temp_free = disk_free(temp_dir)
    if temp_free is None or temp_free < MIN_TEMP_DISK:
        raise RuntimeError('temporary directory {} has {} free bytes; need at least {} MiB; free '
                           'disk space or set TMPDIR to a larger filesystem'.format(
                               temp_dir, temp_free, MIN_TEMP_DISK // MIB))
    return {
        'ok': True,
        'binary_arch': binary_arch,
        'host_arch': host_arch,
        'docker_arch': docker_arch,
        'docker_version': info.get('ServerVersion'),
        'docker_cgroup_version': cgroup_version_info,
        'docker_root': docker_root,
        'host_cpu': ncpu,
        'host_mem_total_bytes': mem_total,
        'host_mem_available_bytes': mem_available,
        'required_mem_bytes': required,
        'docker_root_free_bytes': root_free,
        'temp_free_bytes': temp_free,
        'limits_MiB': list(limits),
        'cpus': cpus,
        'network_none_driver': driver,
    }


def verify_receiver_limits(pid, limit, cpus):
    limit_bytes = limit * MIB
    expected_quota = int(round(cpus * 100000))
    limits = cgroup_limits(pid)
    if limits['memory_limit_bytes'] != limit_bytes:
        raise RuntimeError('receiver cgroup memory limit is {} bytes, expected {} bytes'.format(
            limits['memory_limit_bytes'], limit_bytes))
    mem_dir = cgroup_dir(pid, 'memory')
    is_v2 = bool(mem_dir and os.path.exists(os.path.join(mem_dir, 'memory.swap.max')))
    if is_v2:
        if limits['memory_swap_limit_bytes'] != 0:
            raise RuntimeError('receiver cgroup v2 swap limit is {} bytes, expected 0 (swap '
                               'disabled)'.format(limits['memory_swap_limit_bytes']))
    elif limits['memory_swap_limit_bytes'] != limit_bytes:
        raise RuntimeError('receiver cgroup v1 memsw limit is {} bytes, expected {} bytes'.format(
            limits['memory_swap_limit_bytes'], limit_bytes))
    if limits['cpu_quota_us'] != expected_quota or limits['cpu_period_us'] != 100000:
        raise RuntimeError('receiver cgroup CPU quota is {} / {} us, expected {} / 100000 us'.format(
            limits['cpu_quota_us'], limits['cpu_period_us'], expected_quota))
    return limits


def image_for(binary):
    # Import just the executable. No registry, shell, libc or base image.
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode='w') as archive:
        item = tarfile.TarInfo('cmesh')
        item.mode, item.size = 0o755, len(binary)
        archive.addfile(item, io.BytesIO(binary))
    image = docker('import', '-', input=buf.getvalue())
    if not re.fullmatch('sha256:[a-f0-9]{64}', image):
        raise RuntimeError('unexpected image ID')
    return image


def wait_log(cid, pattern):
    deadline = time.monotonic() + 20
    while time.monotonic() < deadline:
        out = subprocess.run(['docker', 'logs', cid], stdout=subprocess.PIPE,
                             stderr=subprocess.STDOUT, timeout=4)
        hit = re.search(pattern, out.stdout.decode(errors='replace'))
        if out.returncode == 0 and hit:
            return hit
        if out.returncode:
            raise RuntimeError('container exited before readiness')
        time.sleep(0.1)
    raise RuntimeError('no readiness signal within 20 seconds')


def stop(cid):
    if docker('ps', '-q', '--no-trunc', '--filter', 'id=' + cid) == cid:
        docker('stop', '--time', '12', cid)
    # Docker can acknowledge stop before --rm releases the image and mount.
    # Wait for this exact container, even if it exited on its own.
    deadline = time.monotonic() + 12
    while docker('ps', '-aq', '--no-trunc', '--filter', 'id=' + cid) == cid:
        if time.monotonic() >= deadline:
            raise RuntimeError('Docker did not remove test container ' + cid[:12])
        time.sleep(0.1)


def measure(cid, limit, cpus):
    limit_bytes = limit * MIB
    info = json.loads(docker('inspect', '--format', '{{json .HostConfig.Memory}}', cid))
    if info != limit_bytes:
        raise RuntimeError('receiver memory limit did not apply')
    swap = json.loads(docker('inspect', '--format', '{{json .HostConfig.MemorySwap}}', cid))
    if swap != limit_bytes:
        raise RuntimeError('receiver memory-swap limit did not apply')
    pid = int(docker('inspect', '--format', '{{.State.Pid}}', cid))
    proc = Path('/proc') / str(pid)
    text = read_text(proc / 'status')
    if text is None:
        raise RuntimeError('receiver process status is unavailable')
    if int(re.search(r'Uid:\s+(\d+)', text)[1]) == 0 or int(re.search(r'CapEff:\s+(\w+)', text)[1], 16):
        raise RuntimeError('receiver is privileged')
    if (proc / 'root/dev/net/tun').exists():
        raise RuntimeError('unexpected TUN device')
    limits = verify_receiver_limits(pid, limit, cpus)
    result = {k: int(re.search(k + r':\s+(\d+)', text)[1]) for k in ('VmRSS', 'VmHWM')}
    result['limits'] = limits
    return result


def trial(image, limit, root, cpus):
    anchor, sender, receiver = (root / name for name in ('anchor', 'sender', 'receiver'))
    uid = os.getuid() or 65534
    gid = os.getgid() or 65534
    for state in (anchor, sender, receiver):
        state.mkdir(mode=0o700)
        if os.getuid() == 0:
            os.chown(str(state), uid, gid)
    env = dict(os.environ, CMESH_PASSPHRASE=secrets.token_hex(24))
    net = 'none'
    address = '127.0.0.1:18090'

    def run(state, *args, **options):
        mem = str(limit if state == receiver else 256) + 'm'
        flags = ['--rm', '--read-only', '--network', net, '--user', '{}:{}'.format(uid, gid),
                 '--cap-drop=ALL', '--security-opt=no-new-privileges', '--pids-limit=64',
                 '--memory', mem, '--memory-swap', mem, '--cpus={:g}'.format(cpus),
                 '--mount', 'type=bind,src={},dst=/state'.format(state),
                 '-e', 'CMESH_PASSPHRASE', '-e', 'CMESH_ALLOW_PRIVATE_DISCOVERY=1']
        if options.get('background'):
            flags.append('-d')
        return docker('run', *flags, image, '/cmesh', *args, '--state', '/state', env=env)

    run(anchor, 'init')
    run(anchor, 'account', 'create')
    run(anchor, 'account', 'device-add')
    aid, = [p.name.split('.')[0] for p in anchor.glob('*.cert.json')]
    pub = re.search(r'pubkey.hex ([a-f0-9]{64})', run(anchor, 'account', 'show'))[1]
    for state in (sender, receiver):
        cred = run(anchor, 'cred', 'create', '--disc', address, '--ttl', '10m', '--max-devices', '1')
        if not cred.startswith('cmesh1.'):
            raise RuntimeError('invalid test credential output')
        path = state / 'entry'
        with path.open('x') as f:
            f.write(cred)
        path.chmod(0o600)
        if os.getuid() == 0:
            os.chown(str(path), uid, gid)
    with ExitStack() as stack:
        ac = run(anchor, 'serve-discovery', '--addr', address, '--announce', address,
                 '--account-pub', pub, '--relay-trunk', '--no-exec', background=True)
        stack.callback(stop, ac)
        wait_log(ac, 'relay trunk: ON')
        net = 'container:' + ac
        sc = run(sender, 'join', '--cred-file', '/state/entry', '--no-exec', background=True)
        stack.callback(stop, sc)
        wait_log(sc, 'approved: this device is now a member')
        target = None
        for phase in ('first', 'restart'):
            args = ['join']
            if phase == 'first':
                args += ['--network', 'b=@/state/entry', '--no-exec', '--network-trunk', 'b=' + address + ',' + aid]
            start = time.monotonic()
            rc = run(receiver, *args, background=True)
            with ExitStack() as session:
                session.callback(stop, rc)
                wait_log(rc, 'this device is (?:now )?a member')
                current = wait_log(rc, r'device\s+([a-z2-7]{16})\s')[1]
                if target is not None and current != target:
                    raise RuntimeError('identity changed on rejoin')
                target = current
                # The sender is a separate CLI process. Count its startup too.
                result = docker('exec', sc, '/cmesh', 'mesh', 'ping', '--state', '/state',
                                '--count', '1', '--timeout', '10s', target)
                if 'link=relay via=' + aid not in result or '1/1 pings' not in result:
                    raise RuntimeError('missing a successful ping through the designated relay')
                elapsed = round(1000 * (time.monotonic() - start))
                name = phase + '.bin'
                data = os.urandom(1048577)
                source = sender / name
                source.write_bytes(data)
                source.chmod(0o644)
                sent = docker_result('exec', sc, '/cmesh', 'send-to', '--state', '/state', '--file',
                                     '/state/' + name, '--timeout', '15s', target)
                receipt = sent.stdout.decode(errors='replace') + sent.stderr.decode(errors='replace')
                if 'receiver verified' not in receipt:
                    raise RuntimeError('send-to receipt missing receiver verification')
                match = STATS_RE.search(receipt)
                if not match:
                    raise RuntimeError('send-to receipt missing connection statistics')
                link, requested, established, used, fallback, resume_from, restart = match.groups()
                if link not in ('direct', 'relay'):
                    raise RuntimeError('unexpected link kind in receipt: ' + link)
                if requested != '1' or established != '1' or used != '1' or \
                        fallback != 'false' or resume_from != '0' or restart != 'false':
                    raise RuntimeError('unexpected single-connection receipt: ' + match.group(0))
                inbox = receiver / 'groups/b/inbox'
                if hashlib.sha256((inbox / name).read_bytes()).digest() != hashlib.sha256(data).digest():
                    raise RuntimeError('file mismatch')
                if (inbox / (name + '.part')).exists():
                    raise RuntimeError('incomplete file left behind')
                stats = measure(rc, limit, cpus)
                limits = stats['limits']
                print('limit_MiB={} phase={} ping_ms={} sha256=ok rss_KiB={} peak_KiB={} '
                      'cpus={:g} mem_limit_B={} swap_limit_B={} cpu_quota_us={} cpu_period_us={} '
                      'link={} requested={} established={} used={} fallback={} resume_from={}'.format(
                          limit, phase, elapsed, stats['VmRSS'], stats['VmHWM'], cpus,
                          limits['memory_limit_bytes'], limits['memory_swap_limit_bytes'],
                          limits['cpu_quota_us'], limits['cpu_period_us'],
                          link, requested, established, used, fallback, resume_from), flush=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('binary', nargs='?', type=Path)
    parser.add_argument('--profile-only', action='store_true',
                        help='print local read-only environment JSON and exit (no Docker needed)')
    parser.add_argument('--preflight-only', action='store_true',
                        help='check binary, Docker host, limits and cgroup visibility, then exit')
    parser.add_argument('--limits', nargs='+', type=int, default=[128, 256],
                        help='receiver memory limits in MiB (default: 128 256)')
    parser.add_argument('--cpus', type=float, default=0.75,
                        help='CPU quota per container in cores (default: 0.75)')
    opts = parser.parse_args()
    if opts.profile_only:
        print(json.dumps(local_profile(), sort_keys=True), flush=True)
        raise SystemExit(0)
    if opts.binary is None:
        parser.error('binary is required unless --profile-only is used')
    if not opts.limits or any(value < 64 or value > 65536 for value in opts.limits):
        parser.error('--limits values must be between 64 and 65536 MiB')
    if not math.isfinite(opts.cpus) or opts.cpus <= 0:
        parser.error('--cpus must be a positive number')
    try:
        binary = opts.binary.read_bytes()
    except OSError as exc:
        print('preflight FAILED cannot read binary: {}'.format(exc), flush=True)
        raise SystemExit(1)
    try:
        checks = preflight(binary, opts.limits, opts.cpus)
    except (RuntimeError, OSError, ValueError) as exc:
        print('preflight FAILED {}'.format(exc), flush=True)
        raise SystemExit(1)
    print('preflight ' + json.dumps(checks, sort_keys=True), flush=True)
    if opts.preflight_only:
        raise SystemExit(0)
    print('size={} sha256={}'.format(len(binary), hashlib.sha256(binary).hexdigest()), flush=True)
    image = image_for(binary)
    failed = False
    try:
        for limit in opts.limits:
            try:
                with tempfile.TemporaryDirectory(prefix='cmesh-smoke-') as tmp:
                    trial(image, limit, Path(tmp), opts.cpus)
            except (RuntimeError, OSError, ValueError, subprocess.TimeoutExpired) as exc:
                print('limit_MiB={} FAILED {}'.format(limit, exc), flush=True)
                failed = True
    finally:
        docker('image', 'rm', image)
    raise SystemExit(int(failed))
