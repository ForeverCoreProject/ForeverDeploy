"""Unit tests for tools/realms.py (offline). Run: python3 -m unittest discover tools"""
import shutil
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import realms  # noqa: E402


class Generated(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.dir = Path(folder.name)
        self.list, self.out = self.dir / 'realms', self.dir / 'k8s/realms'

    def realm(self, path, text):
        (self.list / path).mkdir(parents=True, exist_ok=True)
        (self.list / path / 'realm.env').write_text(text)

    def test_this_repos_k8s_realms_is_what_its_realm_list_makes(self):
        self.assertEqual(realms.differences(realms.ROOT / 'realms', realms.ROOT / 'k8s/realms'), [],
                         'k8s/realms/ is out of date: run make realms')

    def test_ports_follow_world_port_and_stubs_get_nothing(self):
        self.realm('g/rp', 'REALM_NAME=RP\nREALM_ID=3\nWORLD_PORT=8087\n')
        self.realm('g/normal', 'REALM_NAME=N\nREALM_ID=1\nWORLD_PORT=8085\n')
        self.realm('g/off', 'ENABLED=0\nWORLD_PORT=8090\n')
        self.realm('stub', 'ENABLED=0\n')
        realms.write(self.list, self.out)
        self.assertEqual(sorted(str(p.relative_to(self.out)) for p in self.out.rglob('*.yaml')),
                         ['g/game-lb.yaml', 'g/kustomization.yaml', 'g/namespace.yaml', 'g/normal/kustomization.yaml',
                          'g/rbac.yaml', 'g/rp/kustomization.yaml'])
        lb = (self.out / 'g/game-lb.yaml').read_text()
        self.assertLess(lb.index('name: normal, port: 8085'), lb.index('name: rp, port: 8087'))
        self.assertIn('{ containerPort: 8087, name: world-rp }', (self.out / 'g/rp/kustomization.yaml').read_text())

    def test_a_removed_realm_and_group_go_and_check_says_so_first(self):
        self.realm('g/normal', 'WORLD_PORT=8085\n')
        self.realm('g/pvp', 'WORLD_PORT=8086\n')
        self.realm('h/normal', 'WORLD_PORT=8095\n')
        realms.write(self.list, self.out)
        self.assertEqual(realms.differences(self.list, self.out), [])
        shutil.rmtree(self.list / 'g/pvp')
        shutil.rmtree(self.list / 'h')
        found = sorted(line.replace(str(self.out.resolve()) + '/', '') for line in realms.differences(self.list, self.out))
        self.assertEqual(found, ['g/game-lb.yaml: would be written', 'g/pvp: would be removed', 'g/rbac.yaml: would be written',
                                 'h: would be removed'])
        realms.write(self.list, self.out)
        self.assertEqual(sorted(p.name for p in self.out.iterdir()), ['g'])
        self.assertFalse((self.out / 'g/pvp').exists())
        self.assertNotIn('pvp', (self.out / 'g/game-lb.yaml').read_text())

    def test_what_it_writes_renders(self):
        (self.dir / 'versions.env').write_text('AWS_CLI_TAG=2\n')
        self.realm('g/normal', 'REALM_NAME=N\nREALM_ID=1\nWORLD_PORT=8085\n')
        realms.write(self.list, self.out)     # paths into this repo's k8s/world, flavors/, versions.env
        done = subprocess.run(['kubectl', 'kustomize', '--load-restrictor', 'LoadRestrictionsNone', str(self.out / 'g')],
                              stdout=subprocess.PIPE, stderr=subprocess.PIPE, universal_newlines=True)
        self.assertEqual(done.returncode, 0, done.stderr)
        self.assertIn('aws-load-balancer-name: g', done.stdout)


if __name__ == '__main__':
    unittest.main()
