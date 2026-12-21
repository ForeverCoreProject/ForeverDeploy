#!/usr/bin/env python3
"""Writes what Argo CD and Kargo read into your private site repo (README, "Deploying with Argo CD and Kargo").

  tools/gitops.py write --site DIR [--ref COMMIT]   writes DIR/gitops/: this repo at a commit (a submodule), an overlay
                                                    per app, the Argo CD applications and the Kargo project. Run it again after a change to this repo or to
                                                    site.env. Server versions already in the overlays are kept (Kargo
                                                    moves those); everything else is written again.
  tools/gitops.py check --site DIR                  renders every overlay and compares it with what `make render` gives
                                                    for the same commit and site.env (server versions apart)

An overlay is one of this repo's kustomizations, from the submodule, plus your values for its SITE_* tokens. Each value is a patch
that first tests for the token: a patch that no longer fits fails the build instead of writing to the wrong field.
"""
import argparse
import json
import re
import subprocess
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
TOKEN = re.compile(r'SITE_[A-Z_]+')
PTR = re.compile(r'-ptr$')                         # a realm group that gets a server build before the others
SERVER_IMAGES = ('forever-trinitycore', 'forever-bot-bridge')     # built together, always at one tag
PROJECT = 'forever-releases'                       # the Kargo project, its namespace and the Argo CD project (not "forever": the old layout's namespace)
SUBMODULE = 'gitops/ForeverDeploy'                  # kustomize reads files outside a base (versions.env) only from a local one
HEADER = '# Written by ForeverDeploy tools/gitops.py: change site.env or ForeverDeploy and run it again.\n'


class Refused(Exception):
    pass


def run(*args, cwd=ROOT, stdin=None):
    done = subprocess.run(args, cwd=str(cwd), input=stdin, stdout=subprocess.PIPE, stderr=subprocess.PIPE, universal_newlines=True)
    if done.returncode:
        raise Refused(f"{' '.join(map(str, args[:3]))}: {done.stderr.strip()[-800:]}")
    return done.stdout


def read_env(path):
    lines = (line.strip() for line in path.read_text().splitlines())
    return dict(line.split('=', 1) for line in lines if line and not line.startswith('#') and '=' in line)


def site_values(site_dir, root=ROOT):
    """site.env over site.defaults.env (the names a site may choose), as the Makefile reads them."""
    defaults = root / 'site.defaults.env'
    return {**(read_env(defaults) if defaults.exists() else {}), **read_env(site_dir / 'site.env')}


def render(path):
    """The objects a kustomization gives, as `make` renders it."""
    text = run('kubectl', 'kustomize', '--load-restrictor', 'LoadRestrictionsNone', str(path))
    return [json.loads(line) for line in run('yq', '-o=json', '-I=0', '.', stdin=text).splitlines() if line.strip() not in ('', 'null')]


def to_yaml(value):
    return run('yq', '-p=json', '-o=yaml', '-P', '-c', '.', stdin=json.dumps(value))     # -c: as Kargo writes it


def fill(text, site):
    missing = sorted(t for t in set(TOKEN.findall(text)) if not site.get(t))
    if missing:
        raise Refused(f"site.env is missing: {' '.join(missing)}")
    return TOKEN.sub(lambda m: site[m.group()], text)


def strings(value, path=''):
    """Every string in an object, with its JSON pointer."""
    if isinstance(value, str):
        yield path, value
    else:
        for key, child in (value.items() if isinstance(value, dict) else enumerate(value) if isinstance(value, list) else ()):
            yield from strings(child, f"{path}/{str(key).replace('~', '~0').replace('/', '~1')}")


def split_image(image):
    name, _, tag = image.rpartition(':')
    return name, tag


def apps(root=ROOT, site=None):
    """name -> its kustomization in this repo. Stubs (ENABLED=0) and realms for a local cluster (CLUSTER=local, the LTR)
    are left out, as `make` leaves them out on any cluster but kind-forever. admin-edge (the admin page behind
    CloudFront) only for a site that has it (SITE_ADMIN_ALB_SG)."""
    found = {'login': 'k8s/login', 'web': 'k8s/web', 'bots': 'k8s/bots', 'admin': 'k8s/admin'}
    if (site or {}).get('SITE_ADMIN_ALB_SG'):
        found['admin-edge'] = 'k8s/admin-edge'
    for env in sorted(root.glob('realms/*/*/realm.env')):
        settings = read_env(env)
        if settings.get('ENABLED') == '0' or settings.get('CLUSTER') == 'local':
            continue
        group, ruleset = env.parts[-3:-1]
        found[group] = f'k8s/realms/{group}'
        found[f'{group}-{ruleset}'] = f'k8s/realms/{group}/{ruleset}'
    return found


