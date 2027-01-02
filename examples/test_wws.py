"""Exercise the local example with synthetic replies and no network traffic."""
import hmac
import io
import unittest
from unittest.mock import patch

import wws


class ReplyTest(unittest.TestCase):
    def request(self, result):
        key = bytes(32)
        hello = b"HT3-WWS-1 " + b"a" * 64
        op = b"READ_DHW_WEEK"
        signed = b" ".join((hello, op, result))
        tag = hmac.digest(key, signed, "sha256").hex().encode("ascii")
        stream = io.BytesIO(hello + b"\n" + result + b" " + tag + b"\n")
        with patch.object(wws.socket, "create_connection") as connect:
            sock = connect.return_value.__enter__.return_value
            sock.makefile.return_value = stream
            return wws.request(key, op)

    def test_week_and_longer_replies(self):
        for size in (84, 96, 220):
            result = b"DATA_" + b"AF" * size
            self.assertEqual(self.request(result), result.decode("ascii"))

    def test_limit_includes_signature_and_newline(self):
        # A space, the signature and the newline take 66 bytes.
        self.assertEqual(self.request(b"A" * 446), "A" * 446)
        with self.assertRaises(SystemExit):
            self.request(b"A" * 447)
