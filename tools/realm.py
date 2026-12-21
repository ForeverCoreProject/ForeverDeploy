#!/usr/bin/env python3
"""Adds a ruleset to a realm group, or takes one away (README, "Adding and removing a ruleset").

In the checkout (then commit, open a pull request and deploy as usual):
  tools/realm.py plan   GROUP/RULESET --type pvp --name "Forever PvP" [--from RULESET] [--open] [--context CONTEXT]
  tools/realm.py add    the same: writes the files
  tools/realm.py remove GROUP/RULESET          takes the files out

In a cluster:
  tools/realm.py databases GROUP/RULESET --context CONTEXT   before its first deploy: creates its databases
  tools/realm.py retire    GROUP/RULESET --context CONTEXT   after its removal is merged: deletes what still runs
                                                             (--dry-run: only says what). Its databases stay.
"""
import argparse
import json
import os
import re
import shutil
import subprocess
import sys
import time
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
def _default(key):
    """A name from site.defaults.env (the Makefile and Forever Control pass a site's own through the environment)."""
    found = re.search(rf'^{key}=(.*)$', (ROOT / 'site.defaults.env').read_text(), re.M)
    return found.group(1).strip()


# the namespace with the login's settings and database secrets
LOGIN = os.environ.get('SITE_LOGIN_NAMESPACE') or _default('SITE_LOGIN_NAMESPACE')
TYPES = ('pve', 'pvp', 'rp', 'rppvp')
CARDS = {'pve': 'Normal', 'pvp': 'PvP', 'rp': 'Roleplay', 'rppvp': 'Roleplay'}     # the game's ruleset cards (ForeverCore docker/README.md)
RESERVED_IDS = {71, 72, 73}          # an auth update of the server deletes these
FIRST_ID, FIRST_PORT = 70, 8085
RULESET = re.compile(r'[a-z][a-z0-9]{0,14}')
NAME = re.compile(r'[A-Za-z0-9](?:[A-Za-z0-9 -]{0,30}[A-Za-z0-9])?')     # it is written into SQL by the server's entrypoint
DATABASE = re.compile(r'[a-z][a-z0-9_]{0,60}')
OWNED = 'deployment,service,configmap,cronjob,job,persistentvolumeclaim'


class Refused(Exception):
    pass


def run(*args, stdin=None):
    done = subprocess.run(args, cwd=ROOT, input=stdin, stdout=subprocess.PIPE, stderr=subprocess.PIPE, universal_newlines=True)
    if done.returncode:
        raise Refused(f'{args[0]}: {done.stderr.strip() or done.stdout.strip()}')
    return done.stdout


def env(path):
    lines = path.read_text().splitlines() if path.is_file() else []
    return dict(line.split('=', 1) for line in lines if '=' in line and not line.lstrip().startswith('#'))


def split(realm):
    group, _, ruleset = realm.partition('/')
    if not re.fullmatch(r'[a-z][a-z0-9-]*', group) or not RULESET.fullmatch(ruleset):
        raise Refused('A realm is GROUP/RULESET; the ruleset is up to 15 small letters and digits.')
    return group, ruleset


def realms():
    """{(group, ruleset): its realm.env}"""
    return {(p.parts[-3], p.parts[-2]): env(p) for p in sorted((ROOT / 'realms').glob('*/*/realm.env'))}


def ever_used(key):
    """Every value `key` has had in a realm's settings, in this branch's history too: a removed realm's characters are still
    in its databases, so neither its id nor its database names may come back."""
    found = {e[key] for e in realms().values() if key in e}
    found |= {env(p)[key] for p in (ROOT / 'local').glob('*.env') if key in env(p)}
    log = run('git', 'log', '-p', '--no-color', '--format=', '--', 'realms', 'local')
    return found | {m.strip() for m in re.findall(rf'^[+-]{key}=(.*)$', log, re.M)}


