# SPDX-License-Identifier: AGPL-3.0-or-later
"""Offline checks for container_smoke.py. Run with python3 -I -B."""
import importlib.util
import json
from pathlib import Path
import unittest
from unittest.mock import patch


spec = importlib.util.spec_from_file_location('smoke', Path(__file__).with_name('container_smoke.py'))
smoke = importlib.util.module_from_spec(spec)
spec.loader.exec_module(smoke)


class EnvironmentTests(unittest.TestCase):
    def test_ipv6_presence_uses_records_and_preserves_unknown(self):
        # procfs can report size zero with readable content.
        record = '00000000000000000000000000000001 01 80 10 80 lo\n'
        for content, expected in ((record, True), ('', False), (None, None)):
            with self.subTest(content=content), patch.object(
                    smoke, 'read_text', side_effect=lambda path: content if str(path) == '/proc/net/if_inet6' else None):
                profile = smoke.local_profile()
                self.assertIs(profile['ipv6_present'], expected)
                self.assertIsNone(profile['network_probe'])
                self.assertNotIn(record.split()[0], json.dumps(profile))

    def test_v2_root_lists_controllers_but_has_no_leaf_limits(self):
        info = dict(OSType='linux', Architecture='x86_64', CgroupVersion='2', NCPU=2,
                    MemoryLimit=True, SwapLimit=True, CpuCfsQuota=True, CpuCfsPeriod=True,
                    PidsLimit=True, MemTotal=2048 * smoke.MIB)
        with patch.object(smoke.platform, 'system', return_value='Linux'), \
                patch.object(smoke.platform, 'machine', return_value='x86_64'), \
                patch.object(smoke, 'elf_arch', return_value='amd64'), \
                patch.object(smoke, 'docker', side_effect=[json.dumps(info), 'null'] * 2), \
                patch.object(smoke, 'meminfo', return_value={}), \
                patch.object(smoke, 'disk_free', return_value=1024 * smoke.MIB), \
                patch.object(smoke, 'v2_mount', return_value='/fixture'), \
                patch.object(smoke, 'read_text') as read:
            read.return_value = 'cpu memory io pids\n'
            self.assertTrue(smoke.preflight(b'', [128], 0.75)['ok'])
            read.assert_called_with('/fixture/cgroup.controllers')
            read.return_value = 'cpu io pids\n'
            with self.assertRaisesRegex(RuntimeError, 'memory'):
                smoke.preflight(b'', [128], 0.75)

    def test_v2_receiver_still_requires_real_limits(self):
        files = {'/fixture/memory.max': '134217728', '/fixture/memory.swap.max': '0',
                 '/fixture/cpu.max': '75000 100000'}
        with patch.object(smoke, 'cgroup_dir', return_value='/fixture'), \
                patch.object(smoke, 'cgroup_version', return_value='2'), \
                patch.object(smoke.os.path, 'exists', side_effect=files.__contains__), \
                patch.object(smoke, 'read_text', side_effect=files.get):
            smoke.verify_receiver_limits(1, 128, 0.75)
            for key, bad in [('memory.max', 'max'), ('memory.swap.max', '1024'), ('cpu.max', '50000 100000')]:
                with self.subTest(key=key), patch.dict(files, {'/fixture/' + key: bad}):
                    with self.assertRaises(RuntimeError):
                        smoke.verify_receiver_limits(1, 128, 0.75)


if __name__ == '__main__':
    unittest.main()
