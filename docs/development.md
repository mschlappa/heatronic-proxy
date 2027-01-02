# Development and tests

[Deutsch](../README.md) · [English](../README.en.md)

The binary uses the Go standard library. The source targets Go 1.24 or newer. Tests use synthetic inputs, local sockets and, on Linux, a pseudo-terminal. They never need access to the heating bus.

```sh
go vet ./...
go test -race -count=1 ./...
python3 scripts/release.py v0.1.3
```

The race detector requires a supported platform and C toolchain. The release script uses Python 3 and Go. It builds Linux packages for ARMv6, ARMv7, ARM64 and AMD64 and macOS demo packages for Apple silicon and Intel. It writes allowlisted files and checksums to `dist/`. Archive metadata excludes local usernames and timestamps. Each archive includes `LICENSE`, `GO-LICENSE` from the build toolchain and [THIRD-PARTY-NOTICES.txt](../THIRD-PARTY-NOTICES.txt) for additional Go runtime notices. When changing the Go version or adding a target, check the runtime source headers against that file before publishing.

After publishing a release, update `version` and `sums_hash` together in [download.sh](https://github.com/mschlappa/heatronic-proxy/blob/main/download.sh). Use the SHA-256 of the entire verified `SHA256SUMS` file, including its final newline. Update both manual download links and test the script in an empty directory.

## Where to start

- [Command line](../cmd/heatronic-proxy/cli.go) selects local reception, LAN access or a hardware-free demo.
- [Serial device](../cmd/heatronic-proxy/serial_linux.go) uses 19200 baud, 8N1 with an exclusive port lock.
- [Data distribution](../internal/rxproxy/proxy.go) starts a 50 ms window on the first read. A full buffer or new reader may flush it earlier. Each reader has its own queue. On overflow the proxy disconnects only that reader.
- [Control server](../internal/control/server.go) authenticates the fixed operations. [Bus logic](../internal/control/bus.go) performs the FW100 checks before sending any charge request.
- [Simulated controller](../internal/control/bus_test.go) covers timeouts, delayed confirmations, retries and blocked states.

## Control protocol

The optional TCP service on port 8089 uses one request per connection. The following lines use ASCII, a single space between fields and a final LF. The server sends a fresh challenge. No key is transmitted.

```text
server → client    HT3-WWS-1 <64 lowercase hex characters>
client → server    <operation> <request tag>
server → client    <result> <response tag>
```

Let `C` be the full first line without LF. Compute the request tag as lowercase hexadecimal HMAC-SHA256 with the 32-byte key over `C + " " + operation`. Append `" " + result` to that input for the response tag. Verify the response before using it. The [example client](../examples/wws.py) implements this exchange.

`PROBE` is passive. `STATUS` sends a mode query and is local only. `START` requests a charge when the controller permits it. Allow 40 seconds for the reply. A missing reply leaves the result unknown. The protocol has no raw transmit operation.

## Contributing

Use synthetic test data. Remove device identifiers, local addresses, keys and site logs from reports, tests and patches. Include the CPU architecture, software version and steps that reproduce the problem in demo mode when possible.