def plan(args):
    group, ruleset = split(args.realm)
    known = realms()
    siblings = [r for g, r in known if g == group]
    if not siblings:
        raise Refused(f'There is no realm group {group}. A new group also needs Terraform and an address; see the README.')
    if ruleset in siblings:
        raise Refused(f'{args.realm} exists already.')
    if not NAME.fullmatch(args.name):
        raise Refused('A name is up to 32 letters, digits, spaces and hyphens.')
    if args.name.lower() in {e.get('REALM_NAME', '').lower() for e in known.values()}:
        raise Refused(f'Another realm is named {args.name}.')
    # the game has one card per ruleset in a group: a second realm behind the same card could not be chosen
    for sibling in siblings:
        if CARDS.get(known[group, sibling].get('REALM_TYPE')) == CARDS[args.type]:
            raise Refused(f'{group} already has a {CARDS[args.type]} realm ({sibling}), and the game shows one of each per group.')
    source = args.source or siblings[0]
    if source not in siblings:
        raise Refused(f'There is no {group}/{source} to copy.')
    ids = {int(i) for i in ever_used('REALM_ID') if i.isdigit()} | RESERVED_IDS
    ports = {int(e['WORLD_PORT']) for e in known.values() if e.get('WORLD_PORT', '').isdigit()}
    port = max((int(known[group, s].get('WORLD_PORT', FIRST_PORT)) for s in siblings), default=FIRST_PORT) + 1
    while port in ports:
        port += 1
    realm_id = max(ids | {FIRST_ID}) + 1
    part = group.replace('wow-forever-', '').replace('-', '_')
    suffix = ruleset if part == 'live' else f'{part}_{ruleset}'
    if f'characters_{suffix}' in ever_used('CHARACTERS_DB') or f'playerbot_{suffix}' in ever_used('PLAYERBOT_DB'):
        suffix += f'_{realm_id}'
    return {
        'realm': args.realm, 'group': group, 'ruleset': ruleset, 'source': source, 'name': args.name, 'type': args.type,
        'id': realm_id, 'port': port, 'characters': f'characters_{suffix}', 'playerbot': f'playerbot_{suffix}',
        'version': env(ROOT / 'realms' / group / source / 'versions.env').get('WORLDSERVER_TAG', ''),
        'open': args.open, 'room': room(args.context, group) if args.context else '',
    }


def set_key(text, key, value, comment=None):
    """`text` with KEY=value: in its place, else at the end under `comment`."""
    line = f'{key}={value}'
    if re.search(rf'^{key}=', text, re.M):
        return re.sub(rf'^{key}=.*$', lambda _: line, text, flags=re.M)
    return text.rstrip('\n') + '\n' + (f'# {comment}\n' if comment else '') + line + '\n'


