"""Unit tests for tools/gitops.py (offline: no cluster, no network). Run: python3 tools/test_gitops.py"""
import json
import subprocess
import sys
import tempfile
import unittest
from pathlib import Path

sys.path.insert(0, str(Path(__file__).resolve().parent))
import gitops  # noqa: E402

SITE = {'SITE_REGISTRY': 'registry.example', 'SITE_DB_HOST': 'db.example', 'SITE_WOW_FOREVER_LIVE_ADDRESS': '192.0.2.1'}


def deployment(image, init=None):
    spec = {'containers': [{'name': 'world', 'image': image}]}
    if init:
        spec['initContainers'] = [{'name': 'wait', 'image': init}]
    return {'apiVersion': 'apps/v1', 'kind': 'Deployment', 'metadata': {'name': 'world-normal', 'namespace': 'g'},
            'spec': {'template': {'spec': spec}}}


def configmap(**data):
    return {'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': 'forever-env-normal', 'namespace': 'g'}, 'data': data}


class Overlay(unittest.TestCase):
    def test_a_server_image_takes_the_kept_version_and_the_site_registry(self):
        out = gitops.overlay([deployment('SITE_REGISTRY/forever-trinitycore:v1.0.0-rc.1')], '../../x', SITE,
                             {'SITE_REGISTRY/forever-trinitycore': 'v1.0.0-rc.4'})
        self.assertEqual(out['images'], [{'name': 'SITE_REGISTRY/forever-trinitycore', 'newName': 'registry.example/forever-trinitycore', 'newTag': 'v1.0.0-rc.4'}])
        self.assertNotIn('patches', out)

    def test_other_images_follow_the_commit_not_a_kept_version(self):
        out = gitops.overlay([deployment('SITE_REGISTRY/forever-web:v2.0.0')], '../../x', SITE, {'SITE_REGISTRY/forever-web': 'v1.0.0'})
        self.assertEqual(out['images'][0]['newTag'], 'v2.0.0')

    def test_an_init_container_image_is_an_image_too(self):
        out = gitops.overlay([deployment('SITE_REGISTRY/forever-trinitycore:a', init='SITE_REGISTRY/forever-trinitycore:a')], '../../x', SITE, {})
        self.assertEqual(len(out['images']), 1)

    def test_every_other_token_is_a_patch_that_tests_for_it_first(self):
        out = gitops.overlay([configmap(DB_HOST='SITE_DB_HOST', ADDR='tcp:SITE_DB_HOST:3306', PLAIN='x')], '../../x', SITE, {})
        ops = json.loads(gitops.run('yq', '-o=json', '.', stdin=out['patches'][0]['patch']))
        self.assertEqual(out['patches'][0]['target'], {'kind': 'ConfigMap', 'name': 'forever-env-normal', 'namespace': 'g'})
        self.assertEqual(ops, [
            {'op': 'test', 'path': '/data/DB_HOST', 'value': 'SITE_DB_HOST'}, {'op': 'replace', 'path': '/data/DB_HOST', 'value': 'db.example'},
            {'op': 'test', 'path': '/data/ADDR', 'value': 'tcp:SITE_DB_HOST:3306'}, {'op': 'replace', 'path': '/data/ADDR', 'value': 'tcp:db.example:3306'}])

    def test_a_key_with_a_slash_is_escaped_in_the_pointer(self):
        obj = {'kind': 'Service', 'apiVersion': 'v1', 'metadata': {'name': 's', 'annotations': {'a.io/eip': 'SITE_DB_HOST'}}}
        ops = json.loads(gitops.run('yq', '-o=json', '.', stdin=gitops.overlay([obj], '.', SITE, {})['patches'][0]['patch']))
        self.assertEqual(ops[0]['path'], '/metadata/annotations/a.io~1eip')

    def test_a_job_is_left_out(self):
        job = {'apiVersion': 'batch/v1', 'kind': 'Job', 'metadata': {'name': 'game-data-sync', 'namespace': 'g'}, 'spec': {'x': 'SITE_DB_HOST'}}
        patch = gitops.overlay([job], '.', SITE, {})['patches']
        self.assertEqual(len(patch), 1)
        self.assertIn('$patch: delete', patch[0]['patch'])

    def test_a_value_missing_from_site_env_is_refused(self):
        with self.assertRaisesRegex(gitops.Refused, 'SITE_DATA_BUCKET'):
            gitops.overlay([configmap(B='SITE_DATA_BUCKET')], '.', SITE, {})

    def test_one_name_in_two_namespaces_is_patched_in_each_alone(self):
        roles = [{'apiVersion': 'v1', 'kind': 'Role', 'metadata': {'name': 'admin', 'namespace': ns}, 'x': 'SITE_DB_HOST'} for ns in ('a', 'b')]
        out = gitops.overlay(roles, '.', SITE, {})
        self.assertEqual([p['target'] for p in out['patches']], [{'kind': 'Role', 'name': 'admin', 'namespace': 'a'}, {'kind': 'Role', 'name': 'admin', 'namespace': 'b'}])
        self.assertNotIn('namespace', out)

    def test_an_app_in_one_token_namespace_takes_it_from_the_namespace_field(self):
        site = {**SITE, 'SITE_LOGIN_NAMESPACE': 'acme-login'}
        binding = {'apiVersion': 'v1', 'kind': 'RoleBinding', 'metadata': {'name': 'web', 'namespace': 'SITE_LOGIN_NAMESPACE'},
                   'subjects': [{'kind': 'ServiceAccount', 'name': 'web', 'namespace': 'SITE_LOGIN_NAMESPACE'}]}
        env = {**configmap(DB_HOST='SITE_DB_HOST'), 'metadata': {'name': 'env', 'namespace': 'SITE_LOGIN_NAMESPACE'}}
        out = gitops.overlay([binding, env], '.', site, {})
        self.assertEqual(out['namespace'], 'acme-login')
        # the binding needs no patch at all; the ConfigMap's is for its data alone, found without a namespace
        self.assertEqual([p['target'] for p in out['patches']], [{'kind': 'ConfigMap', 'name': 'env'}])
        ops = json.loads(gitops.run('yq', '-o=json', '.', stdin=out['patches'][0]['patch']))
        self.assertEqual([o['path'] for o in ops], ['/data/DB_HOST', '/data/DB_HOST'])

    def test_site_env_wins_over_the_defaults(self):
        with tempfile.TemporaryDirectory() as d:
            site_dir, root = Path(d) / 'site', Path(d) / 'repo'
            site_dir.mkdir(), root.mkdir()
            (root / 'site.defaults.env').write_text('# names\nSITE_LOGIN_NAMESPACE=default-login\nSITE_LIVE_GROUP=default-live\n')
            (site_dir / 'site.env').write_text('SITE_LIVE_GROUP=acme-live\nSITE_DB_HOST=db.example\n')
            self.assertEqual(gitops.site_values(site_dir, root),
                             {'SITE_LOGIN_NAMESPACE': 'default-login', 'SITE_LIVE_GROUP': 'acme-live', 'SITE_DB_HOST': 'db.example'})

    def test_this_repos_defaults_are_its_own_names(self):
        with tempfile.TemporaryDirectory() as d:
            (Path(d) / 'site.env').write_text('')
            names = gitops.site_values(Path(d))
        self.assertEqual({k: names[k] for k in ('SITE_LOGIN_NAMESPACE', 'SITE_LIVE_GROUP', 'SITE_PTR_GROUP', 'SITE_LTR_GROUP')},
                         {'SITE_LOGIN_NAMESPACE': 'wow-forever-login', 'SITE_LIVE_GROUP': 'wow-forever-live',
                          'SITE_PTR_GROUP': 'wow-forever-ptr', 'SITE_LTR_GROUP': 'wow-forever-ltr'})