def overlay(objects, base, site, kept):
    """The kustomization for one app; `kept`: image -> tag, the server versions Kargo put there."""
    images, patches = {}, []
    # An app whose objects all sit in one namespace that is a token (SITE_LOGIN_NAMESPACE) gets it from kustomize's
    # namespace field, as its base did, rather than from patches: the namespace transformer moves the ServiceAccount
    # subjects of its bindings along, which a patch cannot test for (kustomize holds such a subject at the base's own
    # original namespace until it writes the output).
    spaces = {o['metadata']['namespace'] for o in objects if o['metadata'].get('namespace')}
    moved = next(iter(spaces)) if len(spaces) == 1 and TOKEN.fullmatch(next(iter(spaces))) else None
    for obj in objects:
        # by namespace too: an app may hold one name in several namespaces (the admin page's Role in each realm group)
        space = obj['metadata'].get('namespace')
        target = {'kind': obj['kind'], 'name': obj['metadata']['name'], **({'namespace': space} if space and not moved else {})}
        if obj['kind'] == 'Job':        # one-shots, run by hand (make realm-jobs, bots-jobs): never part of a deploy
            gone = {'apiVersion': obj['apiVersion'], 'kind': 'Job', 'metadata': {k: obj['metadata'][k] for k in ('name', 'namespace') if k in obj['metadata']}, '$patch': 'delete'}
            patches.append({'patch': to_yaml(gone)})
            continue
        ops = []
        for pointer, text in strings(obj):
            if not TOKEN.search(text):
                continue
            if moved and text == moved and re.fullmatch(r'/metadata/namespace|/subjects/\d+/namespace', pointer):
                continue
            if re.search(r'/(initContainers|containers)/\d+/image$', pointer):
                name, tag = split_image(text)
                images[name] = {'name': name, 'newName': fill(name, site), 'newTag': kept.get(name, tag) if name.endswith(SERVER_IMAGES) else tag}
            else:
                ops += [{'op': 'test', 'path': pointer, 'value': text}, {'op': 'replace', 'path': pointer, 'value': fill(text, site)}]
        if ops:
            patches.append({'target': target, 'patch': to_yaml(ops)})
    out = {'apiVersion': 'kustomize.config.k8s.io/v1beta1', 'kind': 'Kustomization', 'resources': [base]}
    if moved:
        out['namespace'] = fill(moved, site)
    if images:
        out['images'] = [images[name] for name in sorted(images)]
    if patches:
        out['patches'] = patches
    return out


def settings_files(site_dir, app, objects):
    """A realm's own settings on this site (the admin page's Settings tab changes them through pull requests): one
    ConfigMap patch each for its forever-env and its overrides, in the site repo's settings/<group>/<ruleset>/. Made
    empty when missing, and never rewritten, so the overlay can always name them.
    Returns {file: its text when it has to be made, else None} and the overlay's patch paths."""
    names = {o['metadata']['name']: o['metadata'].get('namespace') for o in objects if o['kind'] == 'ConfigMap'}
    found, paths = {}, []
    for base, kind in (('forever-env', 'its environment, over realm.env'), ('overrides', 'its worldserver.conf overrides, instead of overrides/worldserver.conf')):
        name = next((n for n in names if n.startswith(base + '-') and n.count('-') == base.count('-') + 1), None)
        if not name:
            continue
        path = site_dir / 'settings' / app / f'{base}.yaml'
        found[path] = None if path.exists() else (
            f'# {app}: {kind} (ForeverDeploy realms/). Written by the admin page\'s Settings tab, or by hand; empty: nothing changed.\n'
            + to_yaml({'apiVersion': 'v1', 'kind': 'ConfigMap', 'metadata': {'name': name, 'namespace': names[name]}, 'data': {}}))
        paths.append({'path': f'../../../settings/{app}/{base}.yaml'})
    return found, paths


def stage_of(app):
    """The Kargo stage that moves an app's server version; None: it has none (its version comes with the commit)."""
    if app in ('web', 'bots', 'admin'):
        return None
    if app == 'login':
        return 'live'
    return 'ptr' if PTR.search(app.rsplit('-', 1)[0]) else 'live'


