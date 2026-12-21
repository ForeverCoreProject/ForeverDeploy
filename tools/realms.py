#!/usr/bin/env python3
"""Writes each realm group's and each realm's kustomization (k8s/realms/) from the realm list (realms/).

  tools/realms.py write [--realms DIR] [--out DIR]   writes OUT/<group>/ and OUT/<group>/<ruleset>/ for every realm in
                                                      DIR/<group>/<ruleset>/realm.env, and removes what no realm needs
  tools/realms.py check [--realms DIR] [--out DIR]   says whether OUT is what write would make (exit 1 if not)

A realm's kustomization follows from its realm.env alone: its group (the namespace) and ruleset come from its
directory, its world port from WORLD_PORT, and its name and id (for the comment) from REALM_NAME and REALM_ID. A group's
game load balancer has one port per realm, in WORLD_PORT order. Stubs (ENABLED=0, or a realm.env not two levels down)
get nothing. tools/realm.py add and remove change realms/ and run write.
"""
import argparse
import os
import shutil
import sys
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
FILES = ('kustomization.yaml', 'namespace.yaml', 'game-lb.yaml', 'rbac.yaml')
HEADER = '# Written by tools/realms.py from realms/: change the realm there and run `make realms`.\n'


def read_env(path):
    lines = (line.strip() for line in path.read_text().splitlines())
    return dict(line.split('=', 1) for line in lines if line and not line.startswith('#') and '=' in line)


def groups(realms_dir):
    """{group: [(ruleset, realm.env), ...] in WORLD_PORT order}, stubs left out."""
    found = {}
    for path in sorted(Path(realms_dir).glob('*/*/realm.env')):
        settings = read_env(path)
        if settings.get('ENABLED') == '0':
            continue
        found.setdefault(path.parts[-3], []).append((path.parts[-2], settings))
    for realms in found.values():
        realms.sort(key=lambda r: int(r[1]['WORLD_PORT']))
    return found


def rel(path, start):
    return os.path.relpath(path, start)


def group_files(group, realms, out, root):
    here = out / group
    flow = ', '.join(f'"{x}"' for r, _ in realms for x in (f'forever-env-{r}', f'overrides-{r}'))
    ports = ''.join(f'    - {{ name: {r}, port: {e["WORLD_PORT"]}, targetPort: world-{r}, protocol: TCP }}\n' for r, e in realms)
    address = 'SITE_' + group.upper().replace('-', '_') + '_ADDRESS'
    return {
        'kustomization.yaml': f"""{HEADER}# Realm group {group}: its namespace and what its realms share: the game data volume and its sync Job, the game
# NLB with one world port per realm, and the website's rights here. Each realm is a kustomization below it
# ({group}/<ruleset>). Render and apply through the Makefile: make realm-diff REALM={group}, make apply.
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
namespace: {group}
# every object and pod, for filtering (kubectl get pods -A -l forever.game/group={group})
labels:
  - pairs: {{ app.kubernetes.io/part-of: forever, app.kubernetes.io/component: game-data, forever.game/group: {group} }}
    includeTemplates: true
resources:
  - namespace.yaml
  - {rel(root / 'k8s/game-data', here)}
  - game-lb.yaml
  - rbac.yaml
configMapGenerator:
  - name: versions
    envs: [{rel(root / 'versions.env', here)}]
    options:
      disableNameSuffixHash: true
      annotations: {{ config.kubernetes.io/local-config: "true" }}
replacements:
  - source: {{ kind: ConfigMap, name: versions, fieldPath: data.AWS_CLI_TAG }}
    targets:
      - select: {{ kind: Job, name: game-data-sync }}
        fieldPaths: ["spec.template.spec.containers.[name=sync].image"]
        options: {{ delimiter: ":", index: 1 }}
""",
        'namespace.yaml': f"""{HEADER}apiVersion: v1
kind: Namespace
metadata: {{ name: {group} }}
""",
        'game-lb.yaml': f"""{HEADER}# The world ports of {group}'s realms, one per realm, on this group's own internet-facing NLB. Each port reaches only
# its own world server: the target port is a name (world-<ruleset>) that only that world server's container carries.
# Its address is {address}, the realms' PUBLIC_ADDRESS.
apiVersion: v1
kind: Service
metadata:
  name: game
  annotations:
    service.beta.kubernetes.io/aws-load-balancer-type: external
    service.beta.kubernetes.io/aws-load-balancer-scheme: internet-facing
    service.beta.kubernetes.io/aws-load-balancer-nlb-target-type: ip
    service.beta.kubernetes.io/aws-load-balancer-name: {group}
    service.beta.kubernetes.io/aws-load-balancer-target-group-attributes: preserve_client_ip.enabled=true
    service.beta.kubernetes.io/aws-load-balancer-attributes: load_balancing.cross_zone.enabled=true
spec:
  type: LoadBalancer
  loadBalancerClass: service.k8s.aws/nlb
  selector: {{ app: world }}
  ports:
{ports}""",
        'rbac.yaml': f"""{HEADER}# The website (the login's namespace, ServiceAccount forever-web) runs the launcher's Server tab against this group's
# world servers: scale and restart them, read their pods, and merge-patch their settings (ForeverLauncher k8s/rbac.yaml).
apiVersion: rbac.authorization.k8s.io/v1
kind: Role
metadata: {{ name: forever-web }}
rules:
  - apiGroups: ["apps"]
    resources: ["deployments", "deployments/scale"]
    resourceNames: [{', '.join(f'"world-{r}"' for r, _ in realms)}]
    verbs: ["get", "list", "patch"]
  - apiGroups: [""]
    resources: ["pods"]
    verbs: ["get", "list"]
  - apiGroups: [""]
    resources: ["configmaps"]
    resourceNames: [{flow}]
    verbs: ["get", "patch"]
---
apiVersion: rbac.authorization.k8s.io/v1
kind: RoleBinding
metadata: {{ name: forever-web }}
subjects: [{{ kind: ServiceAccount, name: forever-web, namespace: SITE_LOGIN_NAMESPACE }}]
roleRef: {{ apiGroup: rbac.authorization.k8s.io, kind: Role, name: forever-web }}
""",
    }