class Stages(unittest.TestCase):
    def test_which_stage_moves_which_app(self):
        self.assertEqual(gitops.stage_of('wow-forever-ptr-normal'), 'ptr')
        self.assertEqual(gitops.stage_of('wow-forever-live-pvp'), 'live')
        self.assertEqual(gitops.stage_of('login'), 'live')     # one login for every group: it moves with live
        self.assertIsNone(gitops.stage_of('web'))
        self.assertIsNone(gitops.stage_of('bots'))
        self.assertIsNone(gitops.stage_of('admin'))     # the website's image: it moves with WEB_TAG

    def test_freight_needs_both_images_at_one_version_and_live_takes_it_from_ptr(self):
        made = gitops.kargo({'ptr': {'a-ptr-n': ['SITE_REGISTRY/forever-trinitycore']}, 'live': {'login': ['SITE_REGISTRY/forever-trinitycore']}},
                            'https://git.example/site.git', 'registry.example')
        kinds = {o['kind']: o for o in made if o['kind'] != 'Stage'}
        self.assertEqual(kinds['Warehouse']['spec']['freightCreationCriteria']['expression'],
                         "imageFrom('registry.example/forever-trinitycore').Tag == imageFrom('registry.example/forever-bot-bridge').Tag")
        self.assertTrue(all(s['image']['constraint'].endswith('-0') for s in kinds['Warehouse']['spec']['subscriptions']))
        stages = {o['metadata']['name']: o for o in made if o['kind'] == 'Stage'}
        self.assertEqual(stages['live']['spec']['requestedFreight'][0]['sources'], {'stages': ['ptr']})
        self.assertEqual(stages['ptr']['spec']['requestedFreight'][0]['sources'], {'direct': True})
        self.assertEqual(kinds['ProjectConfig']['spec']['promotionPolicies'], [{'stageSelector': {'name': 'ptr'}, 'autoPromotionEnabled': True}])

    def test_without_a_ptr_live_takes_freight_directly_and_nothing_is_automatic(self):
        made = gitops.kargo({'live': {'login': ['SITE_REGISTRY/forever-trinitycore']}}, 'u', 'r')
        self.assertNotIn('ProjectConfig', [o['kind'] for o in made])
        self.assertEqual([o for o in made if o['kind'] == 'Stage'][0]['spec']['requestedFreight'][0]['sources'], {'direct': True})

    def test_an_application_never_syncs_by_itself_and_leaves_a_stopped_server_stopped(self):
        app = gitops.application('wow-forever-live-normal', 'wow-forever-live', 'u', 'live')
        self.assertNotIn('automated', app['spec']['syncPolicy'])
        self.assertIn('RespectIgnoreDifferences=true', app['spec']['syncPolicy']['syncOptions'])
        self.assertEqual(app['spec']['ignoreDifferences'][0]['jsonPointers'], ['/spec/replicas'])
        self.assertEqual(app['metadata']['annotations'], {'kargo.akuity.io/authorized-stage': 'forever-releases:live'})