def application(app, namespace, repo, stage):
    meta = {'name': app, 'namespace': 'argocd'}
    if stage:
        meta['annotations'] = {'kargo.akuity.io/authorized-stage': f'{PROJECT}:{stage}'}
    return {
        'apiVersion': 'argoproj.io/v1alpha1', 'kind': 'Application', 'metadata': meta,
        'spec': {
            'project': PROJECT,
            'source': {'repoURL': repo, 'targetRevision': 'main', 'path': f'gitops/apps/{app}'},
            'destination': {'server': 'https://kubernetes.default.svc', 'namespace': namespace},
            # a server someone stopped stays stopped through a deploy
            'ignoreDifferences': [{'group': 'apps', 'kind': 'Deployment', 'jsonPointers': ['/spec/replicas']}],
            # no automated sync: a sync restarts servers and puts back what the website's admin pages changed
            'syncPolicy': {'syncOptions': ['RespectIgnoreDifferences=true']},
        },
    }


def argocd_project(repo):
    return {
        'apiVersion': 'argoproj.io/v1alpha1', 'kind': 'AppProject', 'metadata': {'name': PROJECT, 'namespace': 'argocd'},
        'spec': {
            'sourceRepos': [repo],
            'destinations': [{'server': 'https://kubernetes.default.svc', 'namespace': '*'}],
            'clusterResourceWhitelist': [{'group': '*', 'kind': '*'}],
        },
    }


def kargo(stages, repo, registry):
    """stages: name -> {app: [image name in its overlay]}"""
    def image(name):
        return f'{registry}/{name}'

    def steps(stage, uses):
        out = [{'uses': 'git-clone', 'config': {'repoURL': repo, 'checkout': [{'branch': 'main', 'path': './site'}]}}]
        for app, names in sorted(uses.items()):
            out.append({'uses': 'kustomize-set-image', 'config': {'path': f'./site/gitops/apps/{app}', 'images': [
                {'image': name, 'newName': fill(name, {'SITE_REGISTRY': registry}),
                 'tag': "${{ imageFrom('" + fill(name, {'SITE_REGISTRY': registry}) + "').Tag }}"} for name in names]}})
        tag = "${{ imageFrom('" + image(SERVER_IMAGES[0]) + "').Tag }}"
        return out + [
            {'uses': 'git-commit', 'config': {'path': './site', 'message': f'{stage}: server {tag}'}},
            {'uses': 'git-push', 'config': {'path': './site'}},
            {'uses': 'argocd-update', 'config': {'apps': [{'name': app} for app in sorted(uses)]}},
        ]

    meta = {'namespace': PROJECT}
    out = [
        {'apiVersion': 'kargo.akuity.io/v1alpha1', 'kind': 'Project', 'metadata': {'name': PROJECT}},
        {'apiVersion': 'kargo.akuity.io/v1alpha1', 'kind': 'Warehouse', 'metadata': {'name': 'server', **meta}, 'spec': {
            # -0: ForeverCore's versions are release candidates, which a constraint without a prerelease skips
            'subscriptions': [{'image': {'repoURL': image(name), 'imageSelectionStrategy': 'SemVer', 'constraint': '>=0.1.0-0', 'discoveryLimit': 10}}
                              for name in SERVER_IMAGES],
            'freightCreationCriteria': {'expression': ' == '.join(f"imageFrom('{image(name)}').Tag" for name in SERVER_IMAGES)},
        }},
    ]
    if 'ptr' in stages:
        out.append({'apiVersion': 'kargo.akuity.io/v1alpha1', 'kind': 'ProjectConfig', 'metadata': {'name': PROJECT, **meta},
                    'spec': {'promotionPolicies': [{'stageSelector': {'name': 'ptr'}, 'autoPromotionEnabled': True}]}})
    for stage in [s for s in ('ptr', 'live') if s in stages]:
        sources = {'stages': ['ptr']} if stage == 'live' and 'ptr' in stages else {'direct': True}
        out.append({'apiVersion': 'kargo.akuity.io/v1alpha1', 'kind': 'Stage', 'metadata': {'name': stage, **meta}, 'spec': {
            'requestedFreight': [{'origin': {'kind': 'Warehouse', 'name': 'server'}, 'sources': sources}],
            'promotionTemplate': {'spec': {'steps': steps(stage, stages[stage])}},
        }})
    return out


def documents(objects):
    return HEADER + '---\n'.join(to_yaml(o) for o in objects)


def kept_tags(path):
    if not path.exists():
        return {}
    current = json.loads(run('yq', '-o=json', '.', str(path)))
    return {i['name']: i['newTag'] for i in current.get('images', []) if 'newTag' in i}


def pin(site_dir, url, ref):
    """This repo at `ref` as the site repo's submodule, which Argo CD checks out with it."""
    tree = site_dir / SUBMODULE
    if not (tree / '.git').exists():
        if run('git', 'ls-files', SUBMODULE, cwd=site_dir).strip():
            run('git', 'submodule', 'update', '-q', '--init', SUBMODULE, cwd=site_dir)
        else:
            run('git', 'submodule', '--quiet', 'add', url, SUBMODULE, cwd=site_dir)
    run('git', 'fetch', '-q', 'origin', cwd=tree)
    run('git', 'checkout', '-q', '--detach', ref, cwd=tree)
    return tree


