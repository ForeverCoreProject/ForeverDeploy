#!/usr/bin/env python3
"""python3 tools/test_authenticator.py"""
import base64
import unittest

import authenticator as auth


class Tests(unittest.TestCase):
    def run_it(self, answers, codes=None, first='ok', second='saved'):
        calls, said = [], []

        def call(ask):
            calls.append(ask)
            return second if ask.get('secret') else first

        def ask(prompt):
            if prompt.startswith('Add'):
                return answers
            key = next(s for s in said if s.startswith('    ')).replace(' ', '')
            return codes(key)
        error = None
        try:
            auth.set_up('A@B.C', call, ask, said.append, lambda: 1000)
        except auth.Refused as ex:
            error = str(ex)
        return calls, said, error

    def test_codes_match_rfc_6238(self):
        key = base64.b32encode(b'12345678901234567890').decode()
        for when, code in ((59, '287082'), (1111111109, '081804'), (20000000000, '353130')):
            self.assertEqual(auth.code_at(key, when), code)

    def test_the_right_code_saves_the_key_shown(self):
        calls, said, error = self.run_it('y', lambda key: auth.code_at(key, 1000))
        self.assertIsNone(error)
        self.assertEqual(calls[1]['secret'], next(s for s in said if s.startswith('    ')).replace(' ', ''))

    def test_wrong_codes_save_nothing(self):
        calls, _, error = self.run_it('y', lambda key: auth.code_at(key, 999000))
        self.assertIn('Five wrong codes', error)
        self.assertEqual(len(calls), 1)

    def test_a_no_saves_nothing(self):
        calls, _, error = self.run_it('', None)
        self.assertEqual((len(calls), error), (1, 'Nothing changed.'))

    def test_accounts_that_cannot_have_one_are_refused_before_a_key_is_shown(self):
        for answer, message in auth.REFUSALS.items():
            calls, said, error = self.run_it('y', None, first=answer)
            self.assertEqual((len(calls), said, error), (1, [], message))


if __name__ == '__main__':
    unittest.main()
