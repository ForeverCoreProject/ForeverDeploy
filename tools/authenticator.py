#!/usr/bin/env python3
"""Sets up an authenticator on an administrator's account, which the admin page (k8s/admin) requires.

    make authenticator EMAIL=<account e-mail> [CONTEXT=forever]

Needs access to the cluster, so a password alone can never add one. It prints a key for an authenticator app, asks for
the app's code, and only then saves the key. It refuses an account that is not an administrator on all realms, and one
that already has an authenticator. The key goes to the database through the website's pod on stdin: it is in no
Kubernetes object, no command line and no log.

An account with an authenticator cannot sign in to the launcher: use an account kept for administration.
"""
import argparse
import base64
import hashlib
import hmac
import json
import secrets
import subprocess
import sys
import time
from urllib.parse import quote, urlencode

STEP = 30
# Runs in the website's pod, which has the login database's settings. Reads {"email", "secret"}; no secret: only checks.
REMOTE = r'''
import json, sys
from app import main
ask = json.load(sys.stdin)
with main.db() as conn, conn.cursor() as cur:
    cur.execute("SELECT b.id, COALESCE(b.authenticator_secret, '') <> '', COALESCE(MAX(aa.SecurityLevel), 0) "
                "FROM auth.battlenet_accounts b LEFT JOIN auth.account a ON a.battlenet_account = b.id "
                "LEFT JOIN auth.account_access aa ON aa.AccountID = a.id AND aa.RealmID = -1 "
                "WHERE b.email = %s GROUP BY b.id, b.authenticator_secret", (ask["email"],))
    row = cur.fetchone()
    answer = "missing" if not row else "has-one" if row[1] else "not-admin" if int(row[2]) < 3 else "ok"
    if answer == "ok" and ask.get("secret"):
        saved = cur.execute("UPDATE auth.battlenet_accounts SET authenticator_secret = %s "
                            "WHERE id = %s AND (authenticator_secret IS NULL OR authenticator_secret = '')", (ask["secret"], row[0]))
        conn.commit()
        answer = "saved" if saved == 1 else "has-one"
print("RESULT " + answer)
'''
REFUSALS = {
    'missing': 'No account has that e-mail.',
    'has-one': 'That account already has an authenticator.',
    'not-admin': 'That account is not an administrator on all realms (security level 3, RealmID -1).',
}


class Refused(Exception):
    pass


def new_secret():
    return base64.b32encode(secrets.token_bytes(20)).decode('ascii')


def code_at(secret, timestamp):
    """RFC 6238: six digits, 30 seconds, SHA-1, as bnetserver checks it."""
    digest = hmac.new(base64.b32decode(secret), int(timestamp // STEP).to_bytes(8, 'big'), hashlib.sha1).digest()
    offset = digest[-1] & 0x0F
    return '%06d' % ((int.from_bytes(digest[offset:offset + 4], 'big') & 0x7FFFFFFF) % 1000000)


def right_code(secret, code, now):
    code = ''.join(c for c in code if c in '0123456789')
    return len(code) == 6 and any(hmac.compare_digest(code_at(secret, now + d * STEP), code) for d in (-1, 0, 1))


def uri(secret, email):
    return 'otpauth://totp/' + quote(f'Forever:{email}') + '?' + urlencode(
        {'secret': secret, 'issuer': 'Forever', 'algorithm': 'SHA1', 'digits': 6, 'period': STEP})


def remote(context, namespace, ask):
    done = subprocess.run(['kubectl', '--context', context, '-n', namespace, 'exec', '-i', 'deploy/web', '-c', 'web', '--',
                           'python', '-c', REMOTE], input=json.dumps(ask), capture_output=True, text=True)
    results = [line[7:] for line in done.stdout.splitlines() if line.startswith('RESULT ')]
    if done.returncode or not results:
        raise Refused('The website\'s pod could not do it: ' + (done.stderr.strip().splitlines() or ['no answer'])[-1])
    return results[-1]


def set_up(email, call, ask=input, say=print, now=time.time):
    answer = call({'email': email})
    if answer != 'ok':
        raise Refused(REFUSALS.get(answer, answer))
    say('An account with an authenticator cannot sign in to the launcher. Use an account kept for administration.')
    if ask(f'Add an authenticator to {email}? [y/N] ').strip().lower() != 'y':
        raise Refused('Nothing changed.')
    secret = new_secret()
    say('\nIn your authenticator app, add an account with this key (time-based, 6 digits):\n')
    say('    ' + ' '.join(secret[i:i + 4] for i in range(0, len(secret), 4)))
    say('\nor as a link: ' + uri(secret, email) + '\n')
    for _ in range(5):
        if right_code(secret, ask('The code the app shows: '), now()):
            break
        say('That code is not right. Check the clock on your phone, then try the newest code.')
    else:
        raise Refused('Five wrong codes: nothing changed.')
    answer = call({'email': email, 'secret': secret})
    if answer != 'saved':
        raise Refused(REFUSALS.get(answer, answer))
    say(f'{email} now has an authenticator.')


def main():
    parser = argparse.ArgumentParser(description=__doc__, formatter_class=argparse.RawDescriptionHelpFormatter)
    parser.add_argument('--context', required=True)
    parser.add_argument('--namespace', default='wow-forever-login')
    parser.add_argument('email')
    args = parser.parse_args()
    if not sys.stdin.isatty():
        sys.exit('Run this in a terminal: it shows a secret key and asks for a code.')
    try:
        set_up(args.email.strip().upper(), lambda a: remote(args.context, args.namespace, a))
    except (Refused, EOFError, KeyboardInterrupt) as ex:
        sys.exit(str(ex) or 'Nothing changed.')


if __name__ == '__main__':
    main()