def add(args):
    p = plan(args)
    group, old, new = p['group'], p['source'], p['ruleset']
    was = realms()[group, old]
    lb = ROOT / 'k8s/realms' / group / 'game-lb.yaml'
    port_lines = re.findall(r'^ +- \{ name: [a-z0-9]+, port: \d+, targetPort: world-[a-z0-9]+, protocol: TCP \}$', lb.read_text(), re.M)
    if not port_lines:
        raise Refused(f'{lb.relative_to(ROOT)} has no list of ports as this script knows it.')

    def renamed(text):
        text = text.replace(f'{group}/{old}', f'{group}/{new}')
        return re.sub(rf'\bworld-{old}\b', f'world-{new}', text)

    for base in ('realms', 'k8s/realms'):
        source, target = ROOT / base / group / old, ROOT / base / group / new
        shutil.copytree(source, target)
        for file in target.rglob('*'):
            if file.is_file():
                file.write_text(renamed(file.read_text()))

    settings = ROOT / 'realms' / group / new / 'realm.env'
    text = settings.read_text()
    for key, value in (('REALM_ID', p['id']), ('REALM_TYPE', p['type']), ('REALM_NAME', p['name']), ('WORLD_PORT', p['port'])):
        text = set_key(text, key, value)
    text = set_key(text, 'CHARACTERS_DB', p['characters'], 'its own databases (tools/realm.py databases creates them)')
    text = set_key(text, 'PLAYERBOT_DB', p['playerbot'])
    text = set_key(text, 'AUTH_UPDATES', 0, "the auth database's updates are the first realm's to apply")
    text = set_key(text, 'REALM_SECURITY', 0 if p['open'] else 3, 'who sees it: 0 everyone, 3 administrators (auth.realmlist.allowedSecurityLevel)')
    settings.write_text(text)

    kustomization = ROOT / 'k8s/realms' / group / new / 'kustomization.yaml'
    text = kustomization.read_text()
    text = re.sub(r'^# Realm .*$', f'# Realm {group}/{new}: "{p["name"]}", realm {p["id"]}, world server world-{new} in namespace {group}, '
                  f'world port {p["port"]}.', text, count=1, flags=re.M)
    for pattern, value in ((rf'^nameSuffix: -{old}$', f'nameSuffix: -{new}'), (rf'forever\.game/realm: {old}\b', f'forever.game/realm: {new}'),
                           (rf'containerPort: {was["WORLD_PORT"]}\b', f'containerPort: {p["port"]}')):
        text, count = re.subn(pattern, value, text, flags=re.M)
        if count != 1:
            raise Refused(f'{kustomization.relative_to(ROOT)} is not laid out as this script knows it ({pattern}).')
    kustomization.write_text(text)

    last = port_lines[-1]
    indent = last[:len(last) - len(last.lstrip())]
    line = f'{indent}- {{ name: {new}, port: {p["port"]}, targetPort: world-{new}, protocol: TCP }}'
    lb.write_text(lb.read_text().replace(last, f'{last}\n{line}'))
    check(group, new)
    return p


def check(group, ruleset=None):
    """Both still render, and the new realm's objects carry its name."""
    render = ('kubectl', 'kustomize', '--load-restrictor', 'LoadRestrictionsNone')
    run(*render, f'k8s/realms/{group}')
    if ruleset:
        text = run(*render, f'k8s/realms/{group}/{ruleset}')
        if f'name: world-{ruleset}\n' not in text:
            raise Refused('The new realm does not render as expected.')


def remove(args):
    group, ruleset = split(args.realm)
    known = realms()
    if (group, ruleset) not in known:
        raise Refused(f'There is no {args.realm}.')
    if known[group, ruleset].get('AUTH_UPDATES') != '0':
        raise Refused(f'{args.realm} is the first realm: it keeps the accounts database up to date, so it cannot be removed.')
    if len([g for g, _ in known if g == group]) == 1:
        raise Refused(f'{args.realm} is the last realm of {group}. Removing a whole group is done by hand.')
    if int(known[group, ruleset]['REALM_ID']) == min(int(e['REALM_ID']) for (g, _), e in known.items() if g == group):
        raise Refused(f'{args.realm} is the first realm of {group}: the group is named after it, so it cannot be removed.')
    lb = ROOT / 'k8s/realms' / group / 'game-lb.yaml'
    text, count = re.subn(rf'^ +- \{{ name: {ruleset}, port: \d+, .*\}}\n', '', lb.read_text(), flags=re.M)
    if count != 1:
        raise Refused(f'{lb.relative_to(ROOT)} has no port for {ruleset}.')
    lb.write_text(text)
    for base in ('realms', 'k8s/realms'):
        shutil.rmtree(ROOT / base / group / ruleset)
    check(group)
    return {'realm': args.realm, 'name': known[group, ruleset].get('REALM_NAME', '')}


# ---- in a cluster

def kubectl(context, *args, stdin=None):
    return run('kubectl', '--context', context, '--request-timeout=60s', *args, stdin=stdin)


def mebibytes(quantity):
    number, unit = re.fullmatch(r'([0-9.]+)([A-Za-z]*)', str(quantity)).groups()
    return float(number) * {'': 2**-20, 'k': 1e3 / 2**20, 'M': 1e6 / 2**20, 'G': 1e9 / 2**20, 'Ki': 2**-10, 'Mi': 1, 'Gi': 2**10}[unit]


