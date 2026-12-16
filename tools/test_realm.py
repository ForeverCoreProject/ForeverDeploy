"""python3 -m unittest discover tools"""
import subprocess
import tempfile
import unittest
from argparse import Namespace
from pathlib import Path

import realm

LB = '  ports:\n    - { name: normal, port: 8095, targetPort: world-normal, protocol: TCP }\n'
KUSTOMIZATION = '''# Realm GROUP/normal: "PTR", realm 80
nameSuffix: -normal
  - pairs: { forever.game/realm: normal }
    envs: [realms/GROUP/normal/realm.env]
        value: { containerPort: 8095, name: world-normal }
'''


class Realms(unittest.TestCase):
    def setUp(self):
        folder = tempfile.TemporaryDirectory()
        self.addCleanup(folder.cleanup)
        self.root = Path(folder.name)
        self.addCleanup(setattr, realm, 'ROOT', realm.ROOT)
        self.addCleanup(setattr, realm, 'check', realm.check)
        realm.ROOT, realm.check = self.root, lambda *_: None
        self.realm('wow-forever-live', 'REALM_ID=70\nREALM_NAME=Forever\nREALM_TYPE=pve\nWORLD_PORT=8085\nCHARACTERS_DB=characters\n')
        self.realm('wow-forever-ptr', 'REALM_ID=80\nREALM_NAME=PTR\nREALM_TYPE=pve\nREALM_GROUP=2\nWORLD_PORT=8095\nCHARACTERS_DB=characters_ptr\nWORLD_DB=world_ptr\nAUTH_UPDATES=0\n')
        self.write('versions.env', 'MYSQL_TAG=8.4\n')
        self.git('init', '-q')
        self.commit()

    def write(self, path, text):
        (self.root / path).parent.mkdir(parents=True, exist_ok=True)
        (self.root / path).write_text(text)

    def realm(self, group, settings):
        self.write(f'realms/{group}/normal/realm.env', settings)
        self.write(f'realms/{group}/normal/versions.env', 'WORLDSERVER_TAG=v1\n')
        self.write(f'k8s/realms/{group}/normal/kustomization.yaml', KUSTOMIZATION.replace('GROUP', group).replace('8095', settings.split('WORLD_PORT=')[1][:4]))
        self.write(f'k8s/realms/{group}/game-lb.yaml', LB)

    def git(self, *args):
        subprocess.run(['git', '-c', 'user.name=t', '-c', 'user.email=t@t', '-c', 'commit.gpgsign=false', '-c', 'core.hooksPath=/dev/null', *args], cwd=self.root, check=True)

    def commit(self):
        self.git('add', '-A')
        self.git('commit', '-q', '-m', 'x')

    def args(self, which='wow-forever-ptr/pvp', **over):
        return Namespace(**{'realm': which, 'type': 'pvp', 'name': 'PTR PvP', 'source': None, 'open': False, 'context': None, **over})

    def refused(self, function, args, text):
        with self.assertRaisesRegex(realm.Refused, text):
            function(args)

    def test_add(self):
        p = realm.add(self.args())
        self.assertEqual((p['id'], p['port'], p['characters']), (81, 8096, 'characters_ptr_pvp'))
        env = realm.env(self.root / 'realms/wow-forever-ptr/pvp/realm.env')
        want = {'REALM_ID': '81', 'REALM_TYPE': 'pvp', 'REALM_NAME': 'PTR PvP', 'REALM_GROUP': '2', 'WORLD_PORT': '8096', 'WORLD_DB': 'world_ptr',
                'CHARACTERS_DB': 'characters_ptr_pvp', 'PLAYERBOT_DB': 'playerbot_ptr_pvp', 'AUTH_UPDATES': '0', 'REALM_SECURITY': '3'}
        self.assertEqual(env, want)
        text = (self.root / 'k8s/realms/wow-forever-ptr/pvp/kustomization.yaml').read_text()
        self.assertNotIn('normal', text)
        self.assertIn('{ containerPort: 8096, name: world-pvp }', text)
        self.assertEqual((self.root / 'k8s/realms/wow-forever-ptr/game-lb.yaml').read_text(),
                         LB + '    - { name: pvp, port: 8096, targetPort: world-pvp, protocol: TCP }\n')

    def test_remove_undoes_add(self):
        realm.add(self.args())
        realm.remove(self.args())
        self.assertEqual(subprocess.run(['git', 'status', '--porcelain'], cwd=self.root, stdout=subprocess.PIPE).stdout, b'')

    def test_a_removed_realms_id_and_databases_never_come_back(self):
        realm.add(self.args())
        self.commit()
        realm.remove(self.args())
        self.commit()
        p = realm.plan(self.args(name='PTR again'))
        self.assertEqual((p['id'], p['characters']), (82, 'characters_ptr_pvp_82'))

    def test_what_cannot_be_added(self):
        self.refused(realm.plan, self.args('wow-forever-ptr/normal'), 'exists')
        self.refused(realm.plan, self.args('nope/pvp'), 'no realm group')
        self.refused(realm.plan, self.args('wow-forever-ptr/second', type='pve'), 'already has a Normal realm')
        self.refused(realm.plan, self.args(name='forever'), 'Another realm')
        for bad in ("a'b", '$(id)', 'a\\', ' a', 'a\nb', 'x' * 33):
            self.refused(realm.plan, self.args(name=bad), 'A name is')
        for bad in ('wow-forever-ptr/../x', 'wow-forever-ptr', 'wow-forever-ptr/Pvp', '../pvp'):
            self.refused(realm.plan, self.args(bad), 'A realm is')
        realm.add(self.args('wow-forever-ptr/rp', type='rp', name='PTR RP'))
        self.refused(realm.plan, self.args('wow-forever-ptr/rppvp', type='rppvp'), 'already has a Roleplay realm')

    def test_what_cannot_be_removed(self):
        self.refused(realm.remove, self.args('wow-forever-live/normal'), 'is the first realm: it keeps')
        self.refused(realm.remove, self.args('wow-forever-ptr/normal'), 'last realm')
        realm.add(self.args())
        self.refused(realm.remove, self.args('wow-forever-ptr/normal'), 'first realm of')
        self.refused(realm.retire, self.args(dry_run=True, context='x'), 'still in this checkout')

    def test_room(self):
        node = {'metadata': {'name': 'n'}, 'status': {'allocatable': {'memory': '15031248Ki'}}}

        def pod(name='n', memory='7Gi'):
            return {'metadata': {'namespace': 'g', 'labels': {'forever.game/data': 'true'}}, 'status': {'phase': 'Running'},
                    'spec': {'nodeName': name, 'containers': [{'resources': {'requests': {'memory': memory}}}]}}
        self.assertEqual(realm.fits([node], [pod()], 'g'), '')
        self.assertIn('will not fit', realm.fits([node], [pod(), pod()], 'g'))
        self.assertIn('will not fit', realm.fits([node], [pod(), pod(None)], 'g'), 'one already waits for that room')
        self.assertIn('nothing says', realm.fits([node], [], 'g'))

    def test_retire_keeps_the_databases_and_stops_first(self):
        realm.add(self.args())
        self.commit()
        realm.remove(self.args())
        calls, config = [], {'data': {'REALM_ID': '81', 'AUTH_UPDATES': '0', 'REALM_NAME': 'PTR PvP', 'CHARACTERS_DB': 'characters_ptr_pvp'}}
        self.addCleanup(setattr, realm, 'kubectl', realm.kubectl)

        def kubectl(_, *args, stdin=None):
            calls.append((args, stdin))
            if 'configmap' in args:
                return realm.json.dumps(config)
            return realm.json.dumps({'status': {'succeeded': 1}}) if 'job' in args else ''
        realm.kubectl = kubectl
        realm.retire(self.args(dry_run=False, context='x'))
        done = [next(w for w in a if w in ('get', 'scale', 'create', 'delete')) for a, _ in calls if 'get' not in a]
        self.assertEqual(done, ['scale', 'create', 'delete'])
        sql = next(s for a, s in calls if 'create' in a)
        self.assertIn('DELETE FROM auth.realmlist WHERE id=81;', sql)
        self.assertNotIn('DROP', sql)
        for args, _ in calls:
            if 'scale' in args or 'delete' in args:
                self.assertIn('forever.game/group=wow-forever-ptr,forever.game/realm=pvp', args)
        config['data']['REALM_ID'] = '70'
        self.refused(realm.retire, self.args(dry_run=False, context='x'), 'a realm that stays')


if __name__ == '__main__':
    unittest.main()