class Apps(unittest.TestCase):
    def test_a_stub_realm_is_not_an_app(self):
        with tempfile.TemporaryDirectory() as tmp:
            root = Path(tmp)
            for realm, env in (('wow-x-live/normal', 'ENABLED=1\n'), ('wow-x-live/pvp', 'ENABLED=0\n'), ('wow-x-ltr/normal', 'CLUSTER=local\n')):
                (root / 'realms' / realm).mkdir(parents=True)
                (root / 'realms' / realm / 'realm.env').write_text(env)
            found = gitops.apps(root)
        self.assertIn('wow-x-live-normal', found)
        self.assertNotIn('wow-x-live-pvp', found)
        self.assertNotIn('wow-x-ltr', found)
        self.assertNotIn('wow-x-ltr-normal', found)
        self.assertEqual(found['wow-x-live'], 'k8s/realms/wow-x-live')

    def test_a_realm_gets_its_site_settings_made_once_and_named_in_its_overlay(self):
        objects = [configmap(), {'kind': 'ConfigMap', 'metadata': {'name': 'overrides-normal', 'namespace': 'g'}},
                   {'kind': 'ConfigMap', 'metadata': {'name': 'versions-normal-x', 'namespace': 'g'}}]
        with tempfile.TemporaryDirectory() as tmp:
            site = Path(tmp)
            made, paths = gitops.settings_files(site, 'g-normal', objects)
            self.assertEqual(paths, [{'path': '../../../settings/g-normal/forever-env.yaml'}, {'path': '../../../settings/g-normal/overrides.yaml'}])
            env = made[site / 'settings/g-normal/forever-env.yaml']
            self.assertIn('name: forever-env-normal', env)
            self.assertIn('namespace: g', env)
            self.assertIn('data: {}', env)
            (site / 'settings/g-normal').mkdir(parents=True)
            (site / 'settings/g-normal/forever-env.yaml').write_text('changed by someone')
            made, _ = gitops.settings_files(site, 'g-normal', objects)
            self.assertIsNone(made[site / 'settings/g-normal/forever-env.yaml'], 'an existing file is never rewritten')

    def test_the_admin_page_behind_cloudfront_is_an_app_only_where_the_site_has_it(self):
        self.assertNotIn('admin-edge', gitops.apps(site={'SITE_REGISTRY': 'r'}))
        self.assertNotIn('admin-edge', gitops.apps(site={'SITE_ADMIN_ALB_SG': ''}))
        self.assertEqual(gitops.apps(site={'SITE_ADMIN_ALB_SG': 'sg-1'})['admin-edge'], 'k8s/admin-edge')

    def test_this_repos_apps(self):
        found = set(gitops.apps())
        self.assertTrue({'login', 'web', 'bots', 'wow-forever-live', 'wow-forever-live-normal', 'wow-forever-ptr-normal'} <= found)
        self.assertFalse({a for a in found if 'ltr' in a})

    def test_github_urls(self):
        for url in ('git@github.com:me/Site.git', 'https://github.com/me/Site', 'https://github.com/me/Site.git\n'):
            self.assertEqual(gitops.github(url), 'me/Site')
        with self.assertRaises(gitops.Refused):
            gitops.github('https://gitlab.com/me/Site.git')


if __name__ == '__main__':
    unittest.main()