def github(url):
    found = re.search(r'github\.com[:/]([^/]+/[^/]+?)(?:\.git)?$', url.strip())
    if not found:
        raise Refused(f'not a GitHub repository: {url.strip()}')
    return found.group(1)


def write(args):
    site_dir = Path(args.site).expanduser()
    ref = run('git', 'rev-parse', args.ref + '^{commit}').strip()
    if not run('git', 'branch', '-r', '--contains', ref).strip():
        raise Refused(f'{ref[:7]} is not pushed: Argo CD could not fetch it')
    this = github(run('git', 'remote', 'get-url', 'origin'))
    repo = f"https://github.com/{github(run('git', 'remote', 'get-url', 'origin', cwd=site_dir))}.git"
    out, files, applications, stages = site_dir / 'gitops', {}, [], {}
    tree = pin(site_dir, f'https://github.com/{this}.git', ref)
    site = site_values(site_dir, tree)
    for app, path in apps(tree, site).items():
        objects = render(tree / path)
        target = out / 'apps' / app / 'kustomization.yaml'
        kustomization = overlay(objects, f'../../ForeverDeploy/{path}', site, kept_tags(target))
        if path.count('/') == 3:    # a realm's world server: k8s/realms/<group>/<ruleset>
            made, paths = settings_files(site_dir, app, objects)
            files.update({f: text for f, text in made.items() if text is not None})
            kustomization['patches'] = kustomization.get('patches', []) + paths
        files[target] = HEADER + to_yaml(kustomization)
        servers = [i['name'] for i in kustomization.get('images', []) if i['name'].endswith(SERVER_IMAGES)]
        stage = stage_of(app) if servers else None
        if stage:
            stages.setdefault(stage, {})[app] = servers
        namespace = fill(next(o['metadata']['namespace'] for o in objects if o['metadata'].get('namespace')), site)
        applications.append(application(app, namespace, repo, stage))
    files[out / 'argocd.yaml'] = documents([argocd_project(repo)] + applications)
    files[out / 'kargo.yaml'] = documents(kargo(stages, repo, site['SITE_REGISTRY']))
    for path, text in files.items():
        path.parent.mkdir(parents=True, exist_ok=True)
        path.write_text(text)
        print(path.relative_to(site_dir))
    for old in sorted((out / 'apps').glob('*/kustomization.yaml')):
        if old not in files:
            print(f'{old.relative_to(site_dir)} is not an app any more: delete it, then its Argo CD application')


def untagged(text):
    return re.sub(r'(/(?:%s)):[^\s"]+' % '|'.join(SERVER_IMAGES), r'\1:-', text)


def check(args):
    site_dir = Path(args.site).expanduser()
    pinned = site_dir / SUBMODULE
    site = site_values(site_dir, pinned if pinned.exists() else ROOT)
    found = sorted((site_dir / 'gitops' / 'apps').glob('*/kustomization.yaml'))
    if not found:
        raise Refused('no overlays there: run write first')
    wrong = 0
    for path in found:
        base = json.loads(run('yq', '-o=json', '.', str(path)))['resources'][0]
        made = [o for o in render(path.parent / base) if o['kind'] != 'Job']
        # by namespace as deployed: a base's namespace may still be a token (SITE_LOGIN_NAMESPACE)
        key = lambda o: (o['kind'], fill(o['metadata'].get('namespace', ''), site), o['metadata']['name'])
        want = [untagged(fill(json.dumps(o, sort_keys=True), site)) for o in sorted(made, key=key)]
        have = [untagged(json.dumps(o, sort_keys=True)) for o in sorted(render(path.parent), key=key)]
        same = want == have and bool(want)
        wrong += not same
        print(f"{path.parent.name}: {len(have)} objects, {'the same as make render' if same else 'DIFFERENT from make render'}")
    if wrong:
        raise Refused(f'{wrong} of {len(found)} differ')


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    commands = parser.add_subparsers(dest='command', required=True)
    for name, does in (('write', write), ('check', check)):
        command = commands.add_parser(name)
        command.add_argument('--site', required=True, help='your private site repo')
        command.set_defaults(does=does)
        if name == 'write':
            command.add_argument('--ref', default='origin/main', help='the commit of this repo to deploy (default: origin/main)')
    args = parser.parse_args()
    try:
        args.does(args)
    except (Refused, FileNotFoundError) as e:
        sys.exit(f'gitops.py: {e}')


if __name__ == '__main__':
    main()
