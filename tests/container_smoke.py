#!/usr/bin/env python3
# SPDX-License-Identifier: AGPL-3.0-or-later
"""Linux Docker smoke test. Pass a static Linux cmesh binary for this host.

    python3 -I tests/container_smoke.py ./cmesh

Uses a local Docker daemon, an ephemeral image and three private state
folders. Containers share the anchor's isolated loopback, never host ports.
The memory limit applies to the receiver, not the Go build or test runner.
"""
import argparse
import hashlib
import io
import json
import os
from pathlib import Path
import re
import secrets
import subprocess
import tarfile
import tempfile
import time
from contextlib import ExitStack


def docker(*args, **kwargs):
    result = subprocess.run(['docker', *args], stdout=subprocess.PIPE,
                            stderr=subprocess.PIPE, timeout=40, **kwargs)
    if result.returncode:
        # Don't include credentials, environment or a command line in reports.
        detail = result.stderr.decode(errors='replace').strip().splitlines()
        msg = detail[-1][:200] if detail else 'no diagnostic'
        msg = re.sub(r'cmesh1\.\S+', '[redacted]', msg)
        raise RuntimeError('docker {} rc={} {}'.format(args[0], result.returncode, msg))
    return result.stdout.decode().strip()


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


def measure(cid, limit):
    info = json.loads(docker('inspect', '--format', '{{json .HostConfig.Memory}}', cid))
    if info != limit * 1024 * 1024:
        raise RuntimeError('receiver memory limit did not apply')
    pid = int(docker('inspect', '--format', '{{.State.Pid}}', cid))
    proc = Path('/proc') / str(pid)
    text = (proc / 'status').read_text()
    if int(re.search(r'Uid:\s+(\d+)', text)[1]) == 0 or int(re.search(r'CapEff:\s+(\w+)', text)[1], 16):
        raise RuntimeError('receiver is privileged')
    if (proc / 'root/dev/net/tun').exists():
        raise RuntimeError('unexpected TUN device')
    return {k: int(re.search(k + r':\s+(\d+)', text)[1]) for k in ('VmRSS', 'VmHWM')}


def trial(image, limit, root):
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
                 '--memory', mem, '--memory-swap', mem, '--cpus=0.75',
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
                docker('exec', sc, '/cmesh', 'send-to', '--state', '/state', '--file',
                       '/state/' + name, '--timeout', '15s', target)
                inbox = receiver / 'groups/b/inbox'
                if hashlib.sha256((inbox / name).read_bytes()).digest() != hashlib.sha256(data).digest():
                    raise RuntimeError('file mismatch')
                if (inbox / (name + '.part')).exists():
                    raise RuntimeError('incomplete file left behind')
                stats = measure(rc, limit)
                print('limit_MiB={} phase={} ping_ms={} sha256=ok rss_KiB={} peak_KiB={}'.format(
                    limit, phase, elapsed, stats['VmRSS'], stats['VmHWM']), flush=True)


if __name__ == '__main__':
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument('binary', type=Path)
    parser.add_argument('--limits', nargs='+', type=int, choices=(128, 256), default=[128, 256])
    opts = parser.parse_args()
    binary = opts.binary.read_bytes()
    print('size={} sha256={}'.format(len(binary), hashlib.sha256(binary).hexdigest()), flush=True)
    image = image_for(binary)
    failed = False
    try:
        for limit in opts.limits:
            try:
                with tempfile.TemporaryDirectory(prefix='cmesh-smoke-') as tmp:
                    trial(image, limit, Path(tmp))
            except (RuntimeError, OSError, ValueError, subprocess.TimeoutExpired) as exc:
                print('limit_MiB={} FAILED {}'.format(limit, exc), flush=True)
                failed = True
    finally:
        docker('image', 'rm', image)
    raise SystemExit(int(failed))
