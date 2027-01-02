# Heatronic Proxy on Linux and macOS

[Overview](../README.en.md) · [Deutsch](installation.md)

## Download

On a **Mac**, try the [demo](../README.en.md#try-it-without-hardware) and local receiver check. Connecting a Pitiny requires **Linux**, for example on a Raspberry Pi.

Open a terminal in an **empty directory** on the computer where you want to run the program. You need `curl`, `tar` and either `shasum` (macOS) or `sha256sum` (Linux). Paste both lines together. The first command downloads the [commented script](https://github.com/mschlappa/heatronic-proxy/blob/main/download.sh). The second runs it only if the download succeeds.

```sh
curl -fsSLO https://raw.githubusercontent.com/mschlappa/heatronic-proxy/main/download.sh &&
sh download.sh
```

The script selects the package for your system, checks both `SHA256SUMS` and the archive, and extracts it into `heatronic-proxy`. It needs no `sudo`, installs no service and does not access the heating bus. The archive and checksum file stay in your download directory.

After two `OK` messages and the success message, check the version.

```sh
cd heatronic-proxy
./heatronic-proxy -version
```

If any output file or the `heatronic-proxy` directory already exists, the script stops. Use a fresh directory. If verification fails, do not use the package.

### Manual download

You can also download the [archive and SHA256SUMS](https://github.com/mschlappa/heatronic-proxy/releases/tag/v0.3.2) yourself. Choose the row for your operating system and the output of `uname -m`.

| `uname -m` | Package | Typical system |
| --- | --- | --- |
| `armv6l` | `linux-armv6` | Pi 1, original Pi Zero |
| `armv7l` or `armv8l` | `linux-armv7` | Pi 2 or later with a 32-bit kernel |
| `aarch64` | `linux-arm64` | Pi with a 64-bit kernel |
| `x86_64` | `linux-amd64` | Linux PC, for example to try the demo |
| `arm64` | `macos-arm64` | Mac with Apple silicon |
| `x86_64` | `macos-amd64` | Intel Mac |

Save both files in the same empty directory. Check the package and extract it only after an `OK`. The macOS packages have not been notarized by Apple.

**macOS** – For an Intel Mac, replace `arm64` with `amd64`.

```sh
file=heatronic-proxy-macos-arm64.tar.gz
grep -F "  $file" SHA256SUMS | shasum -a 256 -c - &&
tar -xzf "$file" &&
cd heatronic-proxy
```

**Linux** – The example uses `armv6` for the first Pi. Substitute `armv7`, `arm64` or `amd64` as needed.

```sh
file=heatronic-proxy-linux-armv6.tar.gz
grep -F "  $file" SHA256SUMS | sha256sum -c - &&
tar -xzf "$file" &&
cd heatronic-proxy
```

Continue with the [demo on macOS and Linux](../README.en.md#try-it-without-hardware). The remaining sections cover a Pitiny on Linux.

## Check the connection

This software guide assumes a properly installed [Pitiny with compatible firmware](https://github.com/norberts1/hometop_ht_transceiver). The demo does not need a connection to a heating system.

1. Stop the demo. Check that no other service such as `ht_proxy.py` is using the serial device.
2. Enable the serial port (UART) and turn off the Linux login console on that port. See the [Raspberry Pi instructions](https://www.raspberrypi.com/documentation/computers/configuration.html#disable-the-linux-serial-console).
3. Identify the port wired to the adapter. `readlink -f /dev/serial0` may help. On Pi 5 that link may refer to the debug connector. Verify the pin assignment first.

For a Pitiny connected to `/dev/ttyAMA0`, run the following command.

```sh
./heatronic-proxy -device /dev/ttyAMA0
```

In a second terminal in the same directory, run `./heatronic-proxy -check`. `RX OK` means that bytes arrived. Your decoder must check their meaning. Stop the first process with `Ctrl+C`.

## Run at boot with systemd

The service file targets Raspberry Pi OS with the `dialout` device group. Check the group with `ls -l /dev/ttyAMA0`. If you have a different device, edit `-device` in the [unit file](../deploy/heatronic-proxy.service) before installing it. Stop any foreground instance. Create the dedicated account only once.

```sh
sudo useradd --system --user-group --no-create-home --shell /usr/sbin/nologin heatronic-proxy
sudo install -m 0755 heatronic-proxy /usr/local/bin/heatronic-proxy
sudo install -m 0644 deploy/heatronic-proxy.service /etc/systemd/system/
sudo systemctl daemon-reload
sudo systemctl enable --now heatronic-proxy
sudo systemctl status heatronic-proxy --no-pager
/usr/local/bin/heatronic-proxy -check
```

Use `sudo journalctl -u heatronic-proxy -n 25 --no-pager` to see recent messages. The operating system manages the logs.

At startup the proxy logs its version, serial device and listening addresses for reception (`RX`, port 8088) and control (`Control`, port 8089). A receive-only setup logs `Control disabled`. `Control LAN client` identifies the permitted host. `FW100 WW-Sofort enabled=true` means the feature is available. Startup does not request hot water. Redact private IP addresses before sharing logs.

## Network

By default only local clients can connect. To enable RX on a trusted LAN, pass `-listen` with a private IPv4 address assigned to the Pi. Use `hostname -I` to see its addresses. For systemd run `sudo systemctl edit heatronic-proxy`. Replace the placeholder and check the device name.

```ini
[Service]
ExecStart=
ExecStart=/usr/local/bin/heatronic-proxy -device /dev/ttyAMA0 -listen <Pi-LAN-IP>
```

Run `sudo systemctl restart heatronic-proxy` after saving. Connected readers will be interrupted. On another computer with Python 3, replace the placeholder in `python3 examples/read.py <Pi-LAN-IP>` to see five chunks.

Anyone with access to TCP 8088 can read the raw stream. Limit access to the intended clients using a firewall. Do not forward the port from the internet. The control port remains closed without [explicit opt-in](wws.en.md).

## Troubleshooting

| Symptom | Check |
| --- | --- |
| `Permission denied` | Compare the device group with the account’s groups using `ls -l` and `id`. |
| `Device or resource busy` | Check other programs and the serial console. |
| `Address already in use` | Check for an existing demo or service with `ss -ltn`. |
| `RX handshake` ends immediately | Up to nine readers can connect. Close unused connections. |
| `no RX data` | Check the device path, adapter configuration and reception. |
| `Exec format error` | Check the download against your CPU architecture. |

## Update or uninstall

Back up the existing binary, verify the new download in a separate directory, stop the service, replace only the executable and start the service again. Keep your settings and keys. Run the receiver check after updating.

To remove the program and unit installed above, run these commands. The account, custom settings and keys are preserved.

```sh
sudo systemctl disable --now heatronic-proxy
sudo rm /etc/systemd/system/heatronic-proxy.service
sudo systemctl daemon-reload
sudo rm /usr/local/bin/heatronic-proxy
```
