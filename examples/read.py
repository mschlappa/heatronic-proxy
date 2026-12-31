"""Display raw RX bytes. No external Python packages or heater commands."""
import socket
import sys

host = sys.argv[1] if len(sys.argv) > 1 else "127.0.0.1"
with socket.create_connection((host, 8088), timeout=10) as sock:
    sock.sendall(b"RX")
    # Consume exactly one byte. A payload byte can itself be an ASCII digit.
    reader = sock.recv(1)
    if not b"1" <= reader <= b"9":
        raise SystemExit("RX handshake failed")
    print("Reader", reader.decode("ascii"))
    for _ in range(5):
        data = sock.recv(1024)
        if not data:
            raise SystemExit("RX disconnected")
        print(data.hex(" "))
