# Development and tests

[Deutsch](../README.md) · [English](../README.en.md)

The binary uses the Go standard library. The source targets Go 1.24 or newer. Tests use synthetic inputs, local sockets and, on Linux, a pseudo-terminal. They never need access to the heating bus.

```sh
go vet ./...
go test -race -count=1 ./...
python3 -B -m unittest discover -s examples
python3 scripts/release.py v0.3.2
```

The race detector requires a supported platform and C toolchain. The release script uses Python 3 and Go. It builds Linux packages for ARMv6, ARMv7, ARM64 and AMD64 and macOS demo packages for Apple silicon and Intel. It writes allowlisted files and checksums to `dist/`. Archive metadata excludes local usernames and timestamps. Each archive includes `LICENSE`, `GO-LICENSE` from the build toolchain and [THIRD-PARTY-NOTICES.txt](../THIRD-PARTY-NOTICES.txt) for additional Go runtime notices. When changing the Go version or adding a target, check the runtime source headers against that file before publishing.

After publishing a release, update `version` and `sums_hash` together in [download.sh](https://github.com/mschlappa/heatronic-proxy/blob/main/download.sh). Use the SHA-256 of the entire verified `SHA256SUMS` file, including its final newline. Update both manual download links and test the script in an empty directory.

## Where to start

- [Command line](../cmd/heatronic-proxy/cli.go) selects local reception, LAN access or a hardware-free demo.
- [Serial device](../cmd/heatronic-proxy/serial_linux.go) uses 19200 baud, 8N1 with an exclusive port lock.
- [Data distribution](../internal/rxproxy/proxy.go) starts a 50 ms window on the first read. A full buffer or new reader may flush it earlier. Each reader has its own queue. On overflow the proxy disconnects only that reader.
- [Control server](../internal/control/server.go) authenticates the fixed operations. [Bus logic](../internal/control/bus.go) reserves a single transaction, bounds responses and timeouts, and checks the Pitiny before each active operation.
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

Local-only `READ_HC1`, `READ_DHW_WEEK` and `READ_CIRC_WEEK` return `DATA_` plus 42 or 168 uppercase hexadecimal digits. A signed weekly reply takes 239 bytes including the newline. The [example client](../examples/wws.py) accepts up to 512 bytes per reply line, including the signature and newline. The request size limit is unchanged. See [settings](wws.en.md#read-stored-settings-locally).

## Adding an operation

For a fixed settings query, add the parts to [settings.go](../internal/control/settings.go). [TestSettingsTimeBudget](../internal/control/settings_test.go) checks the 32-second transaction limit using the initial pause, adapter checks, controller identification, each part’s reply timeout and an allowance of 10 ms per transmitted byte. Split longer queries so that other operations can use the bus between requests.

Keep the wire greeting and existing responses stable. Add the operation and its exact allowed packets to [commands.go](../internal/control/commands.go). Put its preconditions, encoding and confirmation in a separate file alongside [wws.go](../internal/control/wws.go) and [clock.go](../internal/control/clock.go). Reuse the same bus and `exchange`. Keep retries specific to the operation. Test exact transmitted bytes, access restrictions, failures and concurrency with the other operations. No handler accepts raw bytes from a client.

The opt-in [clock operations](wws.en.md#fw100-clock) take no arguments. The proxy uses its own time. Results may include digits, for example `CLOCK_SLOW_180S`. The current single-token protocol deliberately has no mechanism to supply an arbitrary value. A future parameterized operation needs a defined representation with validation and authentication of the complete request.

For Junkers type `0x06`, compare [Norbert's HT3 implementation](https://github.com/norberts1/hometop_HT3/blob/cf0073effe67d0381f19fc6106b17a5323d55dcb/HT3/sw/lib/ht_yanetcom.py#L306-L390) and [EMS-ESP32](https://github.com/emsesp/EMS-ESP32/blob/bbf112525b8f50a0efd6085294b6ea4fab03730d/src/devices/thermostat.cpp#L3419-L3426). Both use weekdays 1 through 7 starting Monday and send a zero final byte for Junkers. The simulated [clock tests](../internal/control/clock_test.go) cover the wire format, a leap day, summer time, time changes, ambiguous replies and missing acknowledgements.

### Automatic clock adjustment

`-clock-auto` starts one worker in the proxy, shared by all listeners. [The observer](../internal/control/auto_clock.go) scans the existing serial receive window for complete `90 00 06 00` broadcasts. It ignores direct clock replies and compares whole seconds. A gap of more than two seconds in overall serial traffic resets the pair. Both host and controller times must advance by 45 to 90 seconds between the two broadcasts to exclude repeated and missed minutes.

The worker uses the same exclusive transaction as manual control. It rechecks the sample after the identity query and discards stale decisions. `CLOCK_AUTO` is an internal log label and cannot be requested over TCP. [Tests](../internal/control/auto_clock_test.go) advance a synthetic clock without waiting for real minutes.

## Contributing

Use synthetic test data. Remove device identifiers, local addresses, keys and site logs from reports, tests and patches. Include the CPU architecture, software version and steps that reproduce the problem in demo mode when possible.