def requested(pod):
    ask = [mebibytes(c.get('resources', {}).get('requests', {}).get('memory', 0)) for c in pod['spec']['containers']]
    first = [mebibytes(c.get('resources', {}).get('requests', {}).get('memory', 0)) for c in pod['spec'].get('initContainers', [])]
    return max([sum(ask)] + first)


def fits(nodes, pods, group):
    """What to say when the group's node has no room for one more world server, else ''. They all run on one node: the one
    with the group's game data volume."""
    worlds = [p for p in pods if p['metadata']['namespace'] == group and p['metadata'].get('labels', {}).get('forever.game/data') == 'true']
    placed = [p for p in worlds if p['spec'].get('nodeName')]
    if not placed:
        return f'No world server of {group} runs, so nothing says whether one more fits.'
    name = placed[0]['spec']['nodeName']
    node = next(n for n in nodes if n['metadata']['name'] == name)
    waiting = [p for p in worlds if not p['spec'].get('nodeName')]
    there = [p for p in pods if p['spec'].get('nodeName') == name and p.get('status', {}).get('phase') not in ('Succeeded', 'Failed')]
    free = mebibytes(node['status']['allocatable']['memory']) - sum(map(requested, there + waiting))
    needed = max(map(requested, worlds))
    if free >= needed:
        return ''
    return (f'It will not fit: a group\'s world servers share one node, which has {max(free, 0) / 1024:.1f} GB left of the '
            f'{needed / 1024:.1f} GB one needs. It would wait until that node is bigger.')


def room(context, group):
    items = json.loads(kubectl(context, 'get', 'nodes,pods', '-A', '-o', 'json'))['items']
    return fits([i for i in items if i['kind'] == 'Node'], [i for i in items if i['kind'] == 'Pod'], group)


def sql_job(name, sql, admin):
    """A Job that runs `sql` on the login's database server, with the login's own settings and secrets."""
    secret = ('rds-admin', 'password') if admin else ('forever-secrets', 'DB_PASSWORD')
    user = 'admin' if admin else '$DB_USER'
    script = f'MYSQL_PWD="$PASSWORD" mysql -h"$DB_HOST" -P"${{DB_PORT:-3306}}" -u"{user}" -e "$SQL"'
    return {
        'apiVersion': 'batch/v1', 'kind': 'Job',
        'metadata': {'name': name, 'namespace': LOGIN, 'labels': {'app.kubernetes.io/part-of': 'forever', 'app.kubernetes.io/component': 'login'}},
        'spec': {'backoffLimit': 1, 'ttlSecondsAfterFinished': 600, 'template': {'spec': {'restartPolicy': 'Never', 'containers': [{
            'name': 'sql', 'image': f'mysql:{env(ROOT / "versions.env")["MYSQL_TAG"]}', 'command': ['sh', '-c', script],
            'envFrom': [{'configMapRef': {'name': 'forever-env'}}],
            'env': [{'name': 'SQL', 'value': sql},
                    {'name': 'PASSWORD', 'valueFrom': {'secretKeyRef': {'name': secret[0], 'key': secret[1]}}}]}]}}},
    }


def run_sql(args, what, sql, admin=False):
    name = f'realm-{what}-{int(time.time())}'
    flags = ['--dry-run=server'] if args.dry_run else []
    kubectl(args.context, 'create', *flags, '-f', '-', stdin=json.dumps(sql_job(name, sql, admin)))
    if args.dry_run:
        return
    for _ in range(90):
        status = json.loads(kubectl(args.context, '-n', LOGIN, 'get', 'job', name, '-o', 'json')).get('status', {})
        if status.get('succeeded'):
            return
        if any(c['type'] == 'Failed' and c['status'] == 'True' for c in status.get('conditions', [])):
            raise Refused('The database refused: ' + kubectl(args.context, '-n', LOGIN, 'logs', f'job/{name}').strip())
        time.sleep(2)
    raise Refused(f'The job {name} in {LOGIN} has not finished after 3 minutes.')


def say(text):
    print(text, flush=True)


