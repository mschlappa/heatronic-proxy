"""Local FW100 example. No action on the heating bus unless explicitly requested."""
import argparse
import hmac
import os
import re
import socket
import stat


def load_key(name):
    with os.fdopen(os.open(name, os.O_RDONLY | os.O_NOFOLLOW | os.O_NONBLOCK), "rb") as f:
        info = os.fstat(f.fileno())
        if (not stat.S_ISREG(info.st_mode) or info.st_uid != os.geteuid()
                or stat.S_IMODE(info.st_mode) not in (0o400, 0o600)):
            raise SystemExit("Use your own regular key file with permissions 0400 or 0600")
        key = f.read(33)
        if len(key) != 32:
            raise SystemExit("Expected 32 binary bytes")
        return key


def request(key, operation):
    def tag(text):
        return hmac.digest(key, text, "sha256").hex().encode("ascii")

    with socket.create_connection(("127.0.0.1", 8089), timeout=40) as sock:
        with sock.makefile("rb") as stream:
            hello = stream.readline(100)
            if not re.fullmatch(rb"HT3-WWS-1 [0-9a-f]{64}\n", hello):
                raise SystemExit("Unexpected handshake")
            signed = hello[:-1] + b" " + operation
            sock.sendall(operation + b" " + tag(signed) + b"\n")
            # Bound the entire line, including the signature and newline.
            response = stream.readline(512)
            if not re.fullmatch(rb"[A-Z0-9_]+ [0-9a-f]{64}\n", response):
                raise SystemExit("No valid response. Check the controller before retrying.")
            result, mac = response[:-1].split()
            if not hmac.compare_digest(mac, tag(signed + b" " + result)):
                raise SystemExit("Response authentication failed")
            return result.decode("ascii")


if __name__ == "__main__":
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("key", help="path to the local control key")
    group = parser.add_mutually_exclusive_group()
    group.add_argument("--status", action="store_true", help="query the FW100 on the bus")
    group.add_argument("--start", action="store_true", help="request a real hot water charge")
    group.add_argument("--clock-check", action="store_true", help="compare FW100 and host time without adjusting")
    group.add_argument("--clock-sync", action="store_true", help="preview and confirm a single real FW100 clock adjustment")
    group.add_argument("--hc1", action="store_const", dest="read", const=b"READ_HC1", help="read heating circuit 1 settings")
    group.add_argument("--dhw-week", action="store_const", dest="read", const=b"READ_DHW_WEEK", help="read hot water schedule")
    group.add_argument("--circ-week", action="store_const", dest="read", const=b"READ_CIRC_WEEK", help="read circulation schedule")
    args = parser.parse_args()
    secret = load_key(args.key)
    op = b"STATUS" if args.status else b"PROBE"
    if args.read:
        op = args.read
    if args.clock_check:
        op = b"CLOCK_CHECK"
    if args.clock_sync:
        preview = request(secret, b"CLOCK_CHECK")
        print(preview)
        if not re.fullmatch(r"CLOCK_(SLOW|FAST)_[0-9]+S", preview):
            raise SystemExit(0 if preview == "CLOCK_OK" else 1)
        if input("Clock changes can shift heating schedules. Type SYNC to continue: ") != "SYNC":
            raise SystemExit("Cancelled")
        op = b"CLOCK_SYNC"
    if args.start:
        if input("This can start the burner and pump. Type START to continue: ") != "START":
            raise SystemExit("Cancelled")
        op = b"START"
    print(request(secret, op))