def realm_file(group, ruleset, settings, realms_dir, out, root):
    here = out / group / ruleset
    realm = Path(realms_dir) / group / ruleset
    flavor = settings.get('FLAVOR', 'forever')
    shared = [rel(root / 'versions.env', here), rel(root / 'flavors' / flavor / 'versions.env', here)]
    port = settings['WORLD_PORT']
    return f"""{HEADER}# Realm {group}/{ruleset}: "{settings.get('REALM_NAME', '')}", realm {settings.get('REALM_ID', '')}, world server world-{ruleset} in namespace {group}, world port {port}.
# Settings: flavors/{flavor}/flavor.env and {group}/{ruleset}/ in the realm list (realm.env, overrides/, versions.env).
apiVersion: kustomize.config.k8s.io/v1beta1
kind: Kustomization
namespace: {group}
nameSuffix: -{ruleset}
resources:
  - {rel(root / 'k8s/world', here)}
components:
  - {rel(root / 'k8s/world/versions', here)}
labels:
  # every object and pod, for filtering (forever.game/realm, below, is also its pods' selector)
  - pairs: {{ app.kubernetes.io/part-of: forever, app.kubernetes.io/component: world, forever.game/group: {group} }}
    includeTemplates: true
  - pairs: {{ forever.game/realm: {ruleset} }}
    includeSelectors: true
configMapGenerator:
  - name: versions
    envs: [{', '.join(shared + [rel(realm / 'versions.env', here)])}]
    options:
      disableNameSuffixHash: true
      annotations: {{ config.kubernetes.io/local-config: "true" }}
  - name: forever-env
    envs: [{rel(root / 'flavors' / flavor / 'flavor.env', here)}, {rel(realm / 'realm.env', here)}]
    options: {{ disableNameSuffixHash: true }}
  - name: overrides
    files:
      - worldserver.conf={rel(realm / 'overrides/worldserver.conf', here)}
      - worldserver.conf.example={rel(realm / 'overrides/worldserver.conf.example', here)}
    options: {{ disableNameSuffixHash: true }}
patches:
  # its world port (WORLD_PORT in realm.env), named for the group's game NLB
  - target: {{ kind: Deployment, name: world }}
    patch: |-
      - op: replace
        path: /spec/template/spec/containers/0/ports/0
        value: {{ containerPort: {port}, name: world-{ruleset} }}
"""


def files(realms_dir, out, root=ROOT):
    """{path: text} for everything under `out`."""
    realms_dir, out = Path(realms_dir).resolve(), Path(out).resolve()
    made = {}
    for group, realms in groups(realms_dir).items():
        for name, text in group_files(group, realms, out, root).items():
            made[out / group / name] = text
        for ruleset, settings in realms:
            made[out / group / ruleset / 'kustomization.yaml'] = realm_file(group, ruleset, settings, realms_dir, out, root)
    return made


def stale(out, made):
    """The directories under `out` that no realm needs any more."""
    wanted = {p.parent for p in made}
    groups = sorted(d for d in Path(out).resolve().glob('*') if d.is_dir() and d not in wanted)
    # a realm of a group that goes is gone with it
    return groups + sorted(d for d in Path(out).resolve().glob('*/*') if d.is_dir() and d not in wanted and d.parent not in groups)


def write(realms_dir, out, root=ROOT):
    made = files(realms_dir, out, root)
    for d in stale(out, made):
        shutil.rmtree(d)
    for path, text in made.items():
        path.parent.mkdir(parents=True, exist_ok=True)
        if not path.exists() or path.read_text() != text:
            path.write_text(text)
    return made


def differences(realms_dir, out, root=ROOT):
    made = files(realms_dir, out, root)
    found = [f'{p}: would be written' for p, t in made.items() if not p.exists() or p.read_text() != t]
    found += [f'{d}: would be removed' for d in stale(out, made)]
    found += [f'{p}: would be removed' for p in Path(out).resolve().glob('*/**/*') if p.is_file() and p not in made and p.parent in {q.parent for q in made}]
    return found


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('command', choices=('write', 'check'))
    parser.add_argument('--realms', default=str(ROOT / 'realms'), help='the realm list (default: realms/)')
    parser.add_argument('--out', default=str(ROOT / 'k8s/realms'), help='where the kustomizations go (default: k8s/realms/)')
    args = parser.parse_args()
    if args.command == 'write':
        write(args.realms, args.out)
        return
    found = differences(args.realms, args.out)
    for line in found:
        print(line)
    sys.exit(1 if found else 0)


if __name__ == '__main__':
    main()