def databases(args):
    group, ruleset = split(args.realm)
    settings = realms().get((group, ruleset))
    if not settings:
        raise Refused(f'There is no {args.realm} in this checkout.')
    sql = []
    for key, collation in (('CHARACTERS_DB', 'utf8mb4_unicode_ci'), ('PLAYERBOT_DB', 'utf8mb4_0900_ai_ci'),
                           ('WORLD_DB', 'utf8mb4_unicode_ci'), ('HOTFIXES_DB', 'utf8mb4_unicode_ci')):
        name = settings.get(key)
        if not name:
            continue
        if not DATABASE.fullmatch(name):
            raise Refused(f'{key}={name} is not a database name.')
        sql += [f'CREATE DATABASE IF NOT EXISTS {name} DEFAULT CHARACTER SET utf8mb4 COLLATE {collation};',
                f"GRANT ALL PRIVILEGES ON {name}.* TO '{settings['DB_USER']}'@'%';"]
        say(f'database {name}')
    run_sql(args, 'databases', ' '.join(sql), admin=True)
    say('Nothing was changed (dry run).' if args.dry_run else 'The databases are there.')


def retire(args):
    group, ruleset = split(args.realm)
    known = realms()
    if (group, ruleset) in known:
        raise Refused(f'{args.realm} is still in this checkout. Merge its removal first.')
    if group not in {g for g, _ in known}:
        raise Refused(f'This checkout knows no realm group {group}.')
    labels = f'forever.game/group={group},forever.game/realm={ruleset}'
    config = json.loads(kubectl(args.context, '-n', group, 'get', 'configmap', f'forever-env-{ruleset}', '-o', 'json'))['data']
    realm_id = config.get('REALM_ID', '')
    if config.get('AUTH_UPDATES') != '0' or not realm_id.isdigit() or realm_id in {e.get('REALM_ID') for e in known.values()}:
        raise Refused(f'The cluster\'s {args.realm} has the settings of a realm that stays (realm {realm_id}).')
    flags = ['--dry-run=server'] if args.dry_run else []
    say(f'Stopping {config.get("REALM_NAME")}…')
    kubectl(args.context, '-n', group, 'scale', *flags, 'deployment', '-l', labels, '--replicas=0')
    if not args.dry_run:
        pods = ('-n', group, 'get', 'pods', '-l', f'{labels},app=world', '-o', 'name')
        for _ in range(100):
            if not kubectl(args.context, *pods).strip():
                break
            time.sleep(2)
        else:
            raise Refused('The world server has not stopped after 3 minutes. Nothing was deleted; try again.')
    # the settings that name the realm go last, so that a failure before that can be run again
    say(f'Taking realm {realm_id} off the realm list…')
    run_sql(args, 'retire', f'DELETE FROM auth.realmlist WHERE id={realm_id};')
    kept = [config[k] for k in ('CHARACTERS_DB', 'PLAYERBOT_DB') if config.get(k)]
    say(kubectl(args.context, '-n', group, 'delete', *flags, OWNED, '-l', labels, '--wait=false').strip())
    say(f'Its characters stay, in the databases {" and ".join(kept)}.')


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    commands = parser.add_subparsers(dest='command', required=True)
    for name, function in (('plan', plan), ('add', add), ('remove', remove), ('databases', databases), ('retire', retire)):
        c = commands.add_parser(name)
        c.set_defaults(function=function)
        c.add_argument('realm', metavar='GROUP/RULESET')
        if name in ('plan', 'add'):
            c.add_argument('--type', choices=TYPES, required=True)
            c.add_argument('--name', required=True)
            c.add_argument('--from', dest='source', help='the ruleset of the group whose settings it starts with')
            c.add_argument('--open', action='store_true', help='for every player at once, not only administrators')
            c.add_argument('--context', help='also say whether this cluster has room for it')
        elif name in ('databases', 'retire'):
            c.add_argument('--context', required=True)
            c.add_argument('--dry-run', action='store_true')
    args = parser.parse_args()
    try:
        result = args.function(args)
    except Refused as ex:
        sys.exit(str(ex))
    if result:
        print(json.dumps(result))


if __name__ == '__main__':
    main()
